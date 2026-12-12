<script lang="ts">
  import type { Input } from './api'
  import { age, date, days } from './format'

  let { inputs, runningRev }: { inputs: Input[]; runningRev?: string } = $props()

  // Stalest first: that's what needs attention. Follows have no lock of
  // their own and go last.
  const sorted = $derived(
    [...inputs].sort((a, b) => (a.lastModified ?? Infinity) - (b.lastModified ?? Infinity)),
  )

  const link = (i: Input) =>
    i.type === 'github' && i.source && i.rev ? `https://github.com/${i.source}/commit/${i.rev}` : undefined

  // Does the lock's nixpkgs match what the host is running?
  const nixpkgs = $derived(inputs.find((i) => i.name === 'nixpkgs'))
  const nixpkgsMatches = $derived(!!runningRev && !!nixpkgs?.rev?.startsWith(runningRev))
</script>

<section class="inputs card">
  <header>
    <h2>Flake inputs</h2>
    {#if nixpkgs && runningRev}
      <span class="match" class:ok={nixpkgsMatches}>
        {nixpkgsMatches
          ? `✓ running the locked nixpkgs (${runningRev})`
          : `⚠ running nixpkgs ${runningRev}, lock has ${nixpkgs.rev?.slice(0, 7)}: rebuild to apply`}
      </span>
    {/if}
  </header>

  {#if !inputs.length}
    <p class="muted">Start the agent with <code>-flake-lock</code> to see input ages.</p>
  {/if}

  <ul>
    {#each sorted as i (i.name)}
      <li>
        <span class="name mono">{i.name}</span>
        {#if i.follows}
          <span class="muted small">follows {i.follows}</span>
        {:else if i.lastModified}
          {@const d = days(i.lastModified)}
          {@const a = age(d)}
          <span class="meter age-{a.key}" title="{a.label}: locked to {date(i.lastModified)}">
            <span style:width="{Math.min(d / 365, 1) * 100}%"></span>
          </span>
          <span class="days age-{a.key}">{d}d</span>
          <span class="src small muted">
            {#if link(i)}
              <a href={link(i)} target="_blank" rel="noreferrer">{i.source}</a>
            {:else}{i.source}{/if}{#if i.ref}&ensp;@{i.ref}{/if}
          </span>
        {/if}
      </li>
    {/each}
  </ul>
</section>

<style>
  .inputs {
    padding: 1.1rem 1.25rem;
  }
  header {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
    margin-bottom: 0.75rem;
  }
  h2 {
    margin: 0;
    font-size: 1.05rem;
  }
  .match {
    font-size: 0.85rem;
    color: var(--aging);
  }
  .match.ok {
    color: var(--fresh);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 0.45rem;
  }
  li {
    display: grid;
    grid-template-columns: minmax(8rem, 12rem) 6rem 3rem minmax(0, 1fr);
    align-items: center;
    gap: 0.75rem;
  }
  li > .muted:only-of-type {
    grid-column: 2 / -1;
  }
  @media (max-width: 640px) {
    li {
      grid-template-columns: 1fr 4rem 3rem;
    }
    .src {
      grid-column: 1 / -1;
      margin-top: -0.3rem;
    }
  }
  .name {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .small {
    font-size: 0.8rem;
  }
  .src {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .meter {
    height: 6px;
    border-radius: 999px;
    background: var(--surface-2);
    overflow: hidden;
  }
  .meter span {
    display: block;
    height: 100%;
    border-radius: inherit;
    background: var(--age);
  }
  .days {
    font-variant-numeric: tabular-nums;
    font-weight: 600;
    font-size: 0.85rem;
    color: var(--age);
    text-align: right;
  }
  .age-fresh { --age: var(--fresh); }
  .age-ok { --age: var(--ok); }
  .age-aging { --age: var(--aging); }
  .age-stale { --age: var(--stale); }
</style>
