export function bytes(n: number): string {
  const abs = Math.abs(n)
  if (abs >= 1024 ** 3) return `${(n / 1024 ** 3).toFixed(2)} GiB`
  if (abs >= 1024 ** 2) return `${(n / 1024 ** 2).toFixed(1)} MiB`
  if (abs >= 1024) return `${(n / 1024).toFixed(0)} KiB`
  return `${n} B`
}

export const signedBytes = (n: number) => (n > 0 ? '+' : n < 0 ? '−' : '±') + bytes(Math.abs(n))

const rtf = new Intl.RelativeTimeFormat('en', { numeric: 'auto' })

/** "yesterday", "3 days ago", "2 months ago". */
export function ago(unix: number, now = Date.now() / 1000): string {
  const s = unix - now
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ['year', 365 * 86400],
    ['month', 30 * 86400],
    ['day', 86400],
    ['hour', 3600],
    ['minute', 60],
  ]
  for (const [unit, size] of units) {
    if (Math.abs(s) >= size) return rtf.format(Math.round(s / size), unit)
  }
  return 'just now'
}

export const days = (unix: number, now = Date.now() / 1000) => Math.floor((now - unix) / 86400)

export function date(unix: number): string {
  return new Date(unix * 1000).toLocaleDateString(undefined, {
    month: 'short',
    day: 'numeric',
    year: new Date(unix * 1000).getFullYear() === new Date().getFullYear() ? undefined : 'numeric',
  })
}

export function duration(sec: number): string {
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  return d ? `${d}d ${h}h` : `${h}h ${Math.floor((sec % 3600) / 60)}m`
}

/** How a package's version set changed: "262" -> "259.3, 262" is a version
 *  added alongside, not a replacement. */
export function versionChange(from: string[] = [], to: string[] = []) {
  return {
    kept: from.filter((v) => to.includes(v)),
    removed: from.filter((v) => !to.includes(v)),
    added: to.filter((v) => !from.includes(v)),
  }
}

export type Age = { key: 'fresh' | 'ok' | 'aging' | 'stale'; label: string }

export function age(d: number): Age {
  if (d < 30) return { key: 'fresh', label: 'fresh' }
  if (d < 90) return { key: 'ok', label: 'ok' }
  if (d < 180) return { key: 'aging', label: 'aging' }
  return { key: 'stale', label: 'stale' }
}

/** The nixpkgs commit date in a NixOS version ("26.11.20261023.3ec6363"),
 *  as YYYY-MM-DD; undefined without one. */
export function nixpkgsDate(version = ''): string | undefined {
  const m = version.match(/\.(\d{4})(\d{2})(\d{2})\.[0-9a-f]+$/)
  return m ? `${m[1]}-${m[2]}-${m[3]}` : undefined
}

export const isoDate = (unix: number) => new Date(unix * 1000).toISOString().slice(0, 10)
