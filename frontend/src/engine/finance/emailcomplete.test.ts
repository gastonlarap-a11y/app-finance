// Mirror of the statement half of backend/finance/emailconfirm_test.go: an expense born from a
// purchase email (confirmed on the desktop, then synced to the iPad) is completed — never
// duplicated — by the card statement or cartola that reports it later, which the iPad imports too.
import { beforeEach, describe, expect, it } from 'vitest'
import { createTestDb } from '@/engine/testing/db'
import { createFinanceService } from '@/engine/finance/service'
import { createSession } from '@/engine/users/service'
import { blankStatement, statementLine } from '@/engine/testing/cardStatement'
import type { SqlDb } from '@/engine/db/types'
import type { CardStatementInput, FinanceServiceContract, ImportCandidate } from '@/services/contract'

let db: SqlDb
let finance: FinanceServiceContract

beforeEach(async () => {
  db = await createTestDb()
  finance = createFinanceService(db, createSession(db))
})

// taxiStatement bills one purchase: TAXI VIAJE 2.340 on 2026-08-12, card 4321.
const taxiStatement = (): CardStatementInput => ({
  ...blankStatement,
  issuer: 'itau', kind: 'nacional', currency: 'CLP', cardLastDigits: '4321',
  statementDate: '2026-08-25', periodFrom: '2026-07-28', periodTo: '2026-08-25',
  lines: [statementLine({ section: 'compra', operationDate: '2026-08-12', reference: '1308 33333333', description: 'TAXI VIAJE',
    operationAmount: '2340', totalAmount: '2340', installmentNumber: 1, installmentsTotal: 1, installmentAmount: '2340' })],
})

const candidate = (c: Partial<ImportCandidate>): ImportCandidate => ({
  date: '', description: '', amount: '', currency: '', cardLastDigits: '', account: '', reference: '',
  installmentsTotal: 1, hint: '', ...c,
})

async function card(): Promise<number> {
  const r = await finance.CreateCard('Itaú', '1000000', 24, '4321')
  expect(r.error).toBeUndefined()
  return r.data!.id
}

// emailExpense stages a purchase email and confirms it, as the desktop's mail reader does.
async function emailExpense(issuer: string, c: Partial<ImportCandidate>, cardId: number | null, category: string): Promise<number> {
  const st = await finance.StageImport({ source: 'email', issuer, items: [candidate(c)] })
  expect(st.error).toBeUndefined()
  const item = (await finance.ListImportItems('pendiente')).data!.at(-1)!
  const r = await finance.ConfirmImportItem(item.id, c.date!, c.description!, category, '', cardId, 'unico', c.amount!, 1, '')
  expect(r.error).toBeUndefined()
  return r.data!.id
}

const expenseRow = (id: number) =>
  db.query('SELECT date, description, category, bank_description, card_id FROM expenses WHERE id = ?', [id])[0]!

async function references(period: string, id: number): Promise<string[]> {
  const sum = await finance.MonthlySummary(period)
  expect(sum.error).toBeUndefined()
  return sum.data!.movimientos.find((m) => m.expenseId === id)?.references ?? []
}

describe('un gasto nacido de un correo y la cartola o el estado de cuenta que lo reporta', () => {
  it('el estado de cuenta lo completa con su tarjeta y su descriptor, sin duplicarlo', async () => {
    const cardId = await card()
    const id = await emailExpense('uber', { date: '2026-08-12', description: 'Uber viaje', amount: '2340', reference: '<uber@test>' }, null, 'Transporte')
    const r = await finance.ImportCardStatement(taxiStatement())
    expect(r.error).toBeUndefined()
    expect(r.data).toMatchObject({ added: 0, reconciled: 1 })
    const ex = expenseRow(id)
    expect([ex.description, ex.category, ex.bank_description, ex.card_id]).toEqual(['Uber viaje', 'Transporte', 'TAXI VIAJE', cardId])
    expect((await finance.ListImportItems('pendiente')).data).toHaveLength(0)
    expect(db.query('SELECT COUNT(*) AS n FROM expenses')[0]!.n).toBe(1)
    // The statement's code, never the email's Message-ID.
    expect(await references('2026-08', id)).toEqual(['1308 33333333'])
  })

  it('en su tarjeta, el estado de cuenta enlaza la cuota y aprende el descriptor', async () => {
    const cardId = await card()
    const id = await emailExpense('banco', { date: '2026-08-12', description: 'UBER', amount: '2340', cardLastDigits: '4321', reference: '<a@test>' }, cardId, 'Transporte')
    const r = await finance.ImportCardStatement(taxiStatement())
    expect(r.data).toMatchObject({ added: 0, linkedInstallments: 1 })
    expect(expenseRow(id).bank_description).toBe('TAXI VIAJE')
  })

  it('la cartola lo completa con su fecha, su descriptor y su código', async () => {
    const id = await emailExpense('mercadopago', { date: '2026-08-12', description: 'Lider Express', amount: '15990', reference: '<mp@test>' }, null, 'Supermercado')
    const r = await finance.StageImport({ source: 'csv', issuer: 'bancochile', items: [
      candidate({ date: '2026-08-13', description: 'COMPRA LIDER EXP 123', amount: '15990', reference: '998877' }),
    ] })
    expect(r.data).toMatchObject({ reconciled: 1, added: 0 })
    const ex = expenseRow(id)
    expect([String(ex.date).slice(0, 10), ex.bank_description, ex.description]).toEqual(['2026-08-13', 'COMPRA LIDER EXP 123', 'Lider Express'])
    expect(await references('2026-08', id)).toEqual(['998877'])
  })
})

