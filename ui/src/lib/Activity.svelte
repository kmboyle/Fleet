<script lang="ts">
  import { getActivity, type ActivityEntry } from './api'
  import { ago, date } from './format'

  // What operators did through the hub, newest first: who, where, what,
  // and how it ended. The hub follows started runs until they end. With
  // host, just that host's (on its page).
  let { host }: { host?: string } = $props()
  let entries = $state.raw<ActivityEntry[]>()
  let error = $state('')
  let limit = $state(10)

  const load = () =>
    getActivity(limit + 1, host)
      .then((e) => {
        entries = e
        error = ''
      })
      .catch((e) => (error = String(e.message ?? e)))
  $effect(() => {
    limit // reload on "show more"
    load()
    const t = setInterval(load, 15_000)
    return () => clearInterval(t)
  })

  const shown = $derived(entries?.slice(0, limit) ?? [])
  const more = $derived((entries?.length ?? 0) > limit && limit < 500)

  const short = (rev: string) => (/^[0-9a-f]{12,}$/.test(rev) ? rev.slice(0, 7) : rev)

  function what(e: ActivityEntry): string {
    switch (e.kind) {
      case 'action':
        return e.target
      case 'build':
        return e.target === 'head' ? 'build latest' : `build ${short(e.target)}`
      case 'deploy':
        return `deploy ${short(e.target)}`
      case 'rollback':
        return `switch to #${e.target}`
      case 'blocky':
        return e.target === 'resume' ? 'resume DNS blocking' : `pause DNS blocking ${e.target.replace(/^pause /, '')}`
    }
  }

  // "kbznixhypr (someone@example.com)" → kbznixhypr; the rest in a title.
  const node = (who: string) => who.split(/ [([]/)[0] || 'someone'

  const outcomeText: Record<ActivityEntry['outcome'], string> = {
    running: 'running',
    success: 'done',
    failed: 'failed',
    refused: 'not started',
    unknown: 'outcome unknown',
  }
</script>

<section class="activity" aria-labelledby="activity-title">
  <h2 id="activity-title" class="section">Activity</h2>
  {#if error && !entries}
    <p class="muted small">Can't load the activity log: {error}</p>
  {:else if entries && !entries.length}
    <p class="muted small">
      Nothing yet. Actions, builds, deploys and rollbacks run from Fleet{host ? ` on ${host}` : ''} show up here.
    </p>
  {:else if entries}
    <ol class="card">
      {#each shown as e (e.id)}
        <li class={e.outcome}>
          <i aria-hidden="true"></i>
          <span class="what">
            <b>{what(e)}</b>
            {#if !host}on <a class="mono" href="#/hosts/{encodeURIComponent(e.host)}">{e.host}</a>{/if}
            <span class="muted">by <span title={e.who}>{node(e.who)}</span></span>
          </span>
          <span class="outcome" title={e.unit}>
            {outcomeText[e.outcome]}{#if e.detail}<span class="muted">{` · ${e.detail}`}</span>{/if}
          </span>
          <time class="muted" datetime={new Date(e.time * 1000).toISOString()} title={date(e.time)}>{ago(e.time)}</time>
        </li>
      {/each}
    </ol>
    {#if more}
      <button class="more" onclick={() => (limit = Math.min(500, limit * 5))}>Show more</button>
    {/if}
  {/if}
</section>

<style>
  .activity {
    margin-top: 2rem;
  }
  .section {
    margin: 0 0 0.75rem;
    font-size: 0.8rem;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    color: var(--muted);
  }
  ol {
    margin: 0;
    padding: 0.25rem 0;
    list-style: none;
  }
  li {
    display: grid;
    grid-template-columns: auto 1fr auto auto;
    align-items: baseline;
    gap: 0.25rem 0.75rem;
    padding: 0.5rem 1rem;
    font-size: 0.9rem;
  }
  li + li {
    border-top: 1px solid var(--border);
  }
  i {
    width: 0.5rem;
    height: 0.5rem;
    border-radius: 50%;
    background: var(--muted);
    align-self: center;
  }
  .success i {
    background: var(--ok);
  }
  .failed i,
  .refused i {
    background: var(--remove);
  }
  .running i {
    background: var(--accent);
    animation: pulse 1.4s ease-in-out infinite;
  }
  .failed .outcome,
  .refused .outcome {
    color: var(--remove);
  }
  .small {
    font-size: 0.85rem;
  }
  .what b {
    font-weight: 600;
  }
  .what a {
    text-decoration: none;
  }
  .what a:hover {
    text-decoration: underline;
  }
  .outcome {
    font-size: 0.85rem;
  }
  time {
    font-size: 0.8rem;
    white-space: nowrap;
  }
  .more {
    margin-top: 0.5rem;
    border: 0;
    background: none;
    color: var(--accent-text);
    cursor: pointer;
    font-size: 0.85rem;
  }
  @media (max-width: 640px) {
    li {
      grid-template-columns: auto 1fr;
    }
    .outcome,
    time {
      grid-column: 2;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .running i {
      animation: none;
    }
  }
  @keyframes pulse {
    50% {
      opacity: 0.35;
    }
  }
</style>
