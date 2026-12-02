// Mirror of backend/finance/networth_test.go: net worth at each close —
// accounts, card debt billed and to be billed, receivables — agreeing with
// AccountsClosing, the same numbers on both sides.
import { beforeEach, describe, expect, it } from 'vitest'
import { createTestDb } from '@/engine/testing/db'
import { createFinanceService } from '@/engine/finance/service'
import { createSession } from '@/engine/users/service'
import { addMonths, currentPeriod } from '@/engine/finance/period'
import { Money } from '@/engine/decimal'
import type { FinanceServiceContract, NetWorthMonth } from '@/services/contract'

let finance: FinanceServiceContract
let db: Awaited<ReturnType<typeof createTestDb>>

beforeEach(async () => {
  db = await createTestDb()
  finance = createFinanceService(db, createSession(db))
})

function must<T>(r: { data?: T | null; error?: { message: string } | null }): T {
  expect(r.error ?? null).toBeNull()
  return r.data as T // checked just above: no error means data is set
}

// netWorthCase: a checking account with the salary, a card paid from it the
// month after each statement, 100.000 at once and 300.000 in 3 cuotas (July).
async function netWorthCase() {
  const checking = must(await finance.CreateAccount('Corriente', 'corriente', '1000000', '2026-07', true))
  for (const p of ['2026-07', '2026-08', '2026-09']) must(await finance.SetSalary(p, '2000000'))
  const card = must(await finance.CreateCard('Visa', '3000000', 24, '1111'))
  expect((await finance.SetCardAccount(card.id, checking.id)).error).toBeFalsy()
  must(await finance.CreateExpense('2026-07-10', 'Zapatillas', '', '', card.id, 'unico', '100000', 1))
  const tv = must(await finance.CreateExpense('2026-07-15', 'Televisor', '', '', card.id, 'cuotas', '100000', 3))
  return { checking: checking.id, tv: tv.id }
}

async function history(from: string, to: string): Promise<Map<string, NetWorthMonth>> {
  return new Map(must(await finance.NetWorthHistory(from, to)).map((m) => [m.period, m]))
}

describe('NetWorthHistory', () => {
  it('accounts, card debt billed and to be billed, month by month', async () => {
    await netWorthCase()
    const h = await history('2026-07', '2026-09')
    expect(h.get('2026-07')).toMatchObject({
      cuentas: '3000000', deudaTarjetas: '200000', cuotasPorFacturar: '200000', patrimonio: '2600000', conciliado: false,
    })
    expect(h.get('2026-08')).toMatchObject({
      cuentas: '4800000', deudaTarjetas: '100000', cuotasPorFacturar: '100000', patrimonio: '4600000',
    })
    // Buying on the card never changes net worth by itself: September only adds the salary.
    expect(h.get('2026-09')?.patrimonio).toBe('6600000')
    expect(h.size).toBe(3)
  })

  it('a statement marked paid within its month leaves no card debt and the same net worth', async () => {
    await netWorthCase()
    for (const r of db.query("SELECT id FROM installments WHERE period = '2026-07'", [])) {
      const id = Number(r.id)
      expect((await finance.SetInstallmentPaid(id, true)).error).toBeUndefined()
      db.exec('UPDATE installments SET paid_at = ? WHERE id = ?', ['2026-07-28 20:00:00-04:00', id])
    }
    const jul = (await history('2026-07', '2026-07')).get('2026-07')!
    expect(jul).toMatchObject({ cuentas: '2800000', deudaTarjetas: '0', patrimonio: '2600000' })
  })

  it('receivables, a reconciled month, a goal account counted once, agreeing with AccountsClosing', async () => {
    const { checking, tv } = await netWorthCase()
    const owed = must(await finance.CreateReceivable(tv, 'Camila', '50000'))
    must(await finance.SettleReceivable(owed.id, '2026-09'))
    const savings = must(await finance.CreateAccount('Ahorro', 'ahorro', '500000', '2026-08', false))
    const goal = must(await finance.CreateSavingsGoal('Vacaciones', '2000000', ''))
    expect((await finance.SetSavingsGoalAccount(goal.id, savings.id)).error).toBeFalsy()
    expect((await finance.SetAccountReconciliation(checking, '2026-08', '4750000')).error).toBeFalsy()
    expect((await finance.SetAccountReconciliation(savings.id, '2026-08', '500000')).error).toBeFalsy()

    const h = await history('2026-07', '2026-09')
    expect([h.get('2026-07')?.porCobrar, h.get('2026-08')?.porCobrar, h.get('2026-09')?.porCobrar]).toEqual(['50000', '50000', '0'])
    const aug = h.get('2026-08')!
    expect(aug).toMatchObject({ enMetas: '500000', cuentas: '5250000', patrimonio: '5100000', conciliado: true })
    expect(h.get('2026-07')?.conciliado).toBe(false)

    const closing = must(await finance.AccountsClosing('2026-08'))
    expect(Money.fromString(aug.cuentas).sub(Money.fromString(aug.deudaTarjetas)).toString()).toBe(
      Money.fromString(closing.total).add(Money.fromString(closing.saved)).toString(),
    )
  })

  it('leaves out the trash; a profile without accounts has no history', async () => {
    expect(must(await finance.NetWorthHistory('2026-07', '2026-09'))).toEqual([])
    const { tv } = await netWorthCase()
    expect((await finance.DeleteExpense(tv)).error).toBeFalsy()
    expect((await history('2026-07', '2026-07')).get('2026-07')).toMatchObject({ deudaTarjetas: '100000', cuotasPorFacturar: '0' })
  })

  it.each([
    ['invalid period', '2026-13', '2026-12'],
    ['from after to', '2026-09', '2026-07'],
    ['a month not closed yet', currentPeriod(), addMonths(currentPeriod(), 1)],
    ['more than 36 months', '2020-01', '2026-01'],
  ])('rejects %s', async (_label, from, to) => {
    expect((await finance.NetWorthHistory(from, to)).error?.code).toBe('VALIDATION_ERROR')
  })
})
