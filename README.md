# Fleet

See what your NixOS hosts are running and what changed: a timeline of
system generations, package-level diffs between any two of them (or since
boot), and how stale each flake input is.

## Status

- [x] v0, one host: Go agent, generation timeline, closure diffs, input ages
- [x] v1, the fleet
  - [x] `services.fleet-agent` NixOS module, reachable over Tailscale only
  - [x] unattended-upgrade status (`/api/upgrade`), closure cache on disk,
        including hosts whose PID 1 logs to kmsg (NixOS-WSL)
  - [x] hub: polls every agent, one page for the fleet, "behind" and
        "failed upgrade" warnings
  - [x] deployed: desktop, WSL and Raspberry Pi agents, hub on WSL
- [ ] v2, actions: run declared units from the UI
  - [x] module (`actions`, `rollback`, `operators`, a polkit rule), agent
        and hub API, Tailscale identity check
  - [x] UI: buttons, confirmations, live log
  - [x] deploy: a host builds its configuration at a git revision, shows
        the closure diff and the units the switch would restart, then
        switches to exactly that build
  - [x] "build latest everywhere" on the overview (operators): every host
        with deploys on builds the head; deploy from each host's page
  - [x] service health: failed and watched units, blocky panel, ntfy alerts

A [guide](ui/public/guide/index.html) for first-time users ships with the
UI: the hub and each agent serve it at `/guide/`, linked from every page.

## Run it

```bash
nix run . -- -flake-lock ~/nixos-config/flake.lock   # http://localhost:8087
```

