import { describe, expect, it } from 'vitest'
import type { EngineStatus, MailState, MailSyncSummary } from '@/services/contract'
import { ENGINE_GUIDES, PROVIDERS, dayText, engineLabel, engineState, errorKindText, lastReadText, nextReadText, providerOf, summaryParts, syncToast } from './mailsetup'

const summary = (over: Partial<MailSyncSummary> = {}): MailSyncSummary => ({
  messages: 0, skipped: 0, read: 0, purchases: 0, unreadable: 0, noAmount: 0, confirmed: 0, merged: 0, pending: 0, duplicates: 0, reconciled: 0, ...over,
})

const engine = (id: string, label: string, state = 'ready'): EngineStatus => ({
  id, label, state, version: '', path: '', detail: '', models: null, local: id === 'ollama',
})

describe('proveedores de correo', () => {
  it('reconoce el proveedor por su servidor', () => {
    expect(providerOf('').id).toBe('gmail')
    expect(providerOf('IMAP.gmail.com').id).toBe('gmail')
    expect(providerOf('imap.mail.me.com').id).toBe('icloud')
    expect(providerOf('imap.ejemplo.cl').id).toBe('otro')
  })

  it('cada paso con enlace abre una página https oficial', () => {
    for (const p of PROVIDERS) for (const s of p.steps) if (s.link) expect(s.link.url).toMatch(/^https:\/\/(myaccount\.google\.com|account\.apple\.com)(\/|$)/)
  })
})

describe('motores de IA', () => {
  it('hay una guía para cada motor, con su página oficial', () => {
    for (const id of ['claude', 'codex', 'gemini', 'ollama']) expect(ENGINE_GUIDES[id]?.url).toMatch(/^https:\/\//)
  })

  it('nombra cada estado y cada falla en español', () => {
    expect(engineState(engine('claude', 'Claude'))).toEqual({ text: 'Lista', tone: 'positive' })
    expect(engineState(engine('claude', 'Claude', 'signed_out')).tone).toBe('caution')
    expect(engineState(engine('codex', 'Codex', 'not_installed')).text).toBe('No instalada')
    expect(errorKindText('usage_limit')).toContain('límite de uso')
    expect(errorKindText('desconocido')).toBe(errorKindText('failed'))
    expect(engineLabel('auto', [])).toBe('Automático')
    expect(engineLabel('claude', [engine('claude', 'Claude')])).toBe('Claude')
  })
})

describe('resultado de una revisión', () => {
  it('cuenta solo lo que pasó', () => {
    expect(summaryParts(summary({ confirmed: 3, pending: 1 }))).toEqual(['3 gastos agregados', '1 por revisar'])
    expect(summaryParts(summary({ merged: 1, unreadable: 2 }))).toEqual(['1 gasto completado', '2 correos ilegibles'])
    expect(summaryParts(summary())).toEqual([])
  })

  it('avisa al terminar solo si hubo algo o falló', () => {
    expect(syncToast({ userId: 1, summary: summary({ confirmed: 2 }) })).toEqual({ text: 'Correo revisado: 2 gastos agregados.', tone: 'success' })
    expect(syncToast({ userId: 1, summary: summary({ duplicates: 4 }) })).toBeNull()
    expect(syncToast({ userId: 1, error: 'límite de uso' })).toEqual({ text: 'No se pudo revisar el correo: límite de uso', tone: 'error' })
  })

  it('describe la última revisión', () => {
    const st = { lastSyncedAt: null, syncing: false, lastEngine: '', last: summary() } as unknown as MailState
    expect(lastReadText(st, [])).toBe('Aún no se ha revisado.')
    const done = { ...st, lastSyncedAt: '2026-12-12T13:20:00Z', lastEngine: 'claude', last: summary({ confirmed: 1 }) }
    expect(lastReadText(done, [engine('claude', 'Claude')])).toMatch(/^Revisado el .+ con Claude · 1 gasto agregado$/)
    expect(lastReadText({ ...done, last: summary() }, [])).toMatch(/sin compras nuevas$/)
  })

  it('nombra los pedidos sin monto en la revisión, pero no avisa por ellos', () => {
    const done = { lastSyncedAt: '2026-12-12T13:20:00Z', syncing: false, lastEngine: '', last: summary({ noAmount: 3 }) } as unknown as MailState
    expect(lastReadText(done, [])).toMatch(/· 3 pedidos sin monto \(llegan con su pago\)$/)
    expect(syncToast({ userId: 1, summary: summary({ noAmount: 3 }) })).toBeNull()
  })

  it('dice desde dónde lee la próxima revisión', () => {
    const fresh = { lastSyncedAt: null, startDate: '2026-11-01' } as unknown as MailState
    expect(nextReadText(fresh)).toBe('La primera revisión lee desde el 01-11-2026.')
    expect(nextReadText({ ...fresh, lastSyncedAt: '2026-12-12T13:20:00Z' })).toBe('La próxima revisión lee solo los correos que lleguen después de esta.')
    expect(dayText('2026-11-01')).toBe('01-11-2026')
  })
})
