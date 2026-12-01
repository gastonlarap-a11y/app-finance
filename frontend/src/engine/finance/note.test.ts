// Mirror of backend/finance/note_test.go: the user's free-text note on an
// expense — set, cleared, bounded, frozen in the trash, kept by edits and by
// the bank merge, and found by the accent-free search.
import { beforeEach, describe, expect, it } from 'vitest'
import { createTestDb } from '@/engine/testing/db'
import { createFinanceService } from '@/engine/finance/service'
import { createSession } from '@/engine/users/service'
import { blankStatement, statementLine } from '@/engine/testing/cardStatement'
import type { SqlDb } from '@/engine/db/types'
import type { FinanceServiceContract } from '@/services/contract'

let db: SqlDb
let finance: FinanceServiceContract

beforeEach(async () => {
  db = await createTestDb()
  finance = createFinanceService(db, createSession(db))
})

async function create(date: string, description: string, cardId: number | null = null): Promise<number> {
  const r = await finance.CreateExpense(date, description, 'Comida', '', cardId, 'unico', '2340', 1)
  expect(r.error).toBeUndefined()
  return r.data!.id
}

const noteOf = (id: number) => String(db.query('SELECT note FROM expenses WHERE id = ?', [id])[0]!.note)

async function movNote(period: string, id: number) {
  return (await finance.MonthlySummary(period)).data!.movimientos.find((m) => m.expenseId === id)?.note
}

describe('SetExpenseNote', () => {
  it('saves a trimmed note, shows it on the month and clears it', async () => {
    const id = await create('2026-02-10', 'Perfume')
    expect((await finance.SetExpenseNote(id, '  Cumpleaños de la Cami  ')).error).toBeUndefined()
    expect(await movNote('2026-02', id)).toBe('Cumpleaños de la Cami')
    expect((await finance.SetExpenseNote(id, '   ')).error).toBeUndefined()
    expect(await movNote('2026-02', id)).toBe('')
  })

  it('counts characters, not bytes: 500 fit, 501 do not', async () => {
    const id = await create('2026-02-10', 'Perfume')
    expect((await finance.SetExpenseNote(id, 'ñ'.repeat(500))).error).toBeUndefined()
    expect((await finance.SetExpenseNote(id, 'a'.repeat(501))).error?.code).toBe('VALIDATION_ERROR')
    expect(noteOf(id)).toBe('ñ'.repeat(500))
  })

  it('an unknown expense or one in the trash is not found', async () => {
    const trashed = await create('2026-02-11', 'Viejo')
    expect((await finance.DeleteExpense(trashed)).error).toBeUndefined()
    expect((await finance.SetExpenseNote(9999, 'x')).error?.code).toBe('NOT_FOUND')
    expect((await finance.SetExpenseNote(trashed, 'x')).error?.code).toBe('NOT_FOUND')
    expect(noteOf(trashed)).toBe('')
  })

  it('survives an edit and the bank merge', async () => {
    const card = await finance.CreateCard('Itaú', '1000000', 24, '4321')
    const id = await create('2026-08-12', 'Taxi', card.data!.id)
    expect((await finance.SetExpenseNote(id, 'reembolsable por la empresa')).error).toBeUndefined()

    const edit = await finance.UpdateExpense(id, '2026-08-12', 'Taxi al aeropuerto', 'Transporte', '', card.data!.id, 'unico', '2340', 1)
    expect(edit.error).toBeUndefined()
    expect(noteOf(id)).toBe('reembolsable por la empresa')

    const imported = await finance.ImportCardStatement({
      ...blankStatement,
      issuer: 'itau', kind: 'nacional', currency: 'CLP', cardLastDigits: '4321',
      statementDate: '2026-08-25', periodFrom: '2026-07-28', periodTo: '2026-08-25',
      lines: [statementLine({ section: 'compra', operationDate: '2026-08-12', reference: '1308 33333333', description: 'TAXI VIAJE',
        operationAmount: '2340', totalAmount: '2340', installmentNumber: 1, installmentsTotal: 1, installmentAmount: '2340' })],
    })
    expect(imported.data).toMatchObject({ merged: 1 })
    expect(noteOf(id)).toBe('reembolsable por la empresa')
  })

  it('search finds a word of the note, ignoring accents', async () => {
    const coffee = await create('2026-03-05', 'Starbucks')
    await create('2026-03-06', 'Jumbo')
    expect((await finance.SetExpenseNote(coffee, 'Café con el equipo')).error).toBeUndefined()
    const res = await finance.SearchExpenses({ text: 'cafe', category: '', tag: '', cardId: null, fromPeriod: '', toPeriod: '', limit: 0, offset: 0 })
    expect(res.data?.count).toBe(1)
    expect(res.data?.items[0]?.expense).toMatchObject({ id: coffee, note: 'Café con el equipo' })
  })
})
