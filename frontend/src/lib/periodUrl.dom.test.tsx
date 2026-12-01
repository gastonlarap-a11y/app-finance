import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { createStore } from 'jotai'
import { periodAtom } from '@/atoms/finance'
import { startPeriodSync } from '@/lib/periodUrl'

// Sets the hash like a pasted link or back/forward would (hashchange fires).
async function goTo(hash: string): Promise<void> {
  const changed = new Promise((resolve) => window.addEventListener('hashchange', resolve, { once: true }))
  window.location.hash = hash
  await changed
}

let stop: () => void = () => undefined

beforeEach(() => {
  history.replaceState(null, '', '#/resumen')
})
afterEach(() => stop())

describe('startPeriodSync', () => {
  it('a URL with a month opens that month (reload, pasted link)', () => {
    history.replaceState(null, '', '#/resumen?mes=2025-03')
    const store = createStore()
    stop = startPeriodSync(store)
    expect(store.get(periodAtom)).toBe('2025-03')
  })

  it('a month screen without one gets the selected month, in place', () => {
    const store = createStore()
    store.set(periodAtom, '2026-07')
    const entries = history.length
    stop = startPeriodSync(store)
    expect(window.location.hash).toBe('#/resumen?mes=2026-07')
    expect(history.length).toBe(entries)
  })

  it('turning the month rewrites the URL without adding history entries', () => {
    const store = createStore()
    store.set(periodAtom, '2026-07')
    stop = startPeriodSync(store)
    const entries = history.length
    store.set(periodAtom, '2026-08')
    store.set(periodAtom, '2026-09')
    expect(window.location.hash).toBe('#/resumen?mes=2026-09')
    expect(history.length).toBe(entries)
  })

  it('back/forward to another month moves the atom', async () => {
    const store = createStore()
    store.set(periodAtom, '2026-07')
    stop = startPeriodSync(store)
    await goTo('#/fijos?mes=2024-12')
    expect(store.get(periodAtom)).toBe('2024-12')
  })

  it('screens without a month keep their URL', async () => {
    const store = createStore()
    stop = startPeriodSync(store)
    await goTo('#/buscar?q=uber')
    store.set(periodAtom, '2026-01')
    expect(window.location.hash).toBe('#/buscar?q=uber')
  })
})
