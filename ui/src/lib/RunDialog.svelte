<script lang="ts" module>
  import { HttpError, type Action, type Activation, type Diff, type LogEntry, type Started, type UnitState, type agent } from './api'

  /** Something to start on a host: an action, or a switch to a generation. */
  export type Job = {
    /** The host's name, typed to confirm a dangerous job. */
    host: string
    title: string
    description?: string
    danger: boolean
    /** For a rollback or a deploy: what would change, running → that system. */
    diff?: Promise<Diff>
    /** For a deploy: what the switch would do to units. */
    activation?: Activation
    api: ReturnType<typeof agent>
    start: () => Promise<Started>
    ondone?: () => void
    /** For a switch: whether the host now runs what the job switched to.
     *  The dialog asks when the agent stops knowing the job's unit, as an
     *  agent from before Fleet's units were always readable does once a
     *  switch has put it in place. */
    landed?: () => Promise<boolean>
    /** A next step offered once the job succeeds (a build's deploy). */
    then?: { label: string; open: () => void }
  }

  // The verbs dry-activate reports, in the order a switch does them.
  const verbs: [string, string][] = [
    ['stop', 'Stops'],
    ['restart', 'Restarts'],
    ['reload', 'Reloads'],
    ['start', 'Starts'],
    ['NOT stop', 'Leaves running (changed)'],
  ]

  // User units (etc/systemd/user): the switch reloads user managers but
  // restarts nothing, so a changed unit runs the old way until restarted.
  const userVerbs: [string, string][] = [
    ['changed', 'User units changed (restart by hand)'],
    ['added', 'User units added'],
    ['removed', 'User units removed'],
  ]

  /** Targets that take the host down (or away); the agent's action.shutdown. */
  const shutdownTarget = /^(reboot|poweroff|halt|kexec|soft-reboot)\.target$/

  /** Units that take the host down (or away) when they start. */
  export const dangerous = (a: Action) => shutdownTarget.test(a.unit) || /reboot|poweroff|shutdown/.test(a.name)
</script>

