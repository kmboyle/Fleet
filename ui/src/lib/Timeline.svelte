<script lang="ts" module>
  import type { Selector } from './api'

  /** A comparison the diff panel shows. */
  export type Selection = { from: Selector; to: Selector; title: string }
</script>

<script lang="ts">
  import type { Diff, Host } from './api'
  import { ago, bytes, date } from './format'

  let {
    host,
    sizes,
    selected,
    onselect,
    getDiff,
    onswitch,
  }: {
    host: Host
    sizes: Record<string, number>
    selected: Selection | null
    onselect: (s: Selection) => void
    getDiff: (from: Selector, to: Selector) => Promise<Diff>
    /** Offer switching to a generation (operators, with rollback on). */
    onswitch?: (generation: number) => void
  } = $props()

  type Entry =
    | { kind: 'gen'; at: number; number: number; prev?: number }
    | { kind: 'boot'; at: number }

  const bootedAt = $derived(Math.floor(Date.now() / 1000) - host.uptimeSec)
  // The booted system is its own event when it isn't the running one.
  const showBoot = $derived(!!host.booted.path && host.booted.path !== host.running.path)

  const entries = $derived.by(() => {
    const gens = host.generations
    const out: Entry[] = gens.map((g, i) => ({
      kind: 'gen',
      at: g.created,
      number: g.number,
      prev: gens[i - 1]?.number,
    }))
    if (showBoot) out.push({ kind: 'boot', at: bootedAt })
    return out.sort((a, b) => b.at - a.at)
  })

  const gen = (n: number) => host.generations.find((g) => g.number === n)!

  // Each entry's summary loads on its own; the agent caches closures, so
  // after the first few these are instant.
  let summaries = $state<Record<string, Diff>>({})
  $effect(() => {
    for (const e of entries) {
      if (e.kind === 'gen' && e.prev !== undefined) {
        const key = String(e.number)
        getDiff(String(e.prev), key).then((d) => (summaries[key] = d))
      }
    }
    if (showBoot) getDiff('booted', 'running').then((d) => (summaries.boot = d))
  })

  const isSelected = (from: Selector, to: Selector) => selected?.from === from && selected?.to === to
</script>

