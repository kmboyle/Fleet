<script lang="ts">
  import { tick } from 'svelte'
  import { allCommands, remember, search, withRecent, type Command } from './commands.svelte'

  // Ctrl+K (⌘K on a Mac) anywhere: type to filter what the page offers,
  // arrows to move, Enter to run. Dangerous commands open the same
  // confirmation their buttons do.

  let dialog: HTMLDialogElement
  let input = $state<HTMLInputElement>()
  let query = $state('')
  let active = $state(0)
  // Taken when the palette opens: the page's state then is what it offers.
  let commands = $state.raw<Command[]>([])
  // Recent first while nothing is typed; typing searches everything.
  const shown = $derived(query.trim() ? search(commands, query) : withRecent(commands))

  // Keep the highlight on the list as it narrows.
  $effect(() => {
    if (active >= shown.length) active = Math.max(0, shown.length - 1)
  })

  async function open() {
    commands = allCommands()
    query = ''
    active = 0
    dialog.showModal()
    await tick()
    input?.focus()
  }

  function run(c: Command | undefined) {
    if (!c) return
    dialog.close()
    remember(c)
    c.run()
  }

  function windowKey(e: KeyboardEvent) {
    if (e.key.toLowerCase() !== 'k' || !(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey) return
    e.preventDefault()
    if (dialog.open) return dialog.close()
    // Not over another dialog (a confirmation in progress).
    if (document.querySelector('dialog[open]')) return
    open()
  }

  async function inputKey(e: KeyboardEvent) {
    const n = shown.length
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (!n) return
      active = (active + (e.key === 'ArrowDown' ? 1 : -1) + n) % n
      await tick()
      dialog.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' })
    } else if (e.key === 'Enter') {
      e.preventDefault()
      run(shown[active])
    }
  }

  // Group headers where the group changes, in the order shown.
  const startsGroup = (i: number) => i === 0 || shown[i].group !== shown[i - 1].group
</script>

<svelte:window onkeydown={windowKey} />

<dialog
  bind:this={dialog}
  class="palette"
  aria-label="Commands"
  onclick={(e) => e.target === dialog && dialog.close()}
>
  <input
    bind:this={input}
    bind:value={query}
    oninput={() => (active = 0)}
    onkeydown={inputKey}
    placeholder="Go to a host, run an action…"
    role="combobox"
    aria-expanded="true"
    aria-controls="palette-list"
    aria-activedescendant={shown[active] ? `cmd-${active}` : undefined}
    aria-autocomplete="list"
    autocomplete="off"
    spellcheck="false"
  />
  {#if shown.length}
    <ul id="palette-list" role="listbox" aria-label="Commands">
      {#each shown as c, i (c.id)}
        {#if startsGroup(i)}
          <li class="group" role="presentation">{c.group}</li>
        {/if}
        <li
          id="cmd-{i}"
          role="option"
          aria-selected={i === active}
          class:active={i === active}
          class:danger={c.danger}
          onclick={() => run(c)}
          onkeydown={() => {}}
          onpointermove={() => (active = i)}
        >
          <span class="title">{c.title}</span>
          {#if c.hint}<span class="hint">{c.hint}</span>{/if}
          {#if c.danger}<span class="hint">asks first</span>{/if}
        </li>
      {/each}
    </ul>
  {:else}
    <p class="empty">{commands.length ? 'Nothing matches.' : 'Nothing to do here.'}</p>
  {/if}
  <p class="keys" aria-hidden="true"><kbd>↑</kbd><kbd>↓</kbd> move · <kbd>Enter</kbd> run · <kbd>Esc</kbd> close</p>
</dialog>

<style>
  dialog {
    width: min(36rem, calc(100vw - 2rem));
    margin: 12vh auto auto;
    padding: 0;
    border: 1px solid var(--border);
    border-radius: calc(var(--radius) + 2px);
    background: var(--surface);
    color: var(--text);
    box-shadow: var(--shadow);
    overflow: hidden;
  }
  dialog::backdrop {
    background: rgb(10 14 22 / 0.35);
  }
  input {
    width: 100%;
    padding: 0.85rem 1rem;
    border: 0;
    border-bottom: 1px solid var(--border);
    background: transparent;
    color: inherit;
    font: inherit;
    font-size: 1rem;
    outline: none;
  }
  ul {
    max-height: min(24rem, 55vh);
    margin: 0;
    padding: 0.35rem;
    overflow-y: auto;
    list-style: none;
  }
  .group {
    padding: 0.55rem 0.65rem 0.25rem;
    color: var(--muted);
    font-size: 0.75rem;
    font-weight: 600;
    letter-spacing: 0.03em;
    text-transform: uppercase;
  }
  [role='option'] {
    display: flex;
    align-items: baseline;
    gap: 0.6rem;
    padding: 0.45rem 0.65rem;
    border-radius: 8px;
    cursor: pointer;
  }
  [role='option'].active {
    background: var(--accent-soft);
    color: var(--accent-text);
  }
  [role='option'].danger.active {
    background: var(--remove-soft);
    color: var(--remove);
  }
  .hint {
    margin-left: auto;
    color: var(--muted);
    font-size: 0.8rem;
    white-space: nowrap;
  }
  .hint + .hint {
    margin-left: 0;
  }
  .empty {
    margin: 0;
    padding: 1rem;
    color: var(--muted);
  }
  .keys {
    margin: 0;
    padding: 0.45rem 0.9rem;
    border-top: 1px solid var(--border);
    background: var(--surface-2);
    color: var(--muted);
    font-size: 0.75rem;
  }
  kbd {
    padding: 0 0.3rem;
    border: 1px solid var(--border);
    border-radius: 4px;
    background: var(--surface);
    font-family: var(--mono);
    font-size: 0.7rem;
  }
</style>
