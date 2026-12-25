// Types mirror the agent's JSON (cmd/fleet-agent).

export type System = {
  path: string
  nixosVersion?: string
  nixpkgsRev?: string
  kernel?: string
  /** The configuration commit it was built from (system.configurationRevision). */
  configRev?: string
  /** Built from a tree with uncommitted changes. */
  configDirty?: boolean
  /** The configuration commit's number on its branch (git rev-list --count). */
  configRevCount?: number
  /** The configuration commit's time, unix seconds. */
  configCommitted?: number
}

export type Generation = System & {
  number: number
  created: number // unix seconds
  current: boolean
  running: boolean
  booted: boolean
}

export type Host = {
  hostname: string
  uptimeSec: number
  running: System
  booted: System
  bootedGeneration: number | null
  generations: Generation[] // oldest first
}

export type Change = { pname: string; from?: string[]; to?: string[]; sizeDelta: number }

export type Diff = {
  sizeFrom: number
  sizeTo: number
  pathsFrom: number
  pathsTo: number
  added: Change[]
  removed: Change[]
  updated: Change[]
  rebuilt: number
}

export type Input = {
  name: string
  type?: string
  source?: string
  ref?: string
  rev?: string
  lastModified?: number
  follows?: string
}

/** A generation number, "running", "booted", or "build:<rev>". */
export type Selector = string

// The hub's /api/fleet (cmd/fleet-hub, internal/hub).

export type Nixpkgs = { rev: string; date: string; host?: string }

export type UpgradeRun = {
  started?: number
  finished?: number
  /** "success", "running", "interrupted", or systemd's failure name. */
  result: string
  exitStatus?: number
}

export type Upgrade = { enabled: boolean; last: UpgradeRun | null; nextRun?: number }

export type FleetHost = {
  name: string
  reachable: boolean
  lastSeen?: number
  error?: string
  hostname?: string
  nixosVersion?: string
  kernel?: string
  uptimeSec?: number
  configRev?: string
  configDirty?: boolean
  /** Commits behind fleet.config; absent when unknown. */
  configBehind?: number
  configCommitted?: number
  generation?: number
  generationCreated?: number
  generations: number
  nixpkgs?: Nixpkgs
  locked?: Nixpkgs
  rebootPending: boolean
  kernelChanged: boolean
  upgrade?: Upgrade
  /** Absent when the host's agent predates /api/health. */
  health?: Health
  behind: ('fleet' | 'lock')[]
}

// Service health (internal/health).

export type HealthUnit = {
  unit: string
  description?: string
  /** "loaded", or "not-found" for a watched unit the system lacks. */
  loadState: string
  activeState: string
  subState?: string
  result?: string
  changed?: number
}

export type Health = { failed: HealthUnit[]; watched: HealthUnit[] }

/** Blocky's blocking status (internal/blocky). */
export type Blocky = {
  enabled: boolean
  /** Seconds until a pause ends; absent when on, or off with no end. */
  autoEnableInSec?: number
  disabledGroups?: string[]
}

/** A configuration commit, numbered by its place on the branch. */
export type ConfigCommit = { rev: string; revCount: number; committed?: number; host: string }

/** One thing an operator did through the hub (internal/activity). */
export type ActivityEntry = {
  id: number
  time: number
  /** Tailscale identity: "node (login)", or "node [tags]". */
  who: string
  host: string
  kind: 'action' | 'build' | 'deploy' | 'rollback' | 'blocky'
  /** Action name, ref or revision, generation, "pause 5m" or "resume". */
  target: string
  outcome: 'running' | 'success' | 'failed' | 'refused' | 'unknown'
  detail?: string
  finished?: number
  unit?: string
}

export type Fleet = {
  hosts: FleetHost[]
  newest: Nixpkgs | null
  lock: Nixpkgs | null
  /** The newest configuration commit built or running anywhere. */
  config: ConfigCommit | null
}

// Actions (cmd/fleet-agent, internal/action, internal/tailnet).

export type UnitState = {
  /** systemd's: active, activating, inactive, failed, ... */
  activeState: string
  /** How the last run ended: success, exit-code, ... */
  result?: string
  /** When activeState last changed, unix seconds. */
  changed?: number
  /** The host's boot ID; a new one means the host rebooted. */
  boot?: string
}

export type Action = UnitState & { name: string; description: string; unit: string }

export type Actions = { actions: Action[]; rollback: boolean; deploy: boolean }

/** What switching to a build would do to units, by verb ("stop",
 *  "restart", "reload", "start", "NOT stop"), from dry-activate. */
export type Activation = {
  units: Record<string, string[]>
  text: string
  /** NixOS-wide user units that differ from the running system, by
   *  "changed", "added", "removed". A switch doesn't restart them. */
  user?: Record<string, string[]>
}

/** The configuration built at a git revision, ready to deploy
 *  (internal/deploy). */
export type Build = System & {
  rev: string
  /** The commit's time, unix seconds. */
  lastModified?: number
  url?: string
  /** When the build finished, unix seconds. */
  built: number
  activation: Activation
}

export type WhoAmI = {
  identity: { node: string; login?: string; tags?: string[] } | null
  operator: boolean
}

/** A start job systemd accepted. */
export type Started = { unit: string; started: number; boot?: string }

