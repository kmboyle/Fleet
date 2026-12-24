import { untrack } from 'svelte'

// What the Ctrl+K palette offers. Each view registers the commands that
// make sense where it is (a host page its actions, the overview its fleet
// actions), so the palette only lists what the page could do by a click.

export type Command = {
  /** Unique among what's registered at once. */
  id: string
  title: string
  /** Where it applies: "Go to", a host's name, "Fleet". */
  group: string
  /** Shown faded after the title. */
  hint?: string
  /** Extra words to match on. */
  keywords?: string
  /** Sorts after the page's own commands when higher (default 0): for
   *  side panels, whose commands shouldn't be the one Enter runs first. */
  order?: number
  /** Opens a confirmation (typed for the dangerous ones), never acts at once. */
  danger?: boolean
  /** Acts at once, with no confirmation: kept out of Recent, so Ctrl+K,
   *  Enter can't repeat it by accident. */
  instant?: boolean
  run: () => void
}

type Source = () => Command[]

let sources = $state.raw<Source[]>([])

/** Offer commands while the calling component is mounted. Call it during
 *  component setup; `get` is read each time the palette opens, so it can
 *  depend on the component's state. */
export function useCommands(get: Source) {
  $effect(() => {
    untrack(() => (sources = [...sources, get]))
    return () => untrack(() => (sources = sources.filter((s) => s !== get)))
  })
}

/** Every registered command, the most recently mounted view's first (a
 *  host page's own commands before the app's navigation), then by order. */
export function allCommands(): Command[] {
  return [...sources]
    .reverse()
    .flatMap((s) => s())
    .sort((a, b) => (a.order ?? 0) - (b.order ?? 0))
}

/** Commands matching every word of the query, best first: titles that
 *  start with the query, then titles containing it, then the rest. */
export function search(commands: Command[], query: string): Command[] {
  const q = query.trim().toLowerCase()
  if (!q) return commands
  const words = q.split(/\s+/)
  const rank = (c: Command) => {
    const t = c.title.toLowerCase()
    return t.startsWith(q) ? 0 : t.includes(q) ? 1 : 2
  }
  return commands
    .filter((c) => {
      const hay = `${c.title} ${c.group} ${c.hint ?? ''} ${c.keywords ?? ''}`.toLowerCase()
      return words.every((w) => hay.includes(w))
    })
    .map((c, i) => ({ c, i, r: rank(c) }))
    .sort((a, b) => a.r - b.r || a.i - b.i)
    .map((x) => x.c)
}

// Recently run commands, by id, newest first; kept in this browser.
const RECENT_KEY = 'fleet:recent-commands'
const RECENT_MAX = 5

export function recentIds(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(RECENT_KEY) ?? '[]')
    return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []
  } catch {
    return []
  }
}

/** Note that c ran, unless it acts at once. */
export function remember(c: Command) {
  if (c.instant) return
  const ids = [c.id, ...recentIds().filter((id) => id !== c.id)].slice(0, 20)
  try {
    localStorage.setItem(RECENT_KEY, JSON.stringify(ids))
  } catch {
    // Storage off or full: no Recent, nothing else lost.
  }
}

/** The commands with a recent ones first, under "Recent": those this
 *  page offers now, at most RECENT_MAX. */
export function withRecent(commands: Command[], ids = recentIds()): Command[] {
  const byId = new Map(commands.map((c) => [c.id, c]))
  const recent = ids
    .map((id) => byId.get(id))
    .filter((c): c is Command => !!c && !c.instant)
    .slice(0, RECENT_MAX)
  if (!recent.length) return commands
  const taken = new Set(recent.map((c) => c.id))
  return [...recent.map((c) => ({ ...c, group: 'Recent', hint: c.hint ?? c.group })), ...commands.filter((c) => !taken.has(c.id))]
}
