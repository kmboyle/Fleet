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
  };

  config = lib.mkIf cfg.enable {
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
          ++ lib.optionals (cfg.flakeLock != null) ["-flake-lock" "${cfg.flakeLock}"]);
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
