// Mirror of backend/finance/cashflow_test.go: the committed forecast plus the
// usual one-off spending and pending receivables, with "today" in October 2026.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestDb } from '@/engine/testing/db'
import { createFinanceService } from '@/engine/finance/service'
import { createSession } from '@/engine/users/service'
import { Money } from '@/engine/decimal'
import type { ExpenseFilter, FinanceServiceContract } from '@/services/contract'

let finance: FinanceServiceContract

beforeEach(async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-10-15T12:00:00'))
  const db = await createTestDb()
  finance = createFinanceService(db, createSession(db))
})

afterEach(() => {
  vi.useRealTimers()
})

function must<T>(r: { data?: T | null; error?: { message: string } | null }): T {
  expect(r.error ?? null).toBeNull()
  return r.data as T // checked just above: no error means data is set
}

const minus = (a: string, b: string) => Money.fromString(a).sub(Money.fromString(b)).toString()
const filter = (from: string, to: string): ExpenseFilter => ({
  text: '', category: '', tag: '', cardId: null, fromPeriod: from, toPeriod: to, limit: 0, offset: 0,
})

// spendingHistory: one-off purchases of 90.000, 60.000 and 150.000 (Jul–Sep,
// average 100.000) plus 300.000 in 3 cuotas in August (committed, not variable).
async function spendingHistory() {
  for (const p of ['2026-07', '2026-08', '2026-09', '2026-10', '2026-11']) must(await finance.SetSalary(p, '2000000'))
  for (const [date, amount] of [['2026-07-05', '90000'], ['2026-08-05', '60000'], ['2026-09-05', '150000']] as const) {
    must(await finance.CreateExpense(date, 'Super', 'Comida', '', null, 'unico', amount, 1))
  }
  must(await finance.CreateExpense('2026-08-10', 'Sillón', 'Hogar', '', null, 'cuotas', '100000', 3))
}

describe('CashFlowForecast', () => {
  it('estimates variable spending on top of the committed', async () => {
    await spendingHistory()
    must(await finance.CreateExpense('2026-10-03', 'Farmacia', 'Salud', '', null, 'unico', '30000', 1))

    const cf = must(await finance.CashFlowForecast('2026-09', 3))
    expect(cf.variable).toEqual({ average: '100000', from: '2026-07', to: '2026-09', months: 3 })
    const [sep, oct, nov] = cf.months
    expect([sep?.gastoVariable, oct?.gastoVariable, nov?.gastoVariable]).toEqual(['0', '70000', '100000'])
    expect(sep?.saldoEstimado).toBe(sep?.saldoProyectado)
    expect(oct?.saldoEstimado).toBe(minus(oct!.saldoProyectado, '70000'))
    expect(nov?.saldoEstimado).toBe(minus(nov!.saldoProyectado, '170000'))

    const committed = must(await finance.CommitmentsForecast('2026-09', 3))
    committed.forEach((fm, i) => expect(cf.months[i]).toMatchObject(fm))
  })

  it('refunds lower the average; a young profile averages what it has; no history, no estimate', async () => {
    await spendingHistory()
    const july = must(await finance.SearchExpenses(filter('2026-07', '2026-07'))).items[0]!.expense.id
    must(await finance.CreateRefund(july, '2026-08', '30000', 'devolución'))
    expect(must(await finance.CashFlowForecast('2026-10', 1)).variable.average).toBe('90000')
  })

  it('a profile younger than the window averages what it has', async () => {
    must(await finance.CreateExpense('2026-09-05', 'Super', '', '', null, 'unico', '80000', 1))
    expect(must(await finance.CashFlowForecast('2026-10', 1)).variable).toEqual({
      average: '80000', from: '2026-09', to: '2026-09', months: 1,
    })
  })

  it('without history there is no estimate', async () => {
    must(await finance.SetSalary('2026-10', '2000000'))
    const cf = must(await finance.CashFlowForecast('2026-10', 2))
    expect(cf.variable).toEqual({ average: '0', from: '', to: '', months: 0 })
    for (const m of cf.months) expect(m.saldoEstimado).toBe(m.saldoProyectado)
  })

  it('pending receivables come back in the current month (or `from`); a reconciled close restarts', async () => {
    await spendingHistory()
    const sep = must(await finance.SearchExpenses(filter('2026-09', '2026-09'))).items[0]!.expense.id
    must(await finance.CreateReceivable(sep, 'Camila', '50000'))

    let cf = must(await finance.CashFlowForecast('2026-09', 3))
    expect([cf.porCobrar, cf.porCobrarEn]).toEqual(['50000', '2026-10'])
    expect(cf.months[1]?.porCobrar).toBe('50000')
    expect(cf.months[1]?.saldoEstimado).toBe(minus(cf.months[1]!.saldoProyectado, '50000')) // −100.000 + 50.000
    expect(must(await finance.CashFlowForecast('2026-11', 2)).porCobrarEn).toBe('2026-11')

    must(await finance.SetReconciliation('2026-10', '1234567'))
    cf = must(await finance.CashFlowForecast('2026-09', 3))
    expect(cf.months[1]?.saldoEstimado).toBe('1234567')
    expect(cf.months[2]?.saldoEstimado).toBe(minus(cf.months[2]!.saldoProyectado, '100000'))
  })

  it.each([
    ['invalid period', '2026-13', 6],
    ['no months', '2026-10', 0],
    ['more than 36 months', '2026-10', 37],
  ])('rejects %s', async (_label, from, months) => {
    expect((await finance.CashFlowForecast(from, months)).error?.code).toBe('VALIDATION_ERROR')
  })
})