<script lang="ts">
  import { onMount } from 'svelte'

  let { job, onclose }: { job: Job; onclose: () => void } = $props()

  type Phase = 'confirm' | 'starting' | 'running' | 'done' | 'failed'
  let phase = $state<Phase>('confirm')
  let typed = $state('')
  let error = $state('')
  let started = $state.raw<Started>()
  let unit = $state.raw<UnitState>()
  let unreachable = $state(false)
  /** The agent stopped knowing the unit; the outcome came from `landed`. */
  let untracked = $state(false)
  /** Seconds from the start until the host answered from a new boot. */
  let backAfter = $state<number>()
  let streaming = $state(false)

  type Line = { cursor: string; time: string; text: string; priority: number }
  let lines = $state<Line[]>([])

  let dialog: HTMLDialogElement
  let logBox = $state<HTMLElement>()
  onMount(() => dialog.showModal())

  const canStart = $derived(phase === 'confirm' && (!job.danger || typed.trim() === job.host))

  async function start(e: SubmitEvent) {
    e.preventDefault()
    if (!canStart) return
    phase = 'starting'
    error = ''
    try {
      started = await job.start()
      phase = 'running'
    } catch (err) {
      error = err instanceof Error ? err.message : String(err)
      phase = 'confirm'
    }
  }

  const decoder = new TextDecoder()
  function message(m: LogEntry['MESSAGE']): string {
    if (Array.isArray(m)) return decoder.decode(new Uint8Array(m))
    return m ?? ''
  }

  // The journal since the start, replayed from `since` on every connect,
  // so lines are deduplicated by cursor. EventSource retries a dropped
  // stream by itself (the hub restarting), but gives up on one refused
  // with an error status: the hub's 502 while the agent restarts during
  // an upgrade or a switch. While the run goes on, connect again.
  $effect(() => {
    if (!started) return
    const seen = new Set<string>()
    const url = job.api.logURL(started.unit, started.started)
    let es: EventSource | undefined
    let retry: ReturnType<typeof setTimeout> | undefined
    function connect() {
      const s = (es = new EventSource(url))
      s.onopen = () => (streaming = true)
      s.onerror = () => {
        streaming = false
        if (s.readyState === EventSource.CLOSED && phase === 'running') retry = setTimeout(connect, 3000)
      }
      s.onmessage = (ev) => {
        const e: LogEntry = JSON.parse(ev.data)
        if (seen.has(e.__CURSOR)) return
        seen.add(e.__CURSOR)
        const stick = !!logBox && logBox.scrollHeight - logBox.scrollTop - logBox.clientHeight < 24
        lines.push({
          cursor: e.__CURSOR,
          time: new Date(Number(e.__REALTIME_TIMESTAMP) / 1000).toLocaleTimeString(),
          text: message(e.MESSAGE),
          priority: Number(e.PRIORITY ?? 6),
        })
        if (stick) requestAnimationFrame(() => logBox?.scrollTo({ top: logBox.scrollHeight }))
      }
    }
    connect()
    return () => {
      clearTimeout(retry)
      es?.close()
    }
  })

  // The unit's state says when the run ends; the log alone can't (where PID
  // 1 logs to kmsg, systemd's own lines aren't under the unit). A state
  // that changed before the start belongs to the previous run.
  $effect(() => {
    if (!started) return
    const { unit: name, started: at } = started
    const target = name.endsWith('.target')
    let stop = false
    async function poll() {
      try {
        const s = await job.api.getUnit(name)
        unreachable = false
        unit = s
        const fresh = (s.changed ?? 0) >= at
        // A shutdown target never reports itself active: the host goes
        // down first. Answering from another boot is how it ends.
        const rebooted = !!started?.boot && !!s.boot && s.boot !== started.boot
        if (target && rebooted) {
          backAfter = Math.round(Date.now() / 1000) - at
          phase = 'done'
        } else if (fresh && target && s.activeState === 'active') phase = 'done'
        else if (fresh && s.activeState === 'failed') phase = 'failed'
        else if (fresh && s.activeState === 'inactive') phase = s.result === 'success' ? 'done' : 'failed'
      } catch (err) {
        // A 404 is the agent answering that it doesn't know the unit: the
        // switch replaced it with one that can't report this run.
        if (err instanceof HttpError && err.status === 404) {
          untracked = true
          unreachable = false
          phase = (await job.landed?.().catch(() => false)) ? 'done' : 'failed'
        } else unreachable = true
      }
      if (phase === 'done' || phase === 'failed') job.ondone?.()
      else if (!stop) setTimeout(poll, 2000)
    }
    poll()
    return () => (stop = true)
  })

  const shutdown = $derived(!!started && shutdownTarget.test(started.unit))

  const elapsed = $derived(started && unit?.changed ? Math.max(0, unit.changed - started.started) : 0)

  const statusText = $derived.by(() => {
    switch (phase) {
      case 'running':
        if (unreachable && shutdown) return 'Going down · waiting for the host to come back…'
        if (unreachable) return 'Running · the agent is unreachable, retrying…'
        return `Running · ${unit?.activeState ?? 'queued'}`
      case 'done':
        if (backAfter !== undefined) return `Back up after ${backAfter}s, on a new boot`
        if (untracked) return 'Switched · the new system’s agent can’t report this run, so its log ends here'
        return started?.unit.endsWith('.target') ? `${started.unit} reached` : `Finished in ${elapsed}s`
      case 'failed':
        if (untracked) return 'Failed · the agent can’t report this run, and the host doesn’t run what it switched to'
        return `Failed (${unit?.result ?? unit?.activeState})`
      default:
        return ''
    }
  })
</script>

