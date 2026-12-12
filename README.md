# Fleet

See what your NixOS hosts are running and what changed: a timeline of
system generations, package-level diffs between any two of them (or since
boot), and how stale each flake input is.

## Status

- [x] v0, one host: Go agent, generation timeline, closure diffs, input ages
- [ ] v1, the fleet
  - [x] `services.fleet-agent` NixOS module, reachable over Tailscale only
  - [x] unattended-upgrade status (`/api/upgrade`), closure cache on disk
  - [ ] hub: polls every agent, one page for the fleet, "behind" and
        "failed upgrade" warnings
- [ ] v2: interactive closure graph (Rust → WASM layout)

## Run it

```bash
nix run . -- -flake-lock ~/nixos-config/flake.lock   # http://localhost:8087
```

Read-only: the agent reads `/nix/var/nix/profiles`, `/run/current-system`,
`/run/booted-system` and runs `nix path-info`. It changes nothing.

On NixOS, as a service (closures are cached on disk across restarts):

```nix
# flake inputs
fleet.url = "github:kmboyle/fleet";
fleet.inputs.nixpkgs.follows = "nixpkgs";

# configuration
imports = [inputs.fleet.nixosModules.default];
services.fleet-agent = {
  enable = true;
  flakeLock = "${inputs.self}/flake.lock";
  # address = "0.0.0.0"; firewallInterfaces = ["tailscale0"];  # for a hub
};
```

Developing the UI with hot reload:

```bash
nix develop
go run ./cmd/fleet-agent -flake-lock ~/nixos-config/flake.lock
cd ui && npm install && npm run dev   # Vite proxies /api to the agent
```

## API

| Endpoint | |
|---|---|
| `GET /api/host` | hostname, uptime, running and booted systems, generations |
| `GET /api/sizes` | closure size per generation and of the booted system |
| `GET /api/diff?from=447&to=448` | added, removed and updated packages, size deltas, rebuild count; `from`/`to` take a generation number, `running` or `booted` |
| `GET /api/inputs` | the flake's direct inputs with revisions and ages |
| `GET /api/upgrade` | the last `system.autoUpgrade` run (from the journal, so it survives the reboot that often follows) and the next |

## How diffs work

Each side's closure comes from `nix path-info --recursive --json` (cached
forever: store paths are immutable). Paths are grouped by package name,
split the way `builtins.parseDrvName` splits them, and compared by their
sets of versions. So `systemd 262 +259.3` means a second systemd appeared
alongside the first, usually a sign of a second nixpkgs in the closure:
an input that doesn't `follows = "nixpkgs"`. "Rebuilt" counts paths whose
name and version are unchanged but whose hash moved.