Read-only by default: the agent reads `/nix/var/nix/profiles`,
`/run/current-system`, `/run/booted-system` and runs `nix path-info`. It
changes nothing unless you declare [actions](#actions).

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

### The hub

`fleet-hub` polls agents and serves the same UI as a fleet overview: one
card per host (online or last seen, generation, nixpkgs, reboot pending,
last unattended upgrade, behind), each opening that host's timeline.

```bash
nix run .#hub -- -host desktop=http://100.64.0.1:8087 \
  -host fortress=http://100.64.0.2:8087 \
  -flake-lock ~/nixos-config/flake.lock      # http://localhost:8088
```

```nix
services.fleet-hub = {
  enable = true;
  hosts.fortress = "http://100.64.0.2:8087";
  flakeLock = "${inputs.self}/flake.lock";
  # address = "0.0.0.0"; firewallInterfaces = ["tailscale0"];
  # networks = ["100.64.0.0/10"];  # the agents and the browsers
};
```

**Alerts.** With an ntfy topic, the hub sends a phone notification when a
host stops answering, a unit fails or a watched unit is down, once the
problem has lasted `after` (3 minutes; units restarting in a switch don't
count), and again when it clears. It remembers what it announced in
`/var/lib/fleet-hub`, so a restart doesn't repeat an alert.

```nix
services.fleet-hub.alerts = {
  ntfyUrlFile = config.sops.secrets.fleet-ntfy-url.path; # https://ntfy.sh/<long random topic>
  click = "http://100.64.0.1:8088";                      # opened when tapped
};
```

On ntfy.sh the topic name is the only protection, so keep it in a secret.
Alerts need the internet, which lifts `networks` for the hub; the firewall
still decides who can connect to it.

A host is **behind** when its running nixpkgs is older than the newest
running elsewhere in the fleet, or than the hub's `-flake-lock`. Hosts only
report nixpkgs' short revision and its date (from `nixos-version`), so the
comparison is by date. Hosts that upgrade themselves with `--update-input`
run *ahead* of the lock they were built from; that's shown, not flagged.

Developing the UI with hot reload:

```bash
nix develop
go run ./cmd/fleet-agent -flake-lock ~/nixos-config/flake.lock
cd ui && npm install && npm run dev   # Vite proxies /api to the agent
# or to a hub: FLEET_API=http://localhost:8088 npm run dev
```

`internal/hub/testdata/fortress` is a stub agent (a failed upgrade, a
reboot pending, nixpkgs ahead of its lock) that any static file server can
play: `python3 -m http.server -d internal/hub/testdata/fortress 8099`.

## API

| Endpoint | |
|---|---|
| `GET /api/host` | hostname, uptime, running and booted systems, generations |
| `GET /api/sizes` | closure size per generation and of the booted system |
| `GET /api/diff?from=447&to=448` | added, removed and updated packages, size deltas, rebuild count; `from`/`to` take a generation number, `running`, `booted` or `build:<rev>` |
| `GET /api/inputs` | the flake's direct inputs with revisions and ages |
| `GET /api/upgrade` | the last `system.autoUpgrade` run (from the journal, so it survives the reboot that often follows) and the next |
| `GET /api/whoami` | the caller's Tailscale identity, and whether it's an operator |
| `GET /api/actions` | the host's actions and their units' state |
| `GET /api/unit?unit=…` | an action unit's state: `activeState`, `result`, `changed` (rollbacks' and deploys' units too) |
| `GET /api/builds` | finished builds, newest first: revision, commit time, system, and what `dry-activate` said |
| `GET /api/log?unit=…&since=…` | an action unit's journal, as server-sent events |
| `POST /api/actions/{name}` | start the action's unit (operators only) |
| `POST /api/rollback/{generation}` | switch to that generation (operators only, `rollback` on) |
| `POST /api/build/{ref}` | build the configuration at a full revision, or `head` (operators only, `deploy` on) |
| `POST /api/deploy/{rev}` | switch to that revision's build (operators only, `deploy` on) |

The hub serves `GET /api/fleet` (the overview) and `GET /api/whoami`, and
proxies `/api/hosts/{name}/api/...` to each agent: `GET` to anyone, `POST`
to its own operators only.

## Actions

A host can let Fleet start a few systemd units and nothing else:

```nix
services.fleet-agent = {
  actions.upgrade = { unit = "nixos-upgrade.service"; description = "Run the unattended upgrade now"; };
  actions.reboot.unit = "reboot.target";
  rollback = true;                   # fleet-switch@<generation>
  operators = ["you@example.com"];   # Tailscale logins, machine names or tags
};
services.fleet-hub.operators = ["you@example.com"];
```

The agent stays unprivileged. The module adds a polkit rule that lets the
agent's user start exactly the declared units, and `fleet-switch@N`, a unit
that does what `nixos-rebuild switch --rollback` does for any generation.
Before starting anything, the agent and the hub each ask the local
tailscaled who is calling and check that against their `operators`. Both
also refuse cross-origin browser requests, so a page elsewhere can't post
from an operator's tailnet address. The agent sees the hub as the caller,
so list the hub's machine (or its owner) among the agent's operators.

## Deploys

```nix
services.fleet-agent.deploy = {
  enable = true;
  flake = "git+ssh://git@github.com/you/nixos-config";
  attr = "myhost";                 # under nixosConfigurations; default: the hostname
  sshKey = "/run/secrets/deploy";  # a read-only deploy key, if the repo is private
  flags = ["--override-input" "nixpkgs" "github:nixos/nixpkgs/nixos-unstable"];
};
```

Each host builds its own system, so an aarch64 host needs no remote builder.
`fleet-build@head` (or `@<rev>`) runs as root like `nixos-upgrade`: it
fetches the flake at that revision, builds it into `/var/lib/fleet-deploy`
(a GC root, the newest `keep` are kept), and records `switch-to-configuration
dry-activate`. The UI diffs the build against the running system and lists
the units the switch would stop, restart and start. `fleet-deploy@<rev>`
then sets the system profile to that exact store path and switches, so what
you reviewed is what runs. A host that upgrades itself with
`--override-input` should pass the same `flags`, or a deploy moves its
inputs back to the revision's lock (the diff shows it).

## How diffs work

Each side's closure comes from `nix path-info --recursive --json` (cached
forever: store paths are immutable). Paths are grouped by package name,
split the way `builtins.parseDrvName` splits them, and compared by their
sets of versions. So `systemd 262 +259.3` means a second systemd appeared
alongside the first, usually a sign of a second nixpkgs in the closure:
an input that doesn't `follows = "nixpkgs"`. "Rebuilt" counts paths whose
name and version are unchanged but whose hash moved.
