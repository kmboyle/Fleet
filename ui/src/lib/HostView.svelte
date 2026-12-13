<script lang="ts">
  import type { Snippet } from 'svelte'
  import { agent, type Diff, type Host, type Input } from './api'
  import DiffView from './DiffView.svelte'
  import { duration } from './format'
  import Inputs from './Inputs.svelte'
  import Timeline, { type Selection } from './Timeline.svelte'

  // base: where the agent's API is; nav: a way back to the fleet, through
  // the hub.
  let { base = '', nav }: { base?: string; nav?: Snippet } = $props()
  // The parent remounts this view (a #key block) when base changes.
  // svelte-ignore state_referenced_locally
  const { getDiff, getHost, getInputs, getSizes } = agent(base)

  let host = $state.raw<Host>()
  let sizes = $state<Record<string, number>>({})
  let inputs = $state<Input[]>([])
  let error = $state('')

  let selected = $state<Selection | null>(null)
  let diff = $state.raw<Diff>()
  let diffError = $state('')

  getHost()
    .then((h) => {
      host = h
      // Start on what changed since boot if that differs, else the latest
      // generation.
      const gens = h.generations
      if (h.booted.path && h.booted.path !== h.running.path) {
        selected = { from: 'booted', to: 'running', title: 'Since boot' }
      } else if (gens.length > 1) {
        const [a, b] = gens.slice(-2)
        selected = { from: String(a.number), to: String(b.number), title: `#${a.number} → #${b.number}` }
      }
    })
    .catch((e) => (error = String(e)))
  // Sizes need a closure walk per generation: slow once, then cached.
  getSizes().then((s) => (sizes = s)).catch(() => {})
  getInputs().then((i) => (inputs = i)).catch(() => {})

  $effect(() => {
    if (!selected) return
    let stale = false
    diff = undefined
    diffError = ''
    getDiff(selected.from, selected.to)
      .then((d) => !stale && (diff = d))
      .catch((e) => !stale && (diffError = String(e)))
    return () => (stale = true)
  })

  const rebootNote = $derived.by(() => {
    if (!host?.booted.path || host.booted.path === host.running.path) return ''
    return host.booted.kernel === host.running.kernel
      ? 'The kernel is unchanged, so no reboot is needed for it.'
      : `The kernel changed (${host.booted.kernel} → ${host.running.kernel}): reboot to run it.`
  })
</script>

<main>
  {@render nav?.()}
  {#if error}
    <p class="error">Can't reach the agent: {error}</p>
  {:else if !host}
    <p class="muted">Loading…</p>
  {:else}
    <header class="host">
      <div>
        <h1>{host.hostname}</h1>
        <div class="facts">
          <span>NixOS <b>{host.running.nixosVersion}</b></span>
          <span>kernel <b>{host.running.kernel}</b></span>
          <span>up <b>{duration(host.uptimeSec)}</b></span>
          <span><b>{host.generations.length}</b> generations kept</span>
        </div>
      </div>
      {#if rebootNote}
        <p class="callout">
          Running a newer system than it booted. {rebootNote}
        </p>
      {/if}
    </header>

    <div class="grid">
      <section aria-label="Generations">
        <h2 class="section">Timeline</h2>
        <Timeline {host} {sizes} {selected} {getDiff} onselect={(s) => (selected = s)} />
      </section>

      <div class="right">
        {#if diffError}
          <p class="error">{diffError}</p>
        {:else if diff && selected}
          <DiffView title={selected.title} {diff} />
        {:else if selected}
          <div class="card loading">Comparing closures…</div>
        {/if}
        <Inputs {inputs} runningVersion={host.running.nixosVersion} />
      </div>
    </div>
  {/if}
</main>

<style>
  main {
    max-width: 1300px;
    margin: 0 auto;
    padding: clamp(1rem, 3vw, 2rem);
  }
  .host {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    justify-content: space-between;
    gap: 1rem;
    margin-bottom: 1.75rem;
  }
  h1 {
    margin: 0 0 0.35rem;
    font-size: clamp(1.6rem, 4vw, 2.2rem);
    letter-spacing: -0.02em;
    font-family: var(--mono);
  }
  .facts {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem 1.1rem;
    color: var(--muted);
    font-size: 0.9rem;
  }
  .facts b {
    color: var(--text);
    font-weight: 600;
  }
  .callout {
    margin: 0;
    max-width: 30rem;
    padding: 0.6rem 0.85rem;
    border-radius: var(--radius);
    background: var(--change-soft);
    color: var(--text);
    font-size: 0.9rem;
    border-left: 3px solid var(--change);
  }
  .grid {
    display: grid;
    grid-template-columns: minmax(18rem, 26rem) minmax(0, 1fr);
    gap: 1.5rem;
    align-items: start;
  }
  @media (max-width: 860px) {
    .grid {
      grid-template-columns: 1fr;
    }
  }
  .section {
    margin: 0 0 0.75rem;
    font-size: 0.8rem;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    color: var(--muted);
  }
  .right {
    display: grid;
    gap: 1.5rem;
    min-width: 0;
  }
  .loading {
    padding: 1.25rem;
    color: var(--muted);
  }
  .error {
    color: var(--remove);
  }
</style>
