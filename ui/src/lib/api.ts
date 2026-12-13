// Types mirror the agent's JSON (cmd/fleet-agent).

export type System = {
  path: string
  nixosVersion?: string
  nixpkgsRev?: string
  kernel?: string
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

/** A generation number, "running", or "booted". */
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
  generation?: number
  generationCreated?: number
  generations: number
  nixpkgs?: Nixpkgs
  locked?: Nixpkgs
  rebootPending: boolean
  kernelChanged: boolean
  upgrade?: Upgrade
  behind: ('fleet' | 'lock')[]
}

export type Fleet = { hosts: FleetHost[]; newest: Nixpkgs | null; lock: Nixpkgs | null }

async function get<T>(path: string): Promise<T> {
  const r = await fetch(path)
  if (!r.ok) throw new Error(`${path}: ${r.status} ${await r.text()}`)
  return r.json()
}

/** The hub's overview, or null when this page is served by an agent. */
export async function getFleet(): Promise<Fleet | null> {
  const r = await fetch('/api/fleet')
  if (r.status === 404) return null
  if (!r.ok) throw new Error(`/api/fleet: ${r.status} ${await r.text()}`)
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

    /** Diffs are between immutable store paths, so cache them for the
     *  page's lifetime. */
    getDiff(from: Selector, to: Selector): Promise<Diff> {
      const key = `${base}:${from}→${to}`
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
