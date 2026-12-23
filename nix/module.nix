# services.fleet-agent: serve this host's generations, diffs, input ages and
# unattended-upgrade status to a Fleet hub.
self: {
  config,
  lib,
  pkgs,
  ...
}: let
  cfg = config.services.fleet-agent;
  # Whether the agent starts anything at all.
  starts = cfg.actions != {} || cfg.rollback || cfg.deploy.enable;
  deployDir = "/var/lib/fleet-deploy";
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

    deploy = {
      enable = lib.mkEnableOption ''
        building this host's configuration at a git revision
        (`fleet-build@<rev>`, or `fleet-build@head` for the latest),
        previewing what it changes, and switching to exactly that build
        (`fleet-deploy@<rev>`)
      '';

      flake = lib.mkOption {
        type = lib.types.str;
        example = "git+ssh://git@github.com/you/nixos-config";
        description = ''
          The configuration's flake, without a revision: builds add
          `rev=`. It must have a git history (github:, git+ssh:, git+https:
          and the like), not be a store path.
        '';
      };

      attr = lib.mkOption {
        type = lib.types.str;
        default = config.networking.hostName;
        defaultText = lib.literalExpression "config.networking.hostName";
        description = "This host's name under the flake's `nixosConfigurations`.";
      };

      flags = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [];
        example = ["--override-input" "nixpkgs" "github:nixos/nixpkgs/nixos-unstable"];
        description = ''
          Extra arguments to `nix build`. On a host that upgrades itself
          with `--override-input`, pass the same here, or a deploy moves
          its inputs back to the revision's lock.
        '';
      };

      sshKey = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = lib.literalExpression ''config.sops.secrets."fleet-deploy-key".path'';
        description = ''
          A private key for fetching the flake over SSH, such as a
          read-only deploy key. A path as a string, so the key stays out
          of the store. Null: root's own SSH setup.
        '';
      };

      keep = lib.mkOption {
        type = lib.types.ints.positive;
        default = 3;
        description = "How many builds to keep (each is a GC root).";
      };
    };

    configFlake = lib.mkOption {
      type = lib.types.nullOr lib.types.attrs;
      default = null;
      example = lib.literalExpression "inputs.self";
      description = ''
        The configuration's own flake, `inputs.self`. Fleet records its
        revision, commit number (`revCount`) and commit time in
        /etc/fleet/config.json, part of every generation, so the hub can
        say how many commits each system is behind the newest build.
        Hosts built from a github: flake get no commit number.
      '';
    };

    watch = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [];
      example = ["blocky.service" "postgresql.service"];
      description = ''
        Units whose state the hub shows on this host's card, besides any
        failed unit. A oneshot service counts as healthy between runs when
        its last run succeeded.
      '';
    };

    blocky = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "http://127.0.0.1:4000";
      description = ''
        Blocky's HTTP API (its `ports.http`), on this host. The host's page
        then shows whether DNS blocking is on, and operators can pause it
        for 1 to 60 minutes; blocky turns it back on by itself. The agent
        may only reach localhost and `allowFrom`.
      '';
    };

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
    environment.etc."fleet/config.json" = lib.mkIf (cfg.configFlake != null) {
      text = builtins.toJSON {
        rev = cfg.configFlake.rev or cfg.configFlake.dirtyRev or null;
        revCount = cfg.configFlake.revCount or null;
        lastModified = cfg.configFlake.lastModified or null;
      };
    };

    # Without polkit, systemd lets only root start units.
    security.polkit.enable = lib.mkIf starts true;
    security.polkit.extraConfig = lib.mkIf starts ''
      // Fleet: the agent may start its declared units, and only start them.
      polkit.addRule(function (action, subject) {
        if (action.id != "org.freedesktop.systemd1.manage-units" ||
            subject.user != "fleet-agent" ||
            action.lookup("verb") != "start") {
          return polkit.Result.NOT_HANDLED;
        }
        var unit = action.lookup("unit");
        var units = ${builtins.toJSON (lib.mapAttrsToList (_: a: a.unit) cfg.actions)};
        if (units.indexOf(unit) >= 0${lib.optionalString cfg.rollback " ||\n    /^fleet-switch@[0-9]+\\.service$/.test(unit)"}${lib.optionalString cfg.deploy.enable " ||\n    /^fleet-build@(head|[0-9a-f]{40})\\.service$/.test(unit) ||\n    /^fleet-deploy@[0-9a-f]{40}\\.service$/.test(unit)"}) {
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

    # Builds the configuration at a revision into ${deployDir}, with what
    # switching to it would do. Like nixos-upgrade, it fetches as root.
    systemd.services."fleet-build@" = lib.mkIf cfg.deploy.enable {
      description = "Fleet: build this host's configuration at %i";
      path = [config.nix.package pkgs.coreutils pkgs.gitMinimal pkgs.jq config.programs.ssh.package];
      environment =
        config.nix.envVars
        // {HOME = "/root";}
        // lib.optionalAttrs (cfg.deploy.sshKey != null) {
          GIT_SSH_COMMAND = "ssh -i ${lib.escapeShellArg cfg.deploy.sshKey} -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new";
        }
        // config.networking.proxy.envVars;
      scriptArgs = "%i";
      script = ''
        set -o pipefail
        dir=${deployDir}
        flake=${lib.escapeShellArg cfg.deploy.flake}
        case $flake in *\?*) sep='&' ;; *) sep='?' ;; esac

        if [ "$1" = head ]; then
          rev=$(nix flake metadata --refresh --json "$flake" | jq -r '.revision // empty')
          if [ -z "$rev" ]; then
            echo "$flake has no git revision" >&2
            exit 1
          fi
          echo "head of $flake is $rev"
        else
          rev=$1
        fi
        pinned="$flake''${sep}rev=$rev"

        nix build --print-build-logs --out-link "$dir/$rev" \
          ${lib.escapeShellArgs cfg.deploy.flags} \
          "$pinned#nixosConfigurations.${lib.escapeShellArg cfg.deploy.attr}.config.system.build.toplevel"
        echo "built $(readlink "$dir/$rev")"

        # What a switch would stop, restart and start. Informative only:
        # a failed dry run doesn't fail the build.
        "$dir/$rev/bin/switch-to-configuration" dry-activate 2>&1 | tee "$dir/$rev.activate.tmp" ||
          echo "dry-activate failed: $?" | tee -a "$dir/$rev.activate.tmp"
        mv "$dir/$rev.activate.tmp" "$dir/$rev.activate"

        # The metadata comes last: it marks the build finished.
        nix flake metadata --json "$pinned" >"$dir/$rev.json.tmp"
        mv "$dir/$rev.json.tmp" "$dir/$rev.json"

        ls -t "$dir"/*.json | tail -n +${toString (cfg.deploy.keep + 1)} | while read -r meta; do
          old=''${meta%.json}
          echo "dropping the build of $(basename "$old")"
          rm -f "$old" "$old.json" "$old.activate"
        done
      '';
      serviceConfig = {
        Type = "oneshot";
        StateDirectory = "fleet-deploy";
      };
      restartIfChanged = false;
    };

    # Switches to a finished build, like nixos-rebuild switch.
    systemd.services."fleet-deploy@" = lib.mkIf cfg.deploy.enable {
      description = "Fleet: deploy this host's configuration at %i";
      path = [config.nix.package pkgs.coreutils];
      scriptArgs = "%i";
      script = ''
        dir=${deployDir}
        if [ ! -e "$dir/$1.json" ]; then
          echo "no finished build of $1" >&2
          exit 1
        fi
        system=$(readlink -f "$dir/$1")
        nix-env --profile /nix/var/nix/profiles/system --set "$system"
        exec "$system/bin/switch-to-configuration" switch
      '';
      serviceConfig.Type = "oneshot";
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
          ++ lib.optionals cfg.deploy.enable ["-deploy-dir" deployDir]
          ++ lib.concatMap (o: ["-operator" o]) cfg.operators
          ++ lib.concatMap (u: ["-watch" u]) cfg.watch
          ++ lib.optionals (cfg.blocky != null) ["-blocky" cfg.blocky]);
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
