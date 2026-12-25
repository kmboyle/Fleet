<script lang="ts">
  import type { CveFinding, CveResult } from './api'
  import { ago } from './format'

  // One host's CVE scan, from the hub: findings worst first, filterable,
  // grouped by package so one old library doesn't read as forty problems.
  let { result }: { result: CveResult } = $props()
  let query = $state('')

  const order = ['critical', 'high', 'medium', 'low', '']
  const rank = (s?: string) => {
    const i = order.indexOf(s ?? '')
    return i < 0 ? order.length : i
  }

  // One entry per CVE and package: a CVE in three installed ffmpeg
  // versions is one problem, with what fixes it in each.
  type Cve = Omit<CveFinding, 'version' | 'fixed'> & { fixes: { version: string; fixed?: string }[] }
  type Group = { pname: string; versions: string[]; worst?: string; cves: Cve[]; fixable: number }

  const unscored = $derived(new Set(result.findings.filter((f) => !f.severity).map((f) => f.id)).size)
  let showUnscored = $state(false)

  const filtered = $derived.by(() => {
    const words = query.toLowerCase().split(/\s+/).filter(Boolean)
    return result.findings.filter((f) => {
      if (!f.severity && !showUnscored) return false
      const text = `${f.pname} ${f.version} ${f.id} ${f.severity ?? ''} ${f.fixed ?? ''} ${f.summary}`.toLowerCase()
      return words.every((w) => text.includes(w))
    })
  })

  const severe = (s?: string) => s === 'critical' || s === 'high'
  const fixedEverywhere = (c: Cve) => c.fixes.every((x) => x.fixed)

  // Findings arrive worst first, so a group's first CVE is its worst and
  // groups keep that order.
  const groups = $derived.by(() => {
    const byName = new Map<string, Group & { byId: Map<string, Cve> }>()
    for (const f of filtered) {
      let g = byName.get(f.pname)
      if (!g) byName.set(f.pname, (g = { pname: f.pname, versions: [], worst: f.severity, cves: [], fixable: 0, byId: new Map() }))
      if (!g.versions.includes(f.version)) g.versions.push(f.version)
      let c = g.byId.get(f.id)
      if (!c) {
        const { version: _v, fixed: _f, ...rest } = f
        g.byId.set(f.id, (c = { ...rest, fixes: [] }))
        g.cves.push(c)
      }
      c.fixes.push({ version: f.version, fixed: f.fixed })
    }
    for (const g of byName.values()) {
      g.fixable = g.cves.filter((c) => severe(c.severity) && fixedEverywhere(c)).length
      g.versions.sort()
    }
    return [...byName.values()].sort((a, b) => rank(a.worst) - rank(b.worst))
  })

  // Distinct CVEs by severity.
  const counts = $derived.by(() => {
    const sev = new Map<string, string>()
    for (const f of result.findings) sev.set(f.id, f.severity ?? '')
    const c: Record<string, number> = {}
    for (const s of sev.values()) c[s] = (c[s] ?? 0) + 1
    return order.filter((s) => s && c[s]).map((s) => ({ severity: s, n: c[s] }))
  })

  // "fixed in 9.1"; per version when the group has versions the CVE
  // doesn't hit, or the fixes differ.
  function fixText(c: Cve, g: Group): string {
    const known = new Set(c.fixes.map((x) => x.fixed ?? ''))
    if (known.size === 1 && c.fixes.length === g.versions.length) {
      const [f] = known
      return f ? `fixed in ${f}` : 'no fixed release named'
    }
    return c.fixes.map((x) => `${x.version} → ${x.fixed ?? 'no fix named'}`).join(', ')
  }

  const seconds = (iso?: string) => (iso ? Date.parse(iso) / 1000 : undefined)
  const nvd = (id: string) => `https://nvd.nist.gov/vuln/detail/${encodeURIComponent(id)}`
  let open = $state<Record<string, boolean>>({})
</script>

