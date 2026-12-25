<script lang="ts">
  import type { Snippet } from 'svelte'
  import { agent, getCve, whoami, type Action, type CveResult, type Actions, type Build, type ConfigCommit, type Diff, type FleetHost, type Health, type Host, type Input } from './api'
  import Activity from './Activity.svelte'
  import BlockyPanel from './BlockyPanel.svelte'
  import Cves from './Cves.svelte'
  import { useCommands, type Command } from './commands.svelte'
  import DiffView from './DiffView.svelte'
  import { age, ago, date, days, duration } from './format'
  import { healthy, stateWord, unitName } from './health'
  import Inputs from './Inputs.svelte'
  import RunDialog, { dangerous, type Job } from './RunDialog.svelte'
  import Timeline, { type Selection } from './Timeline.svelte'

  // base: where the agent's API is; nav: a way back to the fleet, through
  // the hub; name: the hub's name for the host, for its activity log. Through the hub, behind is this host's entry in /api/fleet and
  // newest the fleet's newest configuration commit: the agent alone can't
  // know how many commits it is behind.
  let {
    base = '',
    nav,
    behind,
    newest,
    name,
  }: { base?: string; nav?: Snippet; behind?: FleetHost; newest?: ConfigCommit | null; name?: string } = $props()
  // The parent remounts this view (a #key block) when base changes.
  // svelte-ignore state_referenced_locally
  const api = agent(base)
  const { getDiff, getHost, getInputs, getSizes } = api

  let host = $state.raw<Host>()
  let sizes = $state<Record<string, number>>({})
  let inputs = $state<Input[]>([])
  let error = $state('')

  let selected = $state<Selection | null>(null)
  let diff = $state.raw<Diff>()
  let diffError = $state('')

  function loadHost() {
    return getHost()
      .then((h) => (host = h))
      .catch((e) => (error = String(e)))
  }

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

  // Service health: failed units and the watched ones, kept current.
  let health = $state.raw<Health>()
  const loadHealth = () =>
    api
      .getHealth()
      .then((h) => (health = h))
      .catch(() => {})
  loadHealth()
  $effect(() => {
    const t = setInterval(loadHealth, 30_000)
    return () => clearInterval(t)
  })
  const unwatchedFailed = $derived(health?.failed.filter((f) => !health!.watched.some((w) => w.unit === f.unit)) ?? [])

  // Actions, for operators of whatever serves this page (the hub, or this
  // agent alone).
  let operator = $state(false)
  let actions = $state.raw<Actions>()
  let job = $state.raw<Job | null>(null)
  whoami()
    .then((w) => {
      operator = w.operator
      if (operator) loadActions()
    })
    .catch(() => {})
  const loadActions = () =>
    api
      .getActions()
      .then((a) => {
        actions = a
        if (a.deploy) loadBuilds()
      })
      .catch(() => {})

  // Deploys: the host builds its configuration at a revision, the dialog
  // shows what switching to that build changes, then switches to exactly it.
  let builds = $state.raw<Build[]>([])
  const loadBuilds = () =>
    api
      .getBuilds()
      .then((b) => (builds = b))
      .catch(() => builds)
  const latest = $derived(builds[0])
  // The hub polls every minute; after a deploy from this page its count is
  // about the previous revision until then, so only trust it for the
  // revision this page shows.
  const commitsBehind = $derived(
    behind?.configBehind && newest && behind.configRev === host?.running.configRev ? behind.configBehind : 0,
  )
  const short = (rev: string) => rev.slice(0, 7)

  function buildHead() {
    job = {
      host: host!.hostname,
      title: `Build ${host!.hostname}'s latest configuration`,
      description:
        "Fetch the configuration's head and build this host's system there, on the host. Nothing changes until you deploy it.",
      danger: false,
      api,
      start: () => api.build('head'),
      ondone: loadBuilds,
      then: {
        label: 'Review deploy',
        open: async () => {
          const b = await loadBuilds()
          job = b[0] ? deployJob(b[0]) : null
        },
      },
    }
  }

  function deployJob(b: Build) {
    return {
      host: host!.hostname,
      title: `Deploy ${short(b.rev)} to ${host!.hostname}`,
      description: `Switch to the build of ${short(b.rev)}${b.lastModified ? ` (committed ${date(b.lastModified)})` : ''}, like nixos-rebuild switch: it becomes the running system and the default boot entry.`,
      danger: true,
      diff: getDiff('running', `build:${b.rev}`),
      activation: b.activation,
      api,
      start: () => api.deploy(b.rev),
      landed: async () => (await api.getHost()).running.path === b.path,
      ondone: () => {
        loadHost()
        loadBuilds()
      },
    } satisfies Job
  }

  function run(a: Action) {
    job = {
      host: host!.hostname,
      title: `${a.name} on ${host!.hostname}`,
      description: a.description || `Start ${a.unit}.`,
      danger: dangerous(a),
      api,
      start: () => api.runAction(a.name),
      ondone: () => {
        loadActions()
        loadHost()
      },
    }
  }

  // A rollback is a switch to any kept generation; show what it changes
  // against what's running before asking.
  function switchTo(n: number) {
    job = {
      host: host!.hostname,
      title: `Switch ${host!.hostname} to #${n}`,
      description: `Make generation #${n} the running system and the default boot entry, like nixos-rebuild switch --rollback.`,
      danger: true,
      diff: getDiff('running', String(n)),
      api,
      start: () => api.rollback(n),
      landed: async () => (await api.getHost()).generations.some((g) => g.running && g.number === n),
      ondone: loadHost,
    }
  }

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

  // The right column is two tabs, so a long package list doesn't bury the
  // inputs. Both stay mounted so the diff's filter and tab survive a switch.
  type Panel = 'changes' | 'inputs' | 'cves'
  let panel = $state<Panel>('changes')

  // CVEs come from the hub's scan (only through a hub that scans; null
  // otherwise). The hub rescans when the system changes, so poll slowly.
  let cve = $state.raw<CveResult | null>(null)
  $effect(() => {
    if (!name) return
    const n = name
    const load = () =>
      getCve(n)
        .then((r) => (cve = r))
        .catch(() => {})
    load()
    const t = setInterval(load, 60_000)
    return () => clearInterval(t)
  })
  const panels = $derived<Panel[]>(cve ? ['changes', 'inputs', 'cves'] : ['changes', 'inputs'])
  // Distinct CVEs: one in three ffmpeg versions counts once.
  const cveIds = $derived(new Set(cve?.findings.map((f) => f.id)).size)
  const severeCves = $derived(new Set(cve?.findings.filter((f) => f.severity === 'critical' || f.severity === 'high').map((f) => f.id)).size)
  const changeCount = $derived(diff ? diff.updated.length + diff.added.length + diff.removed.length : undefined)
  const staleInputs = $derived(
    inputs.filter((i) => !i.follows && i.lastModified && age(days(i.lastModified)).key === 'stale').length,
  )

  useCommands(() => {
    if (!host) return []
    const group = host.hostname
    // Ids by the hub's name for the host (the overview's), else its own.
    const id = name ?? host.hostname
    const cmds: Command[] = [
      { id: `${id}:changes`, title: 'Show changes', group, keywords: 'diff tab', run: () => (panel = 'changes') },
      { id: `${id}:inputs`, title: 'Show flake inputs', group, keywords: 'tab lock', run: () => (panel = 'inputs') },
    ]
    if (cve) cmds.push({ id: `${id}:cves`, title: 'Show CVEs', group, keywords: 'tab vulnerabilities security nvd', run: () => (panel = 'cves') })
    if (host.booted.path && host.booted.path !== host.running.path)
      cmds.push({
        id: `${id}:since-boot`,
        title: 'Changes since boot',
        group,
        keywords: 'diff booted',
        run: () => {
          selected = { from: 'booted', to: 'running', title: 'Since boot' }
          panel = 'changes'
        },
      })
    if (!operator || !actions) return cmds
    const ops: Command[] = []
    if (latest && latest.path !== host.running.path) {
      const b = latest
      ops.push({ id: `${id}:deploy`, title: `Review & deploy ${short(b.rev)}`, group, danger: true, run: () => (job = deployJob(b)) })
    }
    if (actions.deploy) ops.push({ id: `${id}:build`, title: 'Build latest', group, keywords: 'head', run: buildHead })
    for (const a of actions.actions)
      ops.push({ id: `${id}:action:${a.name}`, title: a.name, group, keywords: a.unit, danger: dangerous(a), run: () => run(a) })
    return [...ops, ...cmds]
  })

  // Arrow keys move between tabs, as a tablist should.
  function tabKey(e: KeyboardEvent) {
    const step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
    if (!step) return
    e.preventDefault()
    panel = panels[(panels.indexOf(panel) + step + panels.length) % panels.length]
    document.getElementById(`tab-${panel}`)?.focus()
  }

  const rebootNote = $derived.by(() => {
    if (!host?.booted.path || host.booted.path === host.running.path) return ''
    return host.booted.kernel === host.running.kernel
      ? 'The kernel is unchanged, so no reboot is needed for it.'
      : `The kernel changed (${host.booted.kernel} → ${host.running.kernel}): reboot to run it.`
  })