describe('la marca «desde correo» en el resumen del mes', () => {
  async function movimiento(id: number) {
    const sum = await finance.MonthlySummary('2026-08')
    return sum.data!.movimientos.find((m) => m.expenseId === id)!
  }

  it('marca el gasto que confirmó un correo y no el anotado a mano', async () => {
    const fromMail = await emailExpense('banco', { date: '2026-08-12', description: 'FARMACIA', amount: '23990', reference: '<f@test>' }, null, 'Salud')
    const hand = await finance.CreateExpense('2026-08-10', 'Pan', 'Salud', '', null, 'unico', '1500', 1)
    expect((await movimiento(fromMail)).fromEmail).toBe(true)
    expect((await movimiento(hand.data!.id)).fromEmail).toBe(false)
  })
})

describe('dos correos de la misma compra', () => {
  it('el comprobante de la tienda y la alerta del banco: la segunda queda marcada como posible duplicado', async () => {
    await finance.StageImport({ source: 'email', issuer: 'paris', items: [
      candidate({ date: '2026-08-12', description: 'Paris Parque Arauco', amount: '29990', reference: '<tienda@test>' }),
    ] })
    await finance.StageImport({ source: 'email', issuer: 'banco', items: [
      candidate({ date: '2026-08-13', description: 'CENCOSUD RETAIL', amount: '29990', cardLastDigits: '4321', reference: '<banco@test>' }),
    ] })
    const items = (await finance.ListImportItems('pendiente')).data!
    const alert = items.find((it) => it.description === 'CENCOSUD RETAIL')!
    const receipt = items.find((it) => it.description === 'Paris Parque Arauco')!
    expect(alert.duplicateItemId).toBe(receipt.id)
    expect(receipt.duplicateItemId).toBeNull()
  })
})

// Mirror of TestHeldEmailKeepsTheAIsCategoryForTheInbox: an email left in the inbox on the desktop
// reaches the iPad with the AI's category, which Importar offers while that category exists.
describe('la categoría que eligió la IA para un correo pendiente', () => {
  it('se ofrece en Importar, sigue un cambio de nombre y cede ante una regla', async () => {
    const salud = await finance.CreateCategory('Salud')
    expect(salud.error).toBeUndefined()
    expect((await finance.CreateCategory('Hogar')).error).toBeUndefined()
    const st = await finance.StageImport({
      source: 'email',
      issuer: 'banco',
      items: [candidate({ date: '2026-08-12', description: 'FARMACIA DEL BARRIO', amount: '23990', reference: '<m1@test>' })],
    })
    expect(st.error).toBeUndefined()
    db.exec("UPDATE import_items SET ai_category = 'Salud'") // what the desktop's StageEmail kept
    const offered = async () => (await finance.ListImportItems('pendiente')).data![0]!.suggestedCategory

    expect(await offered()).toBe('Salud')
    expect((await finance.UpdateCategory(salud.data!.id, 'Salud y farmacia')).error).toBeUndefined()
    expect(await offered()).toBe('Salud y farmacia')
    db.exec("INSERT INTO merchant_rules (user_id, pattern, merchant, category) VALUES (1, 'farmacia del', 'Farmacia Barrio', 'Hogar')")
    expect(await offered()).toBe('Hogar')
    db.exec('DELETE FROM merchant_rules')
    expect((await finance.DeleteCategory(salud.data!.id)).error).toBeUndefined()
    expect(await offered()).toBe('')
  })
})