<section class="cves card">
  <header>
    <h2>CVEs</h2>
    <span class="small muted">
      {#if result.scanned}
        {result.packages} packages scanned {ago(seconds(result.scanned)!)}{#if result.updated}, NVD data from {ago(seconds(result.updated)!)}{/if}
      {:else}
        Not scanned yet: the hub's first NVD download takes a few minutes.
      {/if}
    </span>
  </header>

  {#if result.error}
    <p class="error small">Last scan failed: {result.error}</p>
  {/if}

  {#if result.scanned}
    {#if result.findings.length}
      <div class="tools">
        <div class="counts">
          {#each counts as c (c.severity)}
            <span class="sev {c.severity}">{c.n} {c.severity}</span>
          {/each}
          {#if unscored}
            <label class="small muted unscored">
              <input type="checkbox" bind:checked={showUnscored} />
              {unscored} unscored
            </label>
          {/if}
        </div>
        <input type="search" placeholder="Filter: package, CVE, words…" aria-label="Filter CVEs" bind:value={query} />
      </div>
      <p class="small muted note">
        Matched by package name and version against the NVD. Fixes nixpkgs patched in without a version bump still show:
        check before acting, and add false positives to <code>services.fleet-hub.cve.ignore</code>.
      </p>
      <ul class="groups">
        {#each groups as g (g.pname)}
          <li>
            <button class="group" aria-expanded={!!open[g.pname]} onclick={() => (open[g.pname] = !open[g.pname])}>
              <span class="sev dot {g.worst || 'none'}" title={g.worst || 'unscored'}></span>
              <span class="mono">{g.pname}</span>
              <span class="muted mono">{g.versions.join(', ')}</span>
              <span class="n small muted">
                {g.cves.length} CVE{g.cves.length === 1 ? '' : 's'}{#if g.fixable}{' · '}<span class="fixable">{g.fixable} high+ fixed upstream</span>{/if}
              </span>
            </button>
            {#if open[g.pname]}
              <ul class="findings">
                {#each g.cves as c (c.id)}
                  <li>
                    <div class="row">
                      <a class="mono" href={nvd(c.id)} target="_blank" rel="noreferrer">{c.id}</a>
                      <span class="sev {c.severity || 'none'}">{c.score?.toFixed(1) ?? '–'} {c.severity ?? 'unscored'}</span>
                      <span class="small" class:muted={!fixedEverywhere(c)} class:fix={fixedEverywhere(c)}>{fixText(c, g)}</span>
                      <span class="small muted">{c.published}</span>
                    </div>
                    <p class="small">{c.summary}</p>
                  </li>
                {/each}
              </ul>
            {/if}
          </li>
        {:else}
          <li class="muted small">{query ? `Nothing matches “${query}”.` : 'Only unscored CVEs: tick “unscored” to see them.'}</li>
        {/each}
      </ul>
    {:else}
      <p class="clean">✓ No known CVEs match this system's packages.</p>
    {/if}
  {/if}
</section>

<style>
  .cves {
    padding: 1.1rem 1.25rem;
  }
  .small {
    font-size: 0.85rem;
  }
  header {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.25rem 0.75rem;
  }
  h2 {
    margin: 0;
    font-size: 1rem;
  }
  .tools {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    margin-top: 0.75rem;
  }
  .counts {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
  }
  input[type="search"] {
    flex: 1 1 12rem;
    max-width: 18rem;
    font: inherit;
    padding: 0.3rem 0.5rem;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--surface);
    color: var(--text);
  }
  .note {
    margin: 0.5rem 0 0;
  }
  .sev {
    padding: 0.05rem 0.45rem;
    border-radius: 6px;
    font-size: 0.78rem;
    font-weight: 550;
    background: var(--surface-2);
    color: var(--muted);
    white-space: nowrap;
  }
  .sev.critical,
  .sev.high {
    background: var(--remove-soft);
    color: var(--remove);
  }
  .sev.medium {
    background: var(--change-soft);
    color: var(--change);
  }
  .sev.dot {
    display: inline-block;
    width: 0.6rem;
    height: 0.6rem;
    padding: 0;
    border-radius: 50%;
    background: var(--muted);
  }
  .sev.dot.critical,
  .sev.dot.high {
    background: var(--remove);
  }
  .sev.dot.medium {
    background: var(--change);
  }
  .sev.dot.low {
    background: var(--aging);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .groups {
    margin-top: 0.75rem;
    border-top: 1px solid var(--border);
  }
  .groups > li {
    border-bottom: 1px solid var(--border);
  }
  .group {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    width: 100%;
    padding: 0.45rem 0.25rem;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .group:hover {
    background: var(--surface-2);
  }
  .n {
    margin-left: auto;
  }
  .findings {
    padding: 0 0.25rem 0.5rem 1.35rem;
  }
  .findings li + li {
    margin-top: 0.5rem;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.5rem;
  }
  .findings p {
    margin: 0.15rem 0 0;
  }
  .unscored {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    cursor: pointer;
  }
  .unscored input {
    margin: 0;
  }
  .fixable,
  .fix {
    color: var(--add);
  }
  .clean {
    margin: 0.75rem 0 0;
    color: var(--add);
  }
  .error {
    color: var(--remove);
  }
</style>