</script>

<main>
  <div class="topline">
    {@render nav?.()}
    <a class="guide" href="/guide/" title="How Fleet works and what each screen shows">Guide</a>
  </div>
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
          {#if host.running.configRev || host.running.configDirty}
            <span title={host.running.configRev}>config <b class="mono">{host.running.configRev ? host.running.configRev.slice(0, 7) : '?'}</b>{#if host.running.configDirty}<b class="dirty"> dirty</b>{/if}{#if commitsBehind && newest}<b
                  class="dirty"
                  title="{short(newest.rev)}, built or running on {newest.host}, is {commitsBehind} commit{commitsBehind === 1 ? '' : 's'} newer"
                  >, {commitsBehind} commit{commitsBehind === 1 ? '' : 's'} behind</b
              >{/if}</span>
          {/if}
          <span>up <b>{duration(host.uptimeSec)}</b></span>
          <span><b>{host.generations.length}</b> generations kept</span>
        </div>
        {#if health && (health.watched.length || health.failed.length)}
          <ul class="services" aria-label="Services">
            {#each [...health.watched, ...unwatchedFailed] as u (u.unit)}
              <li
                class:ok={healthy(u)}
                class:bad={!healthy(u)}
                title="{u.description ?? u.unit}{u.result && u.result !== 'success' ? ` (last result: ${u.result})` : ''}{u.changed ? `, since ${ago(u.changed)}` : ''}"
              >
                <i aria-hidden="true"></i><span class="mono">{unitName(u.unit)}</span>
                <span class="muted">{stateWord(u)}</span>
              </li>
            {/each}
          </ul>
        {/if}
        <BlockyPanel {api} {operator} />
        {#if actions?.actions.length || actions?.deploy}
          <div class="actions">
            {#each actions.actions as a (a.name)}
              <button class:danger={dangerous(a)} title={a.description || a.unit} onclick={() => run(a)}>
                {a.name}
              </button>
            {/each}
            {#if actions.deploy}
              <button title="Build the configuration's latest revision on this host" onclick={buildHead}>
                build latest
              </button>
            {/if}
          </div>
        {/if}
      </div>
      {#if latest && latest.path !== host.running.path}
        {@const restarts = (latest.activation.units.restart?.length ?? 0) + (latest.activation.units.stop?.length ?? 0)}
        <div class="callout deploy">
          <p>
            Built <b class="mono">{short(latest.rev)}</b>
            {#if latest.lastModified}<span class="muted">· committed {date(latest.lastModified)}</span>{/if}
            <span class="muted">· {ago(latest.built)}</span>
          </p>
          <p class="muted small">
            {restarts ? `Restarts or stops ${restarts} unit${restarts === 1 ? '' : 's'}.` : 'No unit restarts.'}
            {latest.kernel && latest.kernel !== host.running.kernel ? `New kernel ${latest.kernel}: needs a reboot.` : ''}
          </p>
          <button onclick={() => (job = deployJob(latest))}>Review &amp; deploy</button>
        </div>
      {:else if latest}
        <p class="note muted">Running the latest build, <span class="mono">{short(latest.rev)}</span>.</p>
      {/if}
      {#if rebootNote}
        <p class="callout">
          Running a newer system than it booted. {rebootNote}
        </p>
      {/if}
    </header>

    <div class="grid">
      <section aria-label="Generations">
        <h2 class="section">Timeline</h2>
        <Timeline
          {host}
          {sizes}
          {selected}
          {getDiff}
          onselect={(s) => (selected = s)}
          onswitch={operator && actions?.rollback ? switchTo : undefined}
        />
      </section>

      <div class="right">
        <div class="tabs" role="tablist" aria-label="Details" tabindex="-1" onkeydown={tabKey}>
          <button
            id="tab-changes"
            role="tab"
            aria-selected={panel === 'changes'}
            aria-controls="panel-changes"
            tabindex={panel === 'changes' ? 0 : -1}
            class:active={panel === 'changes'}
            onclick={() => (panel = 'changes')}
          >
            Changes {#if changeCount !== undefined}<span class="tally">{changeCount}</span>{/if}
          </button>
          <button
            id="tab-inputs"
            role="tab"
            aria-selected={panel === 'inputs'}
            aria-controls="panel-inputs"
            tabindex={panel === 'inputs' ? 0 : -1}
            class:active={panel === 'inputs'}
            onclick={() => (panel = 'inputs')}
          >
            Flake inputs
            {#if staleInputs}
              <span class="tally stale" title="{staleInputs} locked over 180 days ago">{staleInputs} stale</span>
            {:else if inputs.length}
              <span class="tally">{inputs.length}</span>
            {/if}
          </button>
          {#if cve}
            <button
              id="tab-cves"
              role="tab"
              aria-selected={panel === 'cves'}
              aria-controls="panel-cves"
              tabindex={panel === 'cves' ? 0 : -1}
              class:active={panel === 'cves'}
              onclick={() => (panel = 'cves')}
            >
              CVEs
              {#if severeCves}
                <span class="tally stale" title="{severeCves} critical or high">{cveIds}</span>
              {:else if cve.scanned}
                <span class="tally">{cveIds}</span>
              {/if}
            </button>
          {/if}
        </div>

        <div id="panel-changes" role="tabpanel" aria-labelledby="tab-changes" hidden={panel !== 'changes'}>
          {#if diffError}
            <p class="error">{diffError}</p>
          {:else if diff && selected}
            <DiffView title={selected.title} {diff} />
          {:else if selected}
            <div class="card loading">Comparing closures…</div>
          {:else}
            <p class="muted">Pick a generation to see what changed.</p>
          {/if}
        </div>
        <div id="panel-inputs" role="tabpanel" aria-labelledby="tab-inputs" hidden={panel !== 'inputs'}>
          <Inputs {inputs} runningVersion={host.running.nixosVersion} />
        </div>
        {#if cve}
          <div id="panel-cves" role="tabpanel" aria-labelledby="tab-cves" hidden={panel !== 'cves'}>
            <Cves result={cve} />
          </div>
        {/if}
      </div>
    </div>
    {#if name}
      <Activity host={name} />
    {/if}
  {/if}
</main>

{#if job}
  <!-- A new job (build → deploy) starts a fresh dialog. -->
  {#key job}
    <RunDialog {job} onclose={() => (job = null)} />
  {/key}
{/if}

<style>
  main {
    max-width: 1300px;
    margin: 0 auto;
    padding: clamp(1rem, 3vw, 2rem);
  }
  .topline {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 1rem;
  }
  .guide {
    margin-bottom: 1rem;
    margin-left: auto;
    font-size: 0.9rem;
    text-decoration: none;
  }
  .guide:hover {
    text-decoration: underline;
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
  .facts b.dirty {
    color: var(--change);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem;
    margin-top: 0.75rem;
  }
  .actions button {
    padding: 0.3rem 0.8rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    box-shadow: var(--shadow);
    font-size: 0.85rem;
    font-weight: 550;
    cursor: pointer;
  }
  .actions button:hover {
    border-color: var(--accent);
  }
  .actions button.danger:hover {
    border-color: var(--remove);
    color: var(--remove);
  }
  .services {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem;
    margin: 0.6rem 0 0;
    padding: 0;
    list-style: none;
    font-size: 0.85rem;
  }
  .services li {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.2rem 0.6rem;
    border-radius: 999px;
    background: var(--surface-2);
  }
  .services li.bad {
    background: var(--remove-soft);
  }
  .services i {
    width: 0.5rem;
    height: 0.5rem;
    border-radius: 50%;
    background: var(--ok);
  }
  .services li.bad i {
    background: var(--remove);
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
  .callout.deploy {
    display: grid;
    gap: 0.3rem;
    background: var(--surface-2);
    border-left-color: var(--accent);
  }
  .callout.deploy p {
    margin: 0;
  }
  .callout.deploy .small {
    font-size: 0.82rem;
  }
  .callout.deploy button {
    justify-self: start;
    margin-top: 0.25rem;
    padding: 0.3rem 0.85rem;
    border: 1px solid var(--accent);
    border-radius: 8px;
    background: var(--accent);
    color: var(--surface);
    font-size: 0.85rem;
    font-weight: 600;
    cursor: pointer;
  }
  .note {
    margin: 0;
    font-size: 0.85rem;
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
    gap: 0.75rem;
    min-width: 0;
  }
  .tabs {
    justify-self: start;
    display: flex;
    gap: 0.25rem;
    padding: 0.2rem;
    background: var(--surface-2);
    border-radius: 10px;
  }
  .tabs button {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.35rem 0.8rem;
    border: 0;
    border-radius: 8px;
    background: none;
    font-size: 0.9rem;
    cursor: pointer;
  }
  .tabs button.active {
    background: var(--surface);
    box-shadow: var(--shadow);
    font-weight: 600;
  }
  .tally {
    color: var(--muted);
    font-weight: 500;
    font-variant-numeric: tabular-nums;
  }
  .tally.stale {
    color: var(--stale);
  }
  [role='tabpanel'] {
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
