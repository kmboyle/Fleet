# services.fleet-hub: poll Fleet agents and serve one page for the fleet.
self: {
  config,
  lib,
  pkgs,
  ...
}: let
  cfg = config.services.fleet-hub;
in {
  options.services.fleet-hub = {
    enable = lib.mkEnableOption "the Fleet hub";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.hub;
      defaultText = lib.literalExpression "fleet.packages.\${system}.hub";
      description = "The fleet-hub package.";
    };

    hosts = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = {};
      example = {
        fortress = "http://100.64.0.2:8087";
        devbox = "http://devbox:8087";
      };
      description = "Agents to poll: a name for the UI, and the agent's URL.";
    };

    address = lib.mkOption {
      type = lib.types.str;
      default = "127.0.0.1";
      example = "0.0.0.0";
      description = ''
        Address to listen on. To reach the hub from other machines, listen
        more widely and open the port only on a private interface with
        {option}`services.fleet-hub.firewallInterfaces`.
      '';
    };

    port = lib.mkOption {
      type = lib.types.port;
      default = 8088;
      description = "Port to listen on.";
    };

    interval = lib.mkOption {
      type = lib.types.str;
      default = "1m";
      description = "How often to poll the agents, as a Go duration.";
    };

    flakeLock = lib.mkOption {
      type = lib.types.nullOr lib.types.path;
      default = null;
      example = lib.literalExpression ''"''${inputs.self}/flake.lock"'';
      description = ''
        The configuration's flake.lock. Hosts running an older nixpkgs
        than it are shown as behind.
      '';
    };

    networks = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [];
      example = ["100.64.0.0/10" "fd7a:115c:a1e0::/48"];
      description = ''
        Networks besides localhost the hub may talk to, both browsers
        connecting to it and the agents it polls, enforced by systemd
        ({manpage}`systemd.resource-control(5)` IPAddressAllow).
      '';
    };

    operators = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [];
      example = ["you@example.com" "laptop" "tag:admin"];
      description = ''
        Who may run actions on the agents through the hub, as tailscaled
        reports them: Tailscale login names, machine names or tags. Each
        agent must also list the hub in its
        {option}`services.fleet-agent.operators`.
      '';
    };

    firewallInterfaces = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [];
      example = ["tailscale0"];
      description = ''
        Interfaces to open the port on. There is deliberately no option to
        open it everywhere: the hub has no authentication.
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    networking.firewall.interfaces = lib.genAttrs cfg.firewallInterfaces (_: {
      allowedTCPPorts = [cfg.port];
    });

    systemd.services.fleet-hub = {
      description = "Fleet hub";
      wantedBy = ["multi-user.target"];
      wants = ["network-online.target"];
      after = ["network-online.target"];
      serviceConfig = {
        ExecStart = lib.escapeShellArgs ([
            (lib.getExe cfg.package)
            "-addr"
            "${cfg.address}:${toString cfg.port}"
            "-interval"
            cfg.interval
          ]
          ++ lib.concatLists (lib.mapAttrsToList (name: url: ["-host" "${name}=${url}"]) cfg.hosts)
          ++ lib.optionals (cfg.flakeLock != null) ["-flake-lock" "${cfg.flakeLock}"]
          ++ lib.concatMap (o: ["-operator" o]) cfg.operators);
        DynamicUser = true;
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
        IPAddressAllow = ["localhost"] ++ cfg.networks;
        # AF_UNIX: name resolution through nscd/resolved.
        RestrictAddressFamilies = ["AF_UNIX" "AF_INET" "AF_INET6"];
        SystemCallArchitectures = "native";
        SystemCallFilter = ["@system-service" "~@privileged"];
        UMask = "0077";
      };
    };
  };
}
