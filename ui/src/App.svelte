<script lang="ts">
  import { getFleet, type Fleet } from './lib/api'
  import CommandPalette from './lib/CommandPalette.svelte'
  import { useCommands } from './lib/commands.svelte'
  import FleetView from './lib/FleetView.svelte'
  import HostView from './lib/HostView.svelte'
  import { outdated } from './lib/version'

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

  // A tab left open across a deploy of the hub (or agent) still runs the
  // old UI; offer the new one. Checked every minute and when the tab comes
  // back into view.
  let stale = $state(false)
  async function checkVersion() {
    if (stale || document.hidden) return
    stale = await outdated().catch(() => false)
  }
  $effect(() => {
    const t = setInterval(checkVersion, 60_000)
    return () => clearInterval(t)
  })

  const hostName = $derived(hash.match(/^#\/hosts\/([^/]+)$/)?.[1])
  const fleetHost = $derived(fleet?.hosts.find((h) => h.name === hostName))

  useCommands(() => [
    ...(stale ? [{ id: 'reload', title: 'Reload to the new version', group: 'Fleet', run: () => location.reload() }] : []),
    ...(mode === 'hub' && hostName
      ? [{ id: 'go:fleet', title: 'Fleet overview', group: 'Go to', keywords: 'home back', run: () => (location.hash = '#/') }]
      : []),
    ...(fleet?.hosts ?? [])
      .filter((h) => h.hostname && h.name !== hostName)
      .map((h) => ({
        id: `go:${h.name}`,
        title: h.name,
        group: 'Go to',
        hint: h.reachable ? undefined : 'offline',
        keywords: 'host open',
        run: () => (location.hash = `#/hosts/${encodeURIComponent(h.name)}`),
      })),
  ])
</script>

<svelte:window onhashchange={() => (hash = location.hash)} />
<svelte:document onvisibilitychange={checkVersion} />

<CommandPalette />

{#if stale}
  <div class="stale" role="status">
    Fleet was updated since this page loaded.
    <button onclick={() => location.reload()}>Reload</button>
  </div>
{/if}

{#if mode === 'agent'}
  <HostView />
{:else if mode === 'hub' && hostName}
  {#key hostName}
    <HostView base="/api/hosts/{hostName}" name={hostName} behind={fleetHost} newest={fleet?.config}>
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
  .stale {
    position: sticky;
    top: 0;
    z-index: 10;
    display: flex;
    gap: 0.75rem;
    align-items: center;
    justify-content: center;
    padding: 0.5rem 1rem;
    background: var(--accent-soft);
    color: var(--accent-text);
    border-bottom: 1px solid var(--border);
    font-size: 0.9rem;
  }
</style>
