<script lang="ts">
  import { agent, getCveSummaries, whoami, type Action, type CveSummary, type Actions, type Fleet, type FleetHost, type Started, type Upgrade } from './api'
  import { useCommands } from './commands.svelte'
  import Activity from './Activity.svelte'
  import { ago, duration } from './format'
  import { healthLine } from './health'
  import RunDialog, { dangerous, type Job } from './RunDialog.svelte'

  let { fleet }: { fleet: Fleet } = $props()

  // Operators (by the hub's word) get each host's actions on its card.
  let operator = $state(false)
  whoami()
    .then((w) => (operator = w.operator))
    .catch(() => {})

  let actions = $state<Record<string, Actions>>({})
  let job = $state.raw<Job | null>(null)

  // CVE counts per host, when the hub scans (null otherwise).
  let cves = $state.raw<Record<string, CveSummary> | null>(null)
  $effect(() => {
    const load = () =>
      getCveSummaries()
        .then((list) => (cves = list && Object.fromEntries(list.map((c) => [c.host, c]))))
        .catch(() => {})
    load()
    const t = setInterval(load, 60_000)
    return () => clearInterval(t)
  })
  function cveBadge(c?: CveSummary): { key: string; text: string; title: string } | null {
    if (!c?.scanned) return null
    if (!c.total) return { key: 'ok', text: 'no known CVEs', title: 'No NVD CVE matches the running system\'s packages' }
    // Lead with what an upgrade would clear: critical or high CVEs with a
    // fixed release out. The rest (no fix yet, medium, unscored) is in the
    // tooltip and the host's CVEs tab.
    const severe = (c.severity.critical ?? 0) + (c.severity.high ?? 0)
    const fixable = c.fixable ?? 0
    const parts = ['critical', 'high', 'medium', 'low', ''].filter((s) => c.severity[s]).map((s) => `${c.severity[s]} ${s || 'unscored'}`)
    const title =
      `${c.total} CVEs: ${parts.join(', ')}. ` +
      (severe ? `${fixable} of the ${severe} critical or high have a fixed release out. ` : '') +
      'Matched by name and version: some may be patched in nixpkgs.'
    if (fixable) return { key: 'bad', text: `${fixable} high+ CVEs fixed upstream`, title }
    if (severe) return { key: 'quiet', text: `${severe} high+ CVEs, no fix yet`, title }
    return { key: 'quiet', text: `${c.total} CVEs, none high`, title }
  }
  const api = (name: string) => agent(`/api/hosts/${encodeURIComponent(name)}`)

  // Refreshed with the overview, so a running action shows on its card.
  function loadActions(name: string) {
    api(name)
      .getActions()
      .then((a) => (actions[name] = a))
      .catch(() => {})
  }
  $effect(() => {
    if (!operator) return
    for (const h of fleet.hosts) if (h.reachable) loadActions(h.name)
  })

  function run(h: FleetHost, a: Action) {
    const name = h.name
    job = {
      host: name,
      title: `${a.name} on ${name}`,
      description: a.description || `Start ${a.unit}.`,
      danger: dangerous(a),
      api: api(name),
      start: () => api(name).runAction(a.name),
      ondone: () => loadActions(name),
    }
  }

  // Build latest everywhere: each host with deploys on builds the
  // configuration's head, as "build latest" on its page does. Nothing
  // changes until a build is deployed, from the host's page.
  type HeadBuild = { state: 'building' | 'built' | 'failed'; text: string; rev?: string }
  let headBuilds = $state<Record<string, HeadBuild>>({})
  const buildable = $derived(fleet.hosts.filter((h) => h.reachable && actions[h.name]?.deploy))
  const anyBuilding = $derived(Object.values(headBuilds).some((b) => b.state === 'building'))

  function buildEverywhere() {
    for (const h of buildable) if (headBuilds[h.name]?.state !== 'building') buildHead(h.name)
  }

  const elapsed = (s: number) => (s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${String(s % 60).padStart(2, '0')}s`)
  const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))
  // Stop following builds once the overview is left (they go on, on the
  // hosts; their pages show them).
  let alive = true
  $effect(() => () => (alive = false))

  async function buildHead(name: string) {
    headBuilds[name] = { state: 'building', text: 'Starting the build…' }
    let started: Started
    try {
      started = await api(name).build('head')
    } catch (e) {
      headBuilds[name] = { state: 'failed', text: `Couldn't start the build: ${(e as Error).message}` }
      return
    }
    // Starting one that's already running joins it; either way, a state
    // that changed before the start belongs to an earlier run.
    while (alive) {
      await sleep(5000)
      const u = await api(name)
        .getUnit(started.unit)
        .catch(() => null) // the agent restarting, or the hub: ask again
      if (!u) continue
      const fresh = (u.changed ?? 0) >= started.started
      if (!fresh || !['inactive', 'failed'].includes(u.activeState)) {
        const secs = Math.max(0, Math.round(Date.now() / 1000 - started.started))
        headBuilds[name] = { state: 'building', text: `Building the latest configuration · ${elapsed(secs)}` }
        continue
      }
      if (u.activeState === 'failed' || u.result !== 'success') {
        headBuilds[name] = { state: 'failed', text: `Build failed (${u.result ?? u.activeState}); its log is on the host's page` }
        return
      }
      const b = (await api(name).getBuilds().catch(() => []))[0]
      headBuilds[name] = { state: 'built', rev: b?.rev, text: b ? `Built ${b.rev.slice(0, 7)}` : 'Built' }
      return
    }
  }

  useCommands(() => [
    ...(operator && buildable.length && !anyBuilding
      ? [
          {
            id: 'fleet:build-everywhere',
            title: 'Build latest everywhere',
            group: 'Fleet',
            hint: buildable.map((h) => h.name).join(', '),
            instant: true,
            run: buildEverywhere,
          },
        ]
      : []),
    ...fleet.hosts.flatMap((h) =>
      (h.reachable && actions[h.name]?.actions ? actions[h.name].actions : []).map((a) => ({
        // The host page's id for it, so Recent is shared.
        id: `${h.name}:action:${a.name}`,
        title: `${a.name} on ${h.name}`,
        group: 'Actions',
        hint: busy(a) ? 'running' : undefined,
        keywords: a.unit,
        danger: dangerous(a),
        run: () => run(h, a),
      })),
    ),
  ])

  const busy = (a: Action) => a.activeState === 'activating' || a.activeState === 'deactivating'

  const online = $derived(fleet.hosts.filter((h) => h.reachable).length)

  type Status = { key: 'online' | 'stale' | 'never'; label: string }

  function status(h: FleetHost): Status {
    if (h.reachable) return { key: 'online', label: 'online' }
    if (h.lastSeen) return { key: 'stale', label: `last seen ${ago(h.lastSeen)}` }
    return { key: 'never', label: 'never reached' }
  }

  type UpgradeLine = { key: 'ok' | 'bad' | 'busy' | 'off'; text: string }

  function upgradeLine(u?: Upgrade): UpgradeLine {
    if (!u?.enabled) return { key: 'off', text: 'No unattended upgrades' }
    const next = u.nextRun && u.nextRun * 1000 > Date.now() ? `; next ${ago(u.nextRun)}` : ''
    const last = u.last
    if (!last) return { key: 'off', text: `No upgrade has run yet${next}` }
    const when = last.finished || last.started
    switch (last.result) {
      case 'success':
        return { key: 'ok', text: `Upgraded ${when ? ago(when) : ''}${next}` }
      case 'running':
        return { key: 'busy', text: `Upgrading since ${last.started ? ago(last.started) : '?'}` }
      case 'interrupted':
        return { key: 'bad', text: `Upgrade interrupted ${when ? ago(when) : ''} (its boot ended first)${next}` }
      default: {
        const exit = last.exitStatus !== undefined ? `, exit ${last.exitStatus}` : ''
        return { key: 'bad', text: `Upgrade failed ${when ? ago(when) : ''} (${last.result}${exit})${next}` }
      }
    }
  }

  // Hosts that upgrade themselves with --update-input run ahead of the
  // lock they were built from. That's expected, not a problem.
  const aheadOfLock = (h: FleetHost) => !!h.nixpkgs && !!h.locked && h.nixpkgs.date > h.locked.date