/** One journalctl JSON entry. MESSAGE is a byte array when it isn't UTF-8. */
export type LogEntry = {
  __CURSOR: string
  __REALTIME_TIMESTAMP: string // microseconds
  MESSAGE?: string | number[] | null
  PRIORITY?: string
}

/** A reply that isn't 2xx: the server answered, unlike a network error. */
export class HttpError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message)
  }
}

async function get<T>(path: string): Promise<T> {
  const r = await fetch(path)
  if (!r.ok) throw new HttpError(`${path}: ${r.status} ${await r.text()}`, r.status)
  return r.json()
}

async function post<T>(path: string): Promise<T> {
  const r = await fetch(path, { method: 'POST' })
  if (!r.ok) throw new Error((await r.text()).trim() || `${r.status} ${r.statusText}`)
  return r.json()
}

/** Who the server serving this page thinks we are. Through a hub, that's
 *  the hub's verdict: agents see the hub as the caller, not us. */
export const whoami = () => get<WhoAmI>('/api/whoami')

/** The hub's overview, or null when this page is served by an agent. */
export async function getFleet(): Promise<Fleet | null> {
  const r = await fetch('/api/fleet')
  if (r.status === 404) return null
  if (!r.ok) throw new Error(`/api/fleet: ${r.status} ${await r.text()}`)
  return r.json()
}

/** The hub's activity log, newest first; one host's when host is given. */
export const getActivity = (limit = 50, host?: string) =>
  get<ActivityEntry[]>(`/api/activity?limit=${limit}${host ? `&host=${encodeURIComponent(host)}` : ''}`)

// The hub's CVE scans (internal/cve, with -cve-dir).

export type CveFinding = {
  pname: string
  version: string
  id: string
  score?: number
  /** "critical", "high", "medium", "low", or absent when unscored. */
  severity?: string
  published: string
  summary: string
  /** The oldest release the advisory says is fixed, if it names one. */
  fixed?: string
}

export type CveResult = {
  host: string
  /** The system scanned; absent until the first scan. */
  path?: string
  scanned?: string
  /** When the hub's NVD index was refreshed. */
  updated?: string
  packages: number
  findings: CveFinding[]
  error?: string
}

export type CveSummary = {
  host: string
  path?: string
  scanned?: string
  updated?: string
  /** Distinct CVEs, not findings: one CVE in three ffmpeg versions is one. */
  total: number
  severity: Record<string, number>
  /** Critical or high CVEs with a fixed release named: an upgrade clears them. */
  fixable: number
  error?: string
}

/** Every host's CVE counts, or null when the hub doesn't scan. */
export async function getCveSummaries(): Promise<CveSummary[] | null> {
  const r = await fetch('/api/cve')
  if (r.status === 404) return null
  if (!r.ok) throw new Error(`/api/cve: ${r.status} ${await r.text()}`)
  return r.json()
}

/** One host's findings, worst first; null when the hub doesn't scan. */
export async function getCve(host: string): Promise<CveResult | null> {
  const r = await fetch(`/api/cve/${encodeURIComponent(host)}`)
  if (r.status === 404) return null
  if (!r.ok) throw new Error(`CVE scan: ${r.status} ${await r.text()}`)
  return r.json()
}

const diffs = new Map<string, Promise<Diff>>()

/** One agent's API: at the root when the page is served by the agent,
 *  under /api/hosts/{name} through the hub. */
export function agent(base = '') {
  return {
    getHost: () => get<Host>(`${base}/api/host`),
    getSizes: () => get<Record<string, number>>(`${base}/api/sizes`),
    getInputs: () => get<Input[]>(`${base}/api/inputs`),
    getActions: () => get<Actions>(`${base}/api/actions`),
    getUnit: (unit: string) => get<UnitState>(`${base}/api/unit?unit=${encodeURIComponent(unit)}`),
    runAction: (name: string) => post<Started>(`${base}/api/actions/${encodeURIComponent(name)}`),
    rollback: (generation: number) => post<Started>(`${base}/api/rollback/${generation}`),
    getBuilds: () => get<Build[]>(`${base}/api/builds`),
    getHealth: () => get<Health>(`${base}/api/health`),
    /** Null when the host has no blocky (or its agent predates it). */
    getBlocky: () =>
      get<Blocky>(`${base}/api/blocky`).catch((e) => {
        if (e instanceof HttpError && e.status === 404) return null
        throw e
      }),
    pauseBlocky: (minutes: number) => post<Blocky>(`${base}/api/blocky/pause?minutes=${minutes}`),
    resumeBlocky: () => post<Blocky>(`${base}/api/blocky/resume`),
    /** Build the configuration at a full revision, or "head". */
    build: (ref: string) => post<Started>(`${base}/api/build/${ref}`),
    deploy: (rev: string) => post<Started>(`${base}/api/deploy/${rev}`),
    logURL: (unit: string, since: number) => `${base}/api/log?unit=${encodeURIComponent(unit)}&since=${since}`,

    /** Diffs are between immutable store paths, so cache them for the
     *  page's lifetime. A revision built again can land on another path
     *  (its flags may override inputs), so builds aren't cached. */
    getDiff(from: Selector, to: Selector): Promise<Diff> {
      const key = `${base}:${from}→${to}`
      if (key.includes('build:')) diffs.delete(key)
      let d = diffs.get(key)
      if (!d) {
        d = get<Diff>(`${base}/api/diff?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`)
        d.catch(() => diffs.delete(key))
        diffs.set(key, d)
      }
      return d
    },
  }
}
