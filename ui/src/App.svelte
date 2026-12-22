<script lang="ts">
  import { getFleet, type Fleet } from './lib/api'
  import FleetView from './lib/FleetView.svelte'
  import HostView from './lib/HostView.svelte'

  // Served by the hub: a fleet overview, and #/hosts/{name} for one host
  // through its proxy. Served by an agent: that host alone.
  let mode = $state<'loading' | 'hub' | 'agent'>('loading')
  let fleet = $state.raw<Fleet>()
  let error = $state('')
  let hash = $state(location.hash)

  async function refresh() {
    try {
      const f = await getFleet()
      if (!f) {
        mode = 'agent'
        return
      }
      fleet = f
      mode = 'hub'
      error = ''
    } catch (e) {
      error = String(e)
    }
  }

  refresh()
  // The hub polls agents every minute or so; keep up with it.
  $effect(() => {
    if (mode !== 'hub') return
    const t = setInterval(refresh, 30_000)
    return () => clearInterval(t)
  })

  const hostName = $derived(hash.match(/^#\/hosts\/([^/]+)$/)?.[1])
  const fleetHost = $derived(fleet?.hosts.find((h) => h.name === hostName))
</script>

<svelte:window onhashchange={() => (hash = location.hash)} />

{#if mode === 'agent'}
  <HostView />
{:else if mode === 'hub' && hostName}
  {#key hostName}
    <HostView base="/api/hosts/{hostName}" behind={fleetHost} newest={fleet?.config}>
      {#snippet nav()}
        <a class="back" href="#/">← Fleet</a>
      {/snippet}
    </HostView>
  {/key}
{:else}
  <main>
    {#if error}
      <p class="error">Can't reach the hub: {error}</p>
    {/if}
    {#if fleet}
      <FleetView {fleet} />
    {:else if !error}
      <p class="muted">Loading…</p>
    {/if}
  </main>
{/if}

<style>
  main {
    max-width: 1300px;
    margin: 0 auto;
    padding: clamp(1rem, 3vw, 2rem);
  }
  .back {
    display: inline-block;
    margin-bottom: 1rem;
    font-size: 0.9rem;
    text-decoration: none;
  }
  .back:hover {
    text-decoration: underline;
  }
  .error {
    color: var(--remove);
  }
</style>
