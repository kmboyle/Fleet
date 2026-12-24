<script lang="ts">
  import type { agent, Blocky } from './api'
  import { useCommands } from './commands.svelte'

  // DNS blocking on a host running blocky (services.fleet-agent.blocky):
  // whether it's on, and for operators a pause that ends by itself.
  let { api, operator }: { api: ReturnType<typeof agent>; operator: boolean } = $props()

  const PAUSE_MINUTES = 5

  let status = $state.raw<Blocky | null>(null)
  let error = $state('')
  let busy = $state(false)
  // When a pause ends, by this browser's clock; ticks down between polls.
  let until = $state(0)
  let now = $state(Date.now())

  function show(s: Blocky | null) {
    status = s
    error = ''
    until = s && !s.enabled && s.autoEnableInSec ? Date.now() + s.autoEnableInSec * 1000 : 0
  }

  const load = () =>
    api
      .getBlocky()
      .then(show)
      .catch((e) => (error = String(e.message ?? e)))
  load()
  $effect(() => {
    const t = setInterval(load, 30_000)
    return () => clearInterval(t)
  })
  $effect(() => {
    if (!until) return
    const t = setInterval(() => {
      now = Date.now()
      // Blocky turns itself back on; ask once it should have.
      if (now >= until + 1000) {
        until = 0
        load()
      }
    }, 1000)
    return () => clearInterval(t)
  })

  const left = $derived(Math.max(0, Math.ceil((until - now) / 1000)))
  const clock = (s: number) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`

  async function change(f: () => Promise<Blocky>) {
    busy = true
    try {
      show(await f())
      now = Date.now()
    } catch (e) {
      error = String((e as Error).message ?? e)
    } finally {
      busy = false
    }
  }

  useCommands(() =>
    !operator || !status || busy
      ? []
      : status.enabled
        ? [
            {
              id: 'blocky:pause',
              title: `Pause DNS blocking ${PAUSE_MINUTES} min`,
              group: 'DNS blocking',
              order: 1,
              instant: true,
              keywords: 'blocky ads',
              run: () => change(() => api.pauseBlocky(PAUSE_MINUTES)),
            },
          ]
        : [
            {
              id: 'blocky:resume',
              title: 'Resume DNS blocking',
              group: 'DNS blocking',
              order: 1,
              instant: true,
              keywords: 'blocky ads',
              run: () => change(api.resumeBlocky),
            },
          ],
  )
</script>

{#if status || error}
  <div class="blocky" class:off={status && !status.enabled} class:bad={error && !status}>
    <i aria-hidden="true"></i>
    {#if error && !status}
      <span>DNS blocking: <span class="muted">blocky isn't answering</span></span>
    {:else if status?.enabled}
      <span>DNS blocking <b>on</b></span>
      {#if operator}
        <button disabled={busy} title="Turn ad blocking off for {PAUSE_MINUTES} minutes; blocky turns it back on by itself" onclick={() => change(() => api.pauseBlocky(PAUSE_MINUTES))}>
          pause {PAUSE_MINUTES} min
        </button>
      {/if}
    {:else if status}
      <span title={status.disabledGroups?.length ? `Groups off: ${status.disabledGroups.join(', ')}` : undefined}>
        DNS blocking <b>paused</b>
        {#if until}<span class="muted">· back on in <span class="mono">{clock(left)}</span></span>{:else}<span class="muted">· no end set</span>{/if}
      </span>
      {#if operator}
        <button disabled={busy} onclick={() => change(api.resumeBlocky)}>resume now</button>
      {/if}
    {/if}
    {#if error && status}<span class="err">{error}</span>{/if}
  </div>
{/if}

<style>
  .blocky {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
    margin-top: 0.6rem;
    font-size: 0.85rem;
  }
  .blocky b {
    font-weight: 600;
  }
  i {
    width: 0.5rem;
    height: 0.5rem;
    border-radius: 50%;
    background: var(--ok);
  }
  .off i {
    background: var(--change);
  }
  .off b {
    color: var(--change);
  }
  .bad i {
    background: var(--remove);
  }
  button {
    padding: 0.2rem 0.7rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    box-shadow: var(--shadow);
    font-size: 0.82rem;
    font-weight: 550;
    cursor: pointer;
  }
  button:hover:not(:disabled) {
    border-color: var(--accent);
  }
  button:disabled {
    opacity: 0.6;
    cursor: progress;
  }
  .err {
    color: var(--remove);
  }
</style>