{#snippet tally(d: Diff | undefined)}
  {#if !d}
    <span class="tally"><span class="rebuilt">…</span></span>
  {:else if !d.added.length && !d.removed.length && !d.updated.length}
    <span class="tally"><span class="rebuilt">no package changes · {d.rebuilt} rebuilt</span></span>
  {:else}
    <span class="tally">
      {#if d.added.length}<span class="add">+{d.added.length}</span>{/if}
      {#if d.removed.length}<span class="remove">−{d.removed.length}</span>{/if}
      {#if d.updated.length}<span class="change">~{d.updated.length}</span>{/if}
      <span class="rebuilt">{d.rebuilt} rebuilt</span>
    </span>
  {/if}
{/snippet}

<ol class="timeline">
  {#each entries as e (e.kind === 'gen' ? e.number : 'boot')}
    {#if e.kind === 'gen'}
      {@const g = gen(e.number)}
      {@const sel = e.prev !== undefined && isSelected(String(e.prev), String(e.number))}
      <li class:selected={sel} class:current={g.current}>
        <span class="dot" aria-hidden="true"></span>
        <button
          class="entry"
          disabled={e.prev === undefined}
          aria-pressed={sel}
          onclick={() =>
            onselect({ from: String(e.prev), to: String(e.number), title: `#${e.prev} → #${e.number}` })}
        >
          <div class="head">
            <span class="num">#{g.number}</span>
            {#if g.current}<span class="badge current">next boot</span>{/if}
            {#if g.running}<span class="badge running">running</span>{/if}
            {#if g.booted}<span class="badge booted">booted</span>{/if}
            <span class="when" title={new Date(g.created * 1000).toLocaleString()}>
              {date(g.created)} · {ago(g.created)}
            </span>
          </div>
          <div class="sub">
            {#if e.prev === undefined}
              <span class="muted">oldest generation kept</span>
            {:else}
              {@render tally(summaries[String(e.number)])}
            {/if}
            {#if sizes[g.number] !== undefined}<span class="size">{bytes(sizes[g.number])}</span>{/if}
          </div>
        </button>
        {#if onswitch && !g.running}
          <button class="switch" onclick={() => onswitch(g.number)}>Switch to #{g.number}…</button>
        {/if}
      </li>
    {:else}
      {@const sel = isSelected('booted', 'running')}
      <li class="boot" class:selected={sel}>
        <span class="dot" aria-hidden="true"></span>
        <button
          class="entry"
          aria-pressed={sel}
          onclick={() => onselect({ from: 'booted', to: 'running', title: 'Since boot' })}
        >
          <div class="head">
            <span class="num">Booted</span>
            <span class="badge booted">
              {host.bootedGeneration === null ? 'generation since deleted' : `#${host.bootedGeneration}`}
            </span>
            <span class="when">{date(e.at)} · {ago(e.at)}</span>
          </div>
          <div class="sub">
            <span class="muted">running has since changed:</span>
            {@render tally(summaries.boot)}
          </div>
        </button>
      </li>
    {/if}
  {/each}
</ol>

<style>
  .timeline {
    list-style: none;
    margin: 0;
    padding: 0;
    position: relative;
  }
  /* The rail */
  .timeline::before {
    content: '';
    position: absolute;
    left: 0.55rem;
    top: 0.9rem;
    bottom: 0.9rem;
    width: 2px;
    background: var(--border);
  }
  li {
    position: relative;
    padding-left: 1.75rem;
    margin-bottom: 0.5rem;
  }
  .dot {
    position: absolute;
    left: 0.2rem;
    top: 1.05rem;
    width: 0.8rem;
    height: 0.8rem;
    border-radius: 50%;
    background: var(--surface);
    border: 2px solid var(--muted);
  }
  li.current .dot {
    background: var(--accent);
    border-color: var(--accent);
  }
  li.boot .dot {
    border-style: dashed;
    border-color: var(--change);
  }
  .entry {
    display: block;
    width: 100%;
    padding: 0.65rem 0.85rem;
    text-align: left;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    cursor: pointer;
    transition: border-color 0.15s, background 0.15s;
  }
  .entry:disabled {
    cursor: default;
  }
  .entry:not(:disabled):hover {
    border-color: var(--accent);
  }
  li.selected .entry {
    border-color: var(--accent);
    background: var(--accent-soft);
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.4rem;
  }
  .num {
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }
  .when {
    margin-left: auto;
    color: var(--muted);
    font-size: 0.8rem;
  }
  .badge {
    padding: 0.05rem 0.45rem;
    border-radius: 999px;
    font-size: 0.7rem;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    background: var(--surface-2);
    color: var(--muted);
  }
  .badge.current {
    background: var(--accent);
    color: var(--surface);
  }
  .badge.running {
    background: var(--add-soft);
    color: var(--add);
  }
  .badge.booted {
    background: var(--change-soft);
    color: var(--change);
  }
  .sub {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.4rem;
    margin-top: 0.35rem;
    font-size: 0.85rem;
  }
  /* Over the row's size, on the selected row and on hover or focus, so
     showing it doesn't move the rows below. */
  .switch {
    position: absolute;
    right: 0.6rem;
    bottom: 0.45rem;
    padding: 0.15rem 0.55rem;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--surface);
    color: var(--muted);
    font-size: 0.78rem;
    cursor: pointer;
    opacity: 0;
    pointer-events: none;
  }
  li.selected .switch,
  li:hover .switch,
  .switch:focus-visible {
    opacity: 1;
    pointer-events: auto;
  }
  .switch:hover {
    border-color: var(--remove);
    color: var(--remove);
  }
  .size {
    margin-left: auto;
    color: var(--muted);
    font-size: 0.8rem;
    font-variant-numeric: tabular-nums;
  }
</style>
