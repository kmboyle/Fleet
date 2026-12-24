# services.fleet-hub: poll Fleet agents and serve one page for the fleet.
self: {
  config,
  lib,
  pkgs,
  ...
}: let
  cfg = config.services.fleet-hub;
  alerts = cfg.alerts.ntfyUrlFile != null;
  cve = cfg.cve.enable;
  cveIgnore = pkgs.writeText "fleet-cve-ignore" (lib.concatLines cfg.cve.ignore);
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

    alerts = {
      ntfyUrlFile = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = "/run/secrets/fleet-ntfy-url";
        description = ''
          A file holding the ntfy topic URL to send alerts to, such as
          `https://ntfy.sh/<long random topic>`. On ntfy.sh anyone who
          knows the topic can read it, so keep it secret (not a store
          path). The hub reads it through systemd's LoadCredential. Null:
          no alerts.

          Alerts need the internet, so this lifts
          {option}`services.fleet-hub.networks` for the hub: the firewall
          ({option}`services.fleet-hub.firewallInterfaces`) still decides
          who can connect to it.
        '';
      };

      after = lib.mkOption {
        type = lib.types.str;
        default = "3m";
        description = ''
          How long a problem (host not answering, failed unit, watched
          unit down) lasts before it's announced, as a Go duration. Short
          blips, like units restarting in a switch, aren't.
        '';
      };

      click = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = "http://100.64.0.1:8088";
        description = "URL to open when an alert is tapped: the hub's page.";
      };
    };

    cve = {
      enable = lib.mkEnableOption ''
        CVE scans of each host's running system. The hub keeps an index of
        the NVD CVE feeds in its state directory (the first update
        downloads every year, about 300 MB; then a small feed daily), so
        this lifts {option}`services.fleet-hub.networks` for the hub, like
        alerts do
      '';

      package = lib.mkOption {
        type = lib.types.package;
        default = self.packages.${pkgs.stdenv.hostPlatform.system}.cve;
        defaultText = lib.literalExpression "fleet.packages.\${system}.cve";
        description = "The fleet-cve package.";
      };

      ignore = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [];
        example = ["CVE-2026-12345" "hub"];
        description = ''
          CVE ids not to report (false positives, accepted risks), and
          nixpkgs package names whose name is another product to the NVD
          (GitHub's `hub` gets JetBrains Hub's CVEs). Name matching
          between nixpkgs and the NVD is fuzzy, so expect a few.
        '';
      };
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
            "-activity-state"
            "/var/lib/fleet-hub/activity.json"
          ]
          ++ lib.concatLists (lib.mapAttrsToList (name: url: ["-host" "${name}=${url}"]) cfg.hosts)
          ++ lib.optionals (cfg.flakeLock != null) ["-flake-lock" "${cfg.flakeLock}"]
          ++ lib.concatMap (o: ["-operator" o]) cfg.operators
          ++ lib.optionals alerts [
            "-ntfy-url-file"
            "%d/ntfy-url"
            "-alert-after"
            cfg.alerts.after
            "-alert-state"
            "/var/lib/fleet-hub/alerts.json"
          ]
          ++ lib.optionals (alerts && cfg.alerts.click != null) ["-alert-click" cfg.alerts.click]
          ++ lib.optionals cve [
            "-cve-dir"
            "/var/lib/fleet-hub/cve"
            "-cve-bin"
            (lib.getExe cfg.cve.package)
            "-cve-ignore"
            "${cveIgnore}"
          ]);
        LoadCredential = lib.mkIf alerts ["ntfy-url:${cfg.alerts.ntfyUrlFile}"];
        # The activity log, the alerts announced, the CVE index.
        StateDirectory = "fleet-hub";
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
        IPAddressAllow = ["localhost"] ++ cfg.networks ++ lib.optional (alerts || cve) "any";
        # AF_UNIX: name resolution through nscd/resolved.
        RestrictAddressFamilies = ["AF_UNIX" "AF_INET" "AF_INET6"];
        SystemCallArchitectures = "native";
        SystemCallFilter = ["@system-service" "~@privileged"];
        UMask = "0077";
      };
    };
  };
}
