// Mirror of backend/finance/plans_test.go: the purchases in cuotas still
// billing after a month, and what they bill month by month.
import { beforeEach, describe, expect, it } from 'vitest'
import { createTestDb } from '@/engine/testing/db'
import { createFinanceService } from '@/engine/finance/service'
import { createSession } from '@/engine/users/service'
import type { FinanceServiceContract } from '@/services/contract'

let finance: FinanceServiceContract

beforeEach(async () => {
  const db = await createTestDb()
  finance = createFinanceService(db, createSession(db))
})

function must<T>(r: { data?: T | null; error?: { message: string } | null }): T {
  expect(r.error ?? null).toBeNull()
  return r.data as T // checked just above: no error means data is set
}

describe('ActiveInstallmentPlans', () => {
  it('lists the plans still billing, the one ending first first, and their months', async () => {
    const card = must(await finance.CreateCard('Visa', '1000000', 24, ''))
    must(await finance.CreateExpense('2026-08-10', 'Sillón', 'Hogar', '', null, 'cuotas', '100000', 3))
    must(await finance.CreateExpense('2026-09-05', 'Televisor', 'Tecnología', 'Tienda', card.id, 'cuotas', '50000', 12))
    must(await finance.CreateExpense('2026-09-06', 'Super', 'Comida', '', null, 'unico', '30000', 1))
    const bici = must(await finance.CreateExpense('2026-08-01', 'Bicicleta', 'Deporte', '', null, 'cuotas', '20000', 6))
    expect((await finance.DeleteExpense(bici.id)).error ?? null).toBeNull()

    const got = must(await finance.ActiveInstallmentPlans('2026-08'))
    expect(got.plans.map((p) => p.description)).toEqual(['Sillón', 'Televisor'])
    expect(got.plans[0]).toMatchObject({ remainingCount: 2, remaining: '200000', monthly: '100000', lastPeriod: '2026-10', total: 3 })
    expect(got.plans[1]).toMatchObject({ cardName: 'Visa', merchant: 'Tienda', remainingCount: 12, lastPeriod: '2027-08' })
    expect(got.remaining).toBe('800000')
    expect(got.months).toHaveLength(12)
    expect(got.months.slice(0, 3)).toEqual([
      { period: '2026-09', amount: '150000' },
      { period: '2026-10', amount: '150000' },
      { period: '2026-11', amount: '50000' },
    ])
    expect(got.months[11]?.period).toBe('2027-08')

    expect(must(await finance.ActiveInstallmentPlans('2027-08'))).toEqual({ plans: [], months: [], remaining: '0' })
    expect((await finance.ActiveInstallmentPlans('2026-13')).error).toBeTruthy()
  })
})
