import { getDefaultStore } from 'jotai'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { noticesAtom } from '@/lib/notify'
import { onUnhandledRejection } from '@/lib/unhandled'
import { errorText } from '@/lib/useQuery'

const store = getDefaultStore()

afterEach(() => {
  store.set(noticesAtom, [])
  vi.restoreAllMocks()
})

describe('errorText', () => {
  it.each([
    ['an Error', new Error('disco lleno'), 'disco lleno'],
    ['a string', 'sin conexión', 'sin conexión'],
    ['an object with a message (Wails call error)', { message: 'database is locked', kind: 'RuntimeError' }, 'database is locked'],
    ['anything else', 42, '42'],
    ['undefined', undefined, 'undefined'],
  ])('reads %s', (_label, reason, want) => {
    expect(errorText(reason)).toBe(want)
  })
})

describe('onUnhandledRejection', () => {
  it('shows an error toast and reports the message with its stack', () => {
    const report = vi.fn(() => Promise.resolve())
    const err = new Error('disk I/O error')

    onUnhandledRejection(err, report)

    const notices = store.get(noticesAtom)
    expect(notices).toHaveLength(1)
    expect(notices[0]).toMatchObject({ tone: 'error', message: 'No se pudo completar la acción: disk I/O error' })
    expect(report).toHaveBeenCalledWith('unhandled rejection: disk I/O error', err.stack)
  })

  it('reports a non-Error reason without a stack', () => {
    const report = vi.fn(() => Promise.resolve())
    onUnhandledRejection('timeout', report)
    expect(report).toHaveBeenCalledWith('unhandled rejection: timeout', '')
  })

  it('a failing reporter is logged, never rethrown', async () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined)
    const report = vi.fn(() => Promise.reject(new Error('binding gone')))

    expect(() => onUnhandledRejection(new Error('boom'), report)).not.toThrow()
    await vi.waitFor(() => expect(consoleError).toHaveBeenCalledWith('could not report the error:', expect.any(Error)))
    expect(store.get(noticesAtom)).toHaveLength(1)
  })
})
