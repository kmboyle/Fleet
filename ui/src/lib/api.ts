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

async function get<T>(path: string): Promise<T> {
  const r = await fetch(path)
  if (!r.ok) throw new Error(`${path}: ${r.status} ${await r.text()}`)
  return r.json()
}

export const getHost = () => get<Host>('/api/host')
export const getSizes = () => get<Record<string, number>>('/api/sizes')
export const getInputs = () => get<Input[]>('/api/inputs')

const diffs = new Map<string, Promise<Diff>>()

/** Diffs are between immutable store paths, so cache them for the page's
 *  lifetime. */
export function getDiff(from: Selector, to: Selector): Promise<Diff> {
  const key = `${from}→${to}`
  let d = diffs.get(key)
  if (!d) {
    d = get<Diff>(`/api/diff?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`)
    d.catch(() => diffs.delete(key))
    diffs.set(key, d)
  }
  return d
}