</script>

<header class="top">
  <div class="title">
    <h1>Fleet</h1>
    <a class="guide" href="/guide/" title="How Fleet works and what each screen shows">Guide</a>
  </div>
  <div class="facts">
    <span><b>{online}</b> of {fleet.hosts.length} online</span>
    {#if fleet.newest}
      <span>newest nixpkgs <b class="mono">{fleet.newest.rev}</b> ({fleet.newest.date}) on {fleet.newest.host}</span>
    {/if}
    {#if fleet.lock}
      <span>config lock <b class="mono">{fleet.lock.rev}</b> ({fleet.lock.date})</span>
    {/if}
  </div>
  {#if operator && buildable.length}
    <div class="fleet-actions">
      <button
        disabled={anyBuilding}
        title="Build the configuration's latest revision on {buildable.map((h) => h.name).join(', ')}, each on itself. Nothing changes until you deploy, from each host's page."
        onclick={buildEverywhere}
      >
        {#if anyBuilding}<i aria-hidden="true"></i>building…{:else}build latest everywhere{/if}
      </button>
    </div>
  {/if}
</header>

<ul class="hosts">
  {#each fleet.hosts as h (h.name)}
    {@const s = status(h)}
    {@const u = upgradeLine(h.upgrade)}
    <li class="card host" class:faded={!h.reachable}>
      <div class="head">
        {#if h.hostname}
          <a class="name mono" href="#/hosts/{encodeURIComponent(h.name)}">{h.name}</a>
        {:else}
          <span class="name mono">{h.name}</span>
        {/if}
        <span class="status {s.key}" title={h.error}><i></i>{s.label}</span>
      </div>

      {#if h.hostname}
        <div class="facts small">
          {#if h.nixosVersion}<span>NixOS <b>{h.nixosVersion}</b></span>{/if}
          {#if h.kernel}<span>kernel <b>{h.kernel}</b></span>{/if}
          {#if h.configRev || h.configDirty}
            <span title={h.configRev}>config <b class="mono">{h.configRev ? h.configRev.slice(0, 7) : '?'}</b>{#if h.configDirty}<b class="dirty"> dirty</b>{/if}</span>
          {/if}
          {#if h.generation}
            <span>gen <b>#{h.generation}</b>{#if h.generationCreated}, built {ago(h.generationCreated)}{/if}</span>
          {:else}
            <span>running an unsaved build</span>
          {/if}
          {#if h.uptimeSec}<span>up <b>{duration(h.uptimeSec)}</b></span>{/if}
        </div>

        <div class="badges">
          {#if h.configBehind && fleet.config}
            <span
              class="badge warn"
              title="{fleet.config.rev.slice(0, 7)}, built or running on {fleet.config.host}, is {h.configBehind} commit{h.configBehind === 1 ? '' : 's'} newer than this host's configuration"
              >config {h.configBehind} commit{h.configBehind === 1 ? '' : 's'} behind</span
            >
          {/if}
          {#if h.behind.includes('fleet')}
            <span class="badge warn" title="Newer nixpkgs runs on {fleet.newest?.host}">behind the fleet</span>
          {/if}
          {#if h.behind.includes('lock')}
            <span class="badge warn" title="The config lock has nixpkgs {fleet.lock?.rev}">behind the lock</span>
          {/if}
          {#if aheadOfLock(h)}
            <span class="badge info" title="Built from a lock with {h.locked?.rev} ({h.locked?.date})">ahead of its lock</span>
          {/if}
          {#if cveBadge(cves?.[h.name])}
            {@const b = cveBadge(cves?.[h.name])!}
            <a class="badge {b.key}" href="#/hosts/{encodeURIComponent(h.name)}" title={b.title}>{b.text}</a>
          {/if}
          {#if h.rebootPending && h.kernelChanged}
            <span class="badge warn">reboot for the new kernel</span>
          {:else if h.rebootPending}
            <span class="badge quiet" title="The running system isn't the one it booted; the kernel is the same">changed since boot</span>
          {/if}
        </div>

        {#if h.nixpkgs}
          <p class="line small">
            nixpkgs <span class="mono">{h.nixpkgs.rev}</span> <span class="muted">({h.nixpkgs.date})</span>
          </p>
        {/if}
        <p class="line small upgrade {u.key}">{u.text}</p>
        <p class="line small upgrade {healthLine(h.health).key}" title={h.health?.watched.map((w) => w.unit).join(', ')}>
          {healthLine(h.health).text}
        </p>

        {#if headBuilds[h.name]}
          {@const b = headBuilds[h.name]}
          <p class="line small build {b.state}">
            {b.text}
            {#if b.state === 'built'}
              · <a href="#/hosts/{encodeURIComponent(h.name)}">review &amp; deploy</a>
            {/if}
          </p>
        {/if}

        {#if operator && actions[h.name]?.actions.length}
          <div class="actions">
            {#each actions[h.name].actions as a (a.name)}
              <button
                class:danger={dangerous(a)}
                class:busy={busy(a)}
                title="{a.description || a.unit}{a.result && a.result !== 'success' ? ` (last run: ${a.result})` : ''}"
                onclick={() => run(h, a)}
              >
                {#if busy(a)}<i aria-hidden="true"></i>{/if}{a.name}
              </button>
            {/each}
          </div>
        {/if}
      {:else if h.error}
        <p class="line small muted err">{h.error}</p>
      {/if}
    </li>
  {/each}
</ul>

<Activity />

{#if job}
  <RunDialog {job} onclose={() => (job = null)} />
{/if}

<style>
  .top {
    margin-bottom: 1.75rem;
  }
  .title {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 1rem;
  }
  .guide {
    font-size: 0.9rem;
    text-decoration: none;
  }
  .guide:hover {
    text-decoration: underline;
  }
  h1 {
    margin: 0 0 0.35rem;
    font-size: clamp(1.6rem, 4vw, 2.2rem);
    letter-spacing: -0.02em;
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
  .small {
    font-size: 0.85rem;
  }
  .hosts {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 21rem), 1fr));
    gap: 1rem;
  }
  .host {
    display: grid;
    gap: 0.6rem;
    align-content: start;
    padding: 1rem 1.1rem;
  }
  .host.faded {
    background: var(--surface-2);
    box-shadow: none;
  }
  .head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.75rem;
  }
  .name {
    font-size: 1.2rem;
    font-weight: 650;
    color: var(--text);
    text-decoration: none;
  }
  a.name:hover {
    color: var(--accent-text);
    text-decoration: underline;
  }
  .status {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    font-size: 0.8rem;
    color: var(--muted);
    white-space: nowrap;
  }
  .status i {
    width: 0.55rem;
    height: 0.55rem;
    border-radius: 50%;
    background: var(--muted);
  }
  .status.online i {
    background: var(--fresh);
  }
  .status.stale i {
    background: var(--aging);
  }
  .badges {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
  }
  .badges:empty {
    display: none;
  }
  .badge {
    padding: 0.1rem 0.5rem;
    border-radius: 6px;
    font-size: 0.78rem;
    font-weight: 550;
  }
  .badge.warn {
    background: var(--change-soft);
    color: var(--change);
  }
  .badge.info {
    background: var(--accent-soft);
    color: var(--accent-text);
  }
  a.badge {
    text-decoration: none;
  }
  .badge.bad {
    background: var(--remove-soft);
    color: var(--remove);
  }
  .badge.ok {
    background: var(--add-soft);
    color: var(--add);
  }
  .badge.quiet {
    background: var(--surface-2);
    color: var(--muted);
  }
  .line {
    margin: 0;
  }
  .upgrade.ok {
    color: var(--add);
  }
  .upgrade.bad {
    color: var(--remove);
    font-weight: 550;
  }
  .upgrade.busy {
    color: var(--change);
  }
  .upgrade.off {
    color: var(--muted);
  }
  .err {
    overflow-wrap: anywhere;
  }
  .fleet-actions {
    margin-top: 0.8rem;
  }
  .fleet-actions button {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    padding: 0.35rem 0.85rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    font-size: 0.85rem;
    font-weight: 600;
    cursor: pointer;
  }
  .fleet-actions button:hover:not(:disabled) {
    border-color: var(--accent);
  }
  .fleet-actions button:disabled {
    cursor: default;
    color: var(--muted);
  }
  .fleet-actions i {
    width: 0.5rem;
    height: 0.5rem;
    border-radius: 50%;
    background: var(--change);
  }
  .build.building {
    color: var(--change);
  }
  .build.built {
    color: var(--add);
  }
  .build.failed {
    color: var(--remove);
    font-weight: 550;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem;
    padding-top: 0.6rem;
    border-top: 1px solid var(--border);
  }
  .actions button {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.25rem 0.7rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    font-size: 0.82rem;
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
  .actions i {
    width: 0.45rem;
    height: 0.45rem;
    border-radius: 50%;
    background: var(--change);
  }
</style>