<dialog bind:this={dialog} onclose={onclose} aria-labelledby="run-title">
  <form method="dialog" class="top">
    <h2 id="run-title">{job.title}</h2>
    <a class="help" href="/guide/#{job.activation ? 'deploy' : job.diff ? 'rollback' : 'run-dialog'}" target="_blank" title="What this dialog shows, in the guide">?</a>
    <button class="x" aria-label="Close">✕</button>
  </form>

  {#if phase === 'confirm' || phase === 'starting'}
    <form class="confirm" onsubmit={start}>
      {#if job.description}<p>{job.description}</p>{/if}

      {#if job.diff}
        {#await job.diff}
          <p class="muted">Comparing with what's running…</p>
        {:then d}
          {@const changes = [
            ...d.updated.map((c) => ({ ...c, kind: 'change', sign: '~' })),
            ...d.added.map((c) => ({ ...c, kind: 'add', sign: '+' })),
            ...d.removed.map((c) => ({ ...c, kind: 'remove', sign: '−' })),
          ]}
          <div class="diff">
            <p class="tally">
              <span class="add">+{d.added.length}</span>
              <span class="remove">−{d.removed.length}</span>
              <span class="change">~{d.updated.length}</span>
              <span class="muted">{d.rebuilt} rebuilt</span>
            </p>
            {#if changes.length}
              <ul>
                {#each changes.slice(0, 12) as c (c.kind + c.pname)}
                  <li>
                    <span class={c.kind}>{c.sign}</span>
                    <span class="mono">{c.pname}</span>
                    <span class="muted mono">{c.from?.join(', ') ?? ''}{c.from && c.to ? ' → ' : ''}{c.to?.join(', ') ?? ''}</span>
                  </li>
                {/each}
              </ul>
              {#if changes.length > 12}<p class="muted small">and {changes.length - 12} more</p>{/if}
            {/if}
          </div>
        {:catch e}
          <p class="error">Couldn't compare: {e}</p>
        {/await}
      {/if}

      {#if job.activation}
        {@const units = verbs.filter(([v]) => job.activation!.units[v]?.length)}
        <div class="diff units">
          {#each units as [verb, label] (verb)}
            {@const list = job.activation.units[verb]}
            <p>
              <b class:remove={verb === 'stop'} class:change={verb === 'restart'}>{label} {list.length}</b>
              <span class="mono muted">{list.join(', ')}</span>
            </p>
          {:else}
            <p class="muted">The switch wouldn't stop, restart or start any system unit.</p>
          {/each}
          {#each userVerbs.filter(([v]) => job.activation!.user?.[v]?.length) as [verb, label] (verb)}
            {@const list = job.activation.user![verb]}
            <p>
              <b class:change={verb === 'changed'} class:remove={verb === 'removed'}>{label} {list.length}</b>
              <span class="mono muted">{list.join(', ')}</span>
            </p>
          {/each}
          {#if job.activation.text.includes('would restart systemd')}<p class="change">Re-executes systemd.</p>{/if}
        </div>
      {/if}

      {#if job.danger}
        <label>
          <span>Type <b class="mono">{job.host}</b> to confirm</span>
          <!-- svelte-ignore a11y_autofocus -->
          <input class="mono" bind:value={typed} autocomplete="off" spellcheck="false" autofocus />
        </label>
      {/if}

      {#if error}<p class="error">{error}</p>{/if}

      <div class="buttons">
        <button type="button" onclick={() => dialog.close()}>Cancel</button>
        <button type="submit" class="go" class:danger={job.danger} disabled={!canStart}>
          {phase === 'starting' ? 'Starting…' : 'Start'}
        </button>
      </div>
    </form>
  {:else}
    <p class="status {phase}">
      <i aria-hidden="true"></i>
      {statusText}
      <span class="muted mono unit">{started?.unit}</span>
    </p>
    <div class="log" bind:this={logBox} role="log" aria-live="polite">
      {#each lines as l (l.cursor)}
        <div class="line" class:err={l.priority <= 3} class:warn={l.priority === 4}>
          <span class="time">{l.time}</span><span class="text">{l.text}</span>
        </div>
      {:else}
        <p class="muted">{streaming ? 'Waiting for output…' : 'Connecting to the log…'}</p>
      {/each}
    </div>
    <p class="muted small">
      {#if phase === 'running' && lines.length && !streaming}Log disconnected, reconnecting… {/if}
      {phase === 'running' ? 'Closing this leaves it running on the host.' : ''}
    </p>
    {#if phase === 'done' && job.then}
      <div class="buttons then">
        <button class="go" onclick={job.then.open}>{job.then.label}</button>
      </div>
    {/if}
  {/if}
</dialog>

<style>
  dialog {
    width: min(46rem, calc(100vw - 2rem));
    max-height: calc(100vh - 2rem);
    padding: 1.1rem 1.25rem;
    border: 1px solid var(--border);
    border-radius: calc(var(--radius) + 2px);
    background: var(--surface);
    color: var(--text);
    box-shadow: var(--shadow);
  }
  dialog::backdrop {
    background: rgb(10 14 22 / 0.45);
  }
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    margin-bottom: 0.75rem;
  }
  h2 {
    margin: 0;
    font-size: 1.15rem;
  }
  .help {
    margin-left: auto;
    display: grid;
    place-items: center;
    width: 1.4rem;
    height: 1.4rem;
    border: 1px solid var(--border);
    border-radius: 50%;
    color: var(--muted);
    font-size: 0.8rem;
    font-weight: 600;
    text-decoration: none;
  }
  .help:hover {
    border-color: var(--accent);
    color: var(--accent-text);
  }
  .x {
    border: 0;
    background: none;
    color: var(--muted);
    cursor: pointer;
    font-size: 1rem;
  }
  .confirm {
    display: grid;
    gap: 0.85rem;
  }
  .confirm p {
    margin: 0;
  }
  label {
    display: grid;
    gap: 0.35rem;
    font-size: 0.9rem;
  }
  input {
    padding: 0.45rem 0.6rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--bg);
    color: var(--text);
    font-size: 0.95rem;
  }
  .buttons {
    display: flex;
    justify-content: flex-end;
    gap: 0.5rem;
  }
  .buttons button {
    padding: 0.4rem 0.95rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    cursor: pointer;
  }
  .buttons .go {
    border-color: var(--accent);
    background: var(--accent);
    color: var(--surface);
    font-weight: 600;
  }
  .buttons .go.danger {
    border-color: var(--remove);
    background: var(--remove);
  }
  .buttons .go:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .diff {
    padding: 0.6rem 0.8rem;
    border-radius: var(--radius);
    background: var(--surface-2);
    font-size: 0.85rem;
  }
  .diff ul {
    list-style: none;
    margin: 0.4rem 0 0;
    padding: 0;
    display: grid;
    gap: 0.15rem;
  }
  .diff li {
    display: flex;
    gap: 0.45rem;
    min-width: 0;
  }
  .diff li .muted {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .then {
    margin-top: 0.75rem;
  }
  .units {
    display: grid;
    gap: 0.3rem;
  }
  .units p {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .units b {
    margin-right: 0.4rem;
  }
  .tally {
    display: flex;
    gap: 0.6rem;
    font-weight: 600;
  }
  .add {
    color: var(--add);
  }
  .remove {
    color: var(--remove);
  }
  .change {
    color: var(--change);
  }
  .status {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
    margin: 0 0 0.6rem;
    font-weight: 600;
  }
  .status i {
    width: 0.6rem;
    height: 0.6rem;
    border-radius: 50%;
    background: var(--change);
  }
  .status.running i {
    animation: pulse 1.2s ease-in-out infinite;
  }
  .status.done i {
    background: var(--add);
  }
  .status.failed {
    color: var(--remove);
  }
  .status.failed i {
    background: var(--remove);
  }
  .unit {
    font-weight: 400;
    font-size: 0.8rem;
  }
  @keyframes pulse {
    50% {
      opacity: 0.3;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .status.running i {
      animation: none;
    }
  }
  .log {
    height: min(26rem, 55vh);
    overflow: auto;
    padding: 0.6rem 0.75rem;
    border-radius: var(--radius);
    background: var(--bg);
    border: 1px solid var(--border);
    font-family: var(--mono);
    font-size: 0.78rem;
    line-height: 1.45;
  }
  .log p {
    margin: 0;
  }
  .line {
    display: flex;
    gap: 0.75rem;
  }
  .time {
    flex: none;
    color: var(--muted);
    font-variant-numeric: tabular-nums;
  }
  .text {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .line.err .text {
    color: var(--remove);
  }
  .line.warn .text {
    color: var(--change);
  }
  .small {
    margin: 0.5rem 0 0;
    font-size: 0.8rem;
  }
  .small:empty {
    display: none;
  }
  .error {
    color: var(--remove);
    overflow-wrap: anywhere;
  }
</style>
