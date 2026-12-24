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
