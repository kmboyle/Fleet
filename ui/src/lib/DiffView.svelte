<script lang="ts">
  import type { Change, Diff } from './api'
  import { bytes, signedBytes, versionChange } from './format'

  let { title, diff }: { title: string; diff: Diff } = $props()

  type Tab = 'updated' | 'added' | 'removed'
  let tab = $state<Tab>('updated')
  let filter = $state('')

  // Land on the first tab with something in it.
  $effect(() => {
    tab = diff.updated.length ? 'updated' : diff.added.length ? 'added' : diff.removed.length ? 'removed' : 'updated'
  })

  const rows = $derived(
    diff[tab].filter((c) => c.pname.toLowerCase().includes(filter.trim().toLowerCase())),
  )
  const maxDelta = $derived(Math.max(1, ...diff[tab].map((c) => Math.abs(c.sizeDelta))))
  const empty = $derived(!diff.added.length && !diff.removed.length && !diff.updated.length)

  const tabs: { key: Tab; label: string; cls: string }[] = [
    { key: 'updated', label: 'Updated', cls: 'change' },
    { key: 'added', label: 'Added', cls: 'add' },
    { key: 'removed', label: 'Removed', cls: 'remove' },
  ]
</script>

{#snippet versions(c: Change)}
  {@const v = versionChange(c.from, c.to)}
  {#if tab === 'updated' && v.removed.length === 1 && v.added.length === 1 && !v.kept.length}
    <span class="old">{v.removed[0]}</span> <span class="arrow">→</span> <span class="new">{v.added[0]}</span>
  {:else}
    {#each v.kept as k (k)}<span class="kept">{k}</span>{/each}
    {#each v.removed as r (r)}<span class="old">−{r}</span>{/each}
    {#each v.added as a (a)}<span class="new">+{a}</span>{/each}
  {/if}
{/snippet}

<section class="diff card">
  <header>
    <h2>{title} <a class="help" href="/guide/#diffs" target="_blank" title="How to read a diff, in the guide">?</a></h2>
    <div class="stats">
      <span><b>{signedBytes(diff.sizeTo - diff.sizeFrom)}</b> <span class="muted">→ {bytes(diff.sizeTo)}</span></span>
      <span><b>{diff.pathsTo.toLocaleString()}</b> <span class="muted">store paths ({diff.pathsTo - diff.pathsFrom >= 0 ? '+' : ''}{diff.pathsTo - diff.pathsFrom})</span></span>
      <span
        title="Paths whose name and version stayed the same but whose hash changed: a dependency or build setting moved underneath them."
        ><b>{diff.rebuilt}</b> <span class="muted">rebuilt</span></span
      >
    </div>
  </header>

  {#if empty}
    <p class="empty">
      No package versions changed. {diff.rebuilt
        ? `${diff.rebuilt} paths were rebuilt: a configuration change, or a dependency that moved without a version bump.`
        : 'These systems are identical.'}
    </p>
  {:else}
    <div class="controls">
      <div class="tabs" role="tablist">
        {#each tabs as t (t.key)}
          <button
            role="tab"
            aria-selected={tab === t.key}
            class:active={tab === t.key}
            disabled={!diff[t.key].length}
            onclick={() => (tab = t.key)}
          >
            {t.label} <span class="tally"><span class={t.cls}>{diff[t.key].length}</span></span>
          </button>
        {/each}
      </div>
      <input type="search" placeholder="Filter packages" bind:value={filter} aria-label="Filter packages" />
    </div>

    <table>
      <thead>
        <tr><th>Package</th><th>Version</th><th class="num">Size</th></tr>
      </thead>
      <tbody>
        {#each rows as c (c.pname)}
          <tr>
            <td class="mono name">{c.pname}</td>
            <td class="mono vers">{@render versions(c)}</td>
            <td class="num">
              <span class="delta" class:grew={c.sizeDelta > 0} class:shrank={c.sizeDelta < 0}>
                {c.sizeDelta ? signedBytes(c.sizeDelta) : '—'}
              </span>
              <span class="bar" aria-hidden="true">
                <span
                  class:grew={c.sizeDelta > 0}
                  style:width="{(Math.abs(c.sizeDelta) / maxDelta) * 100}%"
                ></span>
              </span>
            </td>
          </tr>
        {:else}
          <tr><td colspan="3" class="muted">No packages match “{filter}”.</td></tr>
        {/each}
      </tbody>
    </table>
  {/if}
</section>

<style>
  .diff {
    padding: 1.1rem 1.25rem 1.25rem;
    min-width: 0;
  }
  h2 {
    margin: 0 0 0.4rem;
    font-size: 1.2rem;
  }
  .help {
    display: inline-grid;
    place-items: center;
    width: 1.3rem;
    height: 1.3rem;
    margin-left: 0.3rem;
    vertical-align: 0.15em;
    border: 1px solid var(--border);
    border-radius: 50%;
    color: var(--muted);
    font-size: 0.75rem;
    font-weight: 600;
    text-decoration: none;
  }
  .help:hover {
    border-color: var(--accent);
    color: var(--accent-text);
  }
  .stats {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem 1.25rem;
    font-size: 0.9rem;
    font-variant-numeric: tabular-nums;
  }
  .stats [title] {
    cursor: help;
    text-decoration: underline dotted var(--muted);
    text-underline-offset: 3px;
  }
  .empty {
    color: var(--muted);
    margin: 1rem 0 0;
  }
  .controls {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    margin: 1rem 0 0.5rem;
  }
  .tabs {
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
    padding: 0.35rem 0.7rem;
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
  .tabs button:disabled {
    opacity: 0.45;
    cursor: default;
  }
  input[type='search'] {
    flex: 0 1 16rem;
    min-width: 0;
    padding: 0.45rem 0.7rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface);
    color: inherit;
    font: inherit;
    font-size: 0.9rem;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.9rem;
  }
  th {
    text-align: left;
    font-size: 0.75rem;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--muted);
    padding: 0.4rem 0.5rem;
    border-bottom: 1px solid var(--border);
  }
  td {
    padding: 0.45rem 0.5rem;
    border-bottom: 1px solid var(--border);
    vertical-align: top;
  }
  tr:last-child td {
    border-bottom: 0;
  }
  .name {
    font-weight: 600;
    word-break: break-all;
  }
  .vers {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem 0.4rem;
  }
  .old {
    color: var(--remove);
  }
  .new {
    color: var(--add);
    font-weight: 600;
  }
  .kept {
    color: var(--muted);
  }
  .arrow {
    color: var(--muted);
  }
  .num {
    text-align: right;
    white-space: nowrap;
    font-variant-numeric: tabular-nums;
    width: 1%;
  }
  .delta.grew {
    color: var(--remove);
  }
  .delta.shrank {
    color: var(--add);
  }
  .bar {
    display: block;
    width: 7rem;
    height: 3px;
    margin: 0.3rem 0 0 auto;
    border-radius: 2px;
    background: var(--surface-2);
    overflow: hidden;
  }
  .bar span {
    display: block;
    height: 100%;
    margin-left: auto;
    background: var(--add);
  }
  .bar span.grew {
    background: var(--remove);
  }
  @media (max-width: 560px) {
    .bar {
      display: none;
    }
  }
</style>
