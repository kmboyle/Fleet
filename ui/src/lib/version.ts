/** The UI bundle a document loads, as its index.html names it. */
function bundle(doc: Document): string | undefined {
  return doc.querySelector<HTMLScriptElement>('script[type="module"][src]')?.getAttribute('src') ?? undefined
}

// Vite's dev server loads /src/main.ts, which never changes name.
const loaded = import.meta.env.DEV ? undefined : bundle(document)

/** Whether the server now serves another UI bundle than this page runs:
 *  the hub or agent was deployed since the page loaded, and the page may
 *  misread the new API. */
export async function outdated(): Promise<boolean> {
  if (!loaded) return false
  const r = await fetch('/', { cache: 'no-store' })
  if (!r.ok) return false
  const now = bundle(new DOMParser().parseFromString(await r.text(), 'text/html'))
  return !!now && now !== loaded
}
