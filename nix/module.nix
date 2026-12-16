# services.fleet-agent: serve this host's generations, diffs, input ages and
# unattended-upgrade status to a Fleet hub.
self: {
  config,
  lib,
  pkgs,
  ...
}: let
  cfg = config.services.fleet-agent;
in {
  options.services.fleet-agent = {
    enable = lib.mkEnableOption "the Fleet agent";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.agent;
      defaultText = lib.literalExpression "fleet.packages.\${system}.agent";
      description = "The fleet-agent package.";
    };

    address = lib.mkOption {
      type = lib.types.str;
      default = "127.0.0.1";
      example = "0.0.0.0";
      description = ''
        Address to listen on. To reach the agent from a hub, listen more
        widely and open the port only on a private interface with
        {option}`services.fleet-agent.firewallInterfaces`.
      '';
    };

    port = lib.mkOption {
      type = lib.types.port;
      default = 8087;
      description = "Port to listen on.";
    };

    flakeLock = lib.mkOption {
      type = lib.types.nullOr lib.types.path;
      default = null;
      example = lib.literalExpression ''"''${inputs.self}/flake.lock"'';
      description = ''
        The flake.lock this system was built from, for input ages. Passing
        the configuration flake's own lock keeps it in step with each
        rebuild.
      '';
    };

    allowFrom = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [];
      example = ["100.64.0.0/10" "fd7a:115c:a1e0::/48"];
      description = ''
        Networks besides localhost that may connect, enforced by systemd
        ({manpage}`systemd.resource-control(5)` IPAddressAllow) whether or
        not the firewall is on.
      '';
    };

    firewallInterfaces = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [];
      example = ["tailscale0"];
      description = ''
        Interfaces to open the port on. There is deliberately no option to
        open it everywhere: the agent has no authentication.
      '';
    };

    actions = lib.mkOption {
      type = lib.types.attrsOf (lib.types.submodule ({name, ...}: {
        options = {
          unit = lib.mkOption {
            type = lib.types.str;
            example = "nixos-upgrade.service";
            description = "The systemd unit the action starts.";
          };
          description = lib.mkOption {
            type = lib.types.str;
            default = name;
            description = "What the action does, for the UI.";
          };
        };
      }));
      default = {};
      example = {
        upgrade = {
          unit = "nixos-upgrade.service";
          description = "Run the unattended upgrade now";
        };
        reboot.unit = "reboot.target";
      };
      description = ''
        Units the agent may start, and nothing else: a polkit rule lets the
        agent's user start exactly these. The agent still never runs
        anything as root itself.
      '';
    };

    rollback = lib.mkEnableOption ''
      switching to any earlier system generation, through the
      `fleet-switch@<generation>` service
    '';

    operators = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [];
      example = ["you@example.com" "fleet-hub-host" "tag:fleet"];
      description = ''
        Who may run actions, as tailscaled reports them: Tailscale login
        names, machine names or tags. With a hub in front, list the hub's
        machine (or its owner): the agent sees the hub as the caller.
        Empty, nobody may: actions are read-only to everyone else either way.
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    # Without polkit, systemd lets only root start units.
    security.polkit.enable = lib.mkIf (cfg.actions != {} || cfg.rollback) true;
    security.polkit.extraConfig = lib.mkIf (cfg.actions != {} || cfg.rollback) ''
      // Fleet: the agent may start its declared units, and only start them.
      polkit.addRule(function (action, subject) {
        if (action.id != "org.freedesktop.systemd1.manage-units" ||
            subject.user != "fleet-agent" ||
            action.lookup("verb") != "start") {
          return polkit.Result.NOT_HANDLED;
        }
        var unit = action.lookup("unit");
        var units = ${builtins.toJSON (lib.mapAttrsToList (_: a: a.unit) cfg.actions)};
        if (units.indexOf(unit) >= 0${lib.optionalString cfg.rollback " ||\n    /^fleet-switch@[0-9]+\\.service$/.test(unit)"}) {
          return polkit.Result.YES;
        }
        return polkit.Result.NOT_HANDLED;
      });
    '';

    # What `nixos-rebuild switch --rollback` does, for any generation.
    systemd.services."fleet-switch@" = lib.mkIf cfg.rollback {
      description = "Fleet: switch to system generation %i";
      path = [config.nix.package];
      scriptArgs = "%i";
      script = ''
        nix-env --profile /nix/var/nix/profiles/system --switch-generation "$1"
        exec /nix/var/nix/profiles/system/bin/switch-to-configuration switch
      '';
      serviceConfig.Type = "oneshot";
      # Like nixos-upgrade: a switch must not stop the unit running it.
      restartIfChanged = false;
      unitConfig.X-StopOnRemoval = false;
    };

    networking.firewall.interfaces = lib.genAttrs cfg.firewallInterfaces (_: {
      allowedTCPPorts = [cfg.port];
    });

    systemd.services.fleet-agent = {
      description = "Fleet agent";
      wantedBy = ["multi-user.target"];
      after = ["network.target"];
      # The host's own nix first: it matches the daemon. The package's
      # wrapper only appends its nix as a fallback.
      path = [config.nix.package];
      environment.HOME = "%S/fleet-agent";
      serviceConfig = {
        ExecStart = lib.escapeShellArgs ([
            (lib.getExe cfg.package)
            "-addr"
            "${cfg.address}:${toString cfg.port}"
            "-cache-dir"
            "%S/fleet-agent"
          ]
          ++ lib.optionals (cfg.flakeLock != null) ["-flake-lock" "${cfg.flakeLock}"]
          ++ lib.optionals (cfg.actions != {}) [
            "-actions"
            "${pkgs.writeText "fleet-actions.json" (builtins.toJSON cfg.actions)}"
          ]
          ++ lib.optional cfg.rollback "-rollback"
          ++ lib.concatMap (o: ["-operator" o]) cfg.operators);
        # DynamicUser's name is the unit's, fleet-agent: the polkit rule
        # matches on it.
        DynamicUser = true;
        StateDirectory = "fleet-agent";
        # Reading the journal tells it how the last upgrade went.
        SupplementaryGroups = ["systemd-journal"];
        Restart = "on-failure";

        ProtectSystem = "strict";
        ProtectHome = true;
        PrivateTmp = true;
        PrivateDevices = true;
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectKernelLogs = true;
        ProtectControlGroups = true;
        ProtectClock = true;
        ProtectHostname = true;
        RestrictNamespaces = true;
        RestrictRealtime = true;
        RestrictSUIDSGID = true;
        LockPersonality = true;
        NoNewPrivileges = true;
        CapabilityBoundingSet = "";
        IPAddressDeny = "any";
        IPAddressAllow = ["localhost"] ++ cfg.allowFrom;
        # AF_UNIX: the nix daemon and systemd.
        RestrictAddressFamilies = ["AF_UNIX" "AF_INET" "AF_INET6"];
        SystemCallArchitectures = "native";
        SystemCallFilter = ["@system-service" "~@privileged"];
        UMask = "0077";
      };
    };
  };
}
