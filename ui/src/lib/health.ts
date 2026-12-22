import type { Health, HealthUnit } from './api'

/** A unit's name without ".service", for display. */
export const unitName = (u: string) => u.replace(/\.service$/, '')

/** Whether a watched unit is as it should be: running, or a oneshot whose
 *  last run succeeded. Mirrors internal/health's Unit.OK. */
export function healthy(u: HealthUnit): boolean {
  if (['active', 'reloading', 'refreshing'].includes(u.activeState)) return true
  return u.activeState === 'inactive' && u.loadState === 'loaded' && u.result === 'success' && !!u.changed
}

/** A short word for a unit's state. */
export function stateWord(u: HealthUnit): string {
  if (u.loadState === 'not-found') return 'missing'
  if (u.activeState === 'failed') return 'failed'
  if (u.activeState === 'activating') return 'starting'
  if (u.activeState === 'deactivating') return 'stopping'
  if (u.activeState === 'inactive') return healthy(u) ? 'ran ok' : 'stopped'
  return u.subState || u.activeState
}

/** Units that need a look: failed ones and watched ones not healthy, once each. */
export function problems(h: Health): HealthUnit[] {
  const out = h.watched.filter((u) => !healthy(u))
  for (const u of h.failed) if (!out.some((o) => o.unit === u.unit)) out.push(u)
  return out
}

/** One line for a host card. */
export function healthLine(h?: Health): { key: 'ok' | 'bad' | 'off'; text: string } {
  if (!h) return { key: 'off', text: 'No service health (agent too old)' }
  const p = problems(h)
  if (p.length) return { key: 'bad', text: p.map((u) => `${unitName(u.unit)} ${stateWord(u)}`).join(' · ') }
  const n = h.watched.length
  return { key: 'ok', text: n ? `No failed units · ${n} watched up` : 'No failed units' }
}
