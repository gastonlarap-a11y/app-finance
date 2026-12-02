// Mirror of backend/finance/split_test.go: a split expense stays one charge and
// shares each cuota and each refund out between its categories.
import { beforeEach, describe, expect, it } from 'vitest'
import { createTestDb } from '@/engine/testing/db'
import { createFinanceService } from '@/engine/finance/service'
import { createSession } from '@/engine/users/service'
import { shareOut } from '@/engine/finance/splits'
import { Money } from '@/engine/decimal'
import { ErrNotFound, ErrValidation } from '@/engine/errors'
import type { CategoryTotal, FinanceServiceContract, Movimiento, SplitInput } from '@/services/contract'

let finance: FinanceServiceContract

beforeEach(async () => {
  const db = await createTestDb()
  finance = createFinanceService(db, createSession(db))
})

function must<T>(r: { data?: T | null; error?: { message: string } | null }): T {
  expect(r.error ?? null).toBeNull()
  return r.data as T // checked just above: no error means data is set
}

const parts = (...p: [string, string][]): SplitInput[] => p.map(([category, amount]) => ({ category, amount }))
const catTotal = (totals: CategoryTotal[], category: string) => totals.find((c) => c.category === category)?.total ?? '0'

async function movOf(period: string, expenseId: number): Promise<Movimiento> {
  const mv = must(await finance.MonthlySummary(period)).movimientos.find((m) => m.source === 'cuota' && m.expenseId === expenseId)
  expect(mv).toBeDefined()
  return mv as Movimiento // asserted just above
}

describe('shareOut', () => {
  const weights = (...w: string[]) => w.map((amount, i) => ({ category: String.fromCharCode(65 + i), amount: Money.fromString(amount) }))
  it.each([
    ['exact proportions', '10000', ['6000', '4000'], ['6000', '4000']],
    ['a cuota of a split total', '10000', ['20000', '10000'], ['6667', '3333']],
    ['the last part takes the remainder', '100', ['1', '1', '1'], ['33', '33', '34']],
    ['a refund (negative) shares the same way', '-100', ['1', '1', '1'], ['-33', '-33', '-34']],
  ])('%s', (_name, amount, w, want) => {
    const got = shareOut(Money.fromString(amount), weights(...w))
    expect(got.map((s) => s.total.toString())).toEqual(want)
    expect(got.reduce((acc, s) => acc.add(s.total), Money.zero()).toString()).toBe(amount)
  })
})

describe('SetExpenseSplits', () => {
  it('validates the parts and the expense', async () => {
    const ex = must(await finance.CreateExpense('2026-03-10', 'Súper', 'Comida', '', null, 'unico', '10000', 1))
    const trashed = must(await finance.CreateExpense('2026-03-11', 'Viejo', '', '', null, 'unico', '10000', 1))
    expect((await finance.DeleteExpense(trashed.id)).error).toBeFalsy()
    const two = parts(['Comida', '6000'], ['Farmacia', '4000'])
    const eleven = parts(...Array.from({ length: 11 }, (_, i): [string, string] => [String.fromCharCode(97 + i), '1']))
    const cases: [string, number, SplitInput[], string][] = [
      ['one part is not a split', ex.id, parts(['Comida', '10000']), ErrValidation],
      ['more than 10 parts', ex.id, eleven, ErrValidation],
      ['the same category twice', ex.id, parts(['Comida', '6000'], ['comida', '4000']), ErrValidation],
      ['the reserved category', ex.id, parts(['Comida', '6000'], ['Sin categoría', '4000']), ErrValidation],
      ['a zero part', ex.id, parts(['Comida', '10000'], ['Farmacia', '0']), ErrValidation],
      ['parts that do not add up', ex.id, parts(['Comida', '6000'], ['Farmacia', '3000']), ErrValidation],
      ['unknown expense', 9999, two, ErrNotFound],
      ['an expense in the trash is frozen', trashed.id, two, ErrNotFound],
    ]
    for (const [name, id, p, code] of cases) {
      expect((await finance.SetExpenseSplits(id, p)).error?.code, name).toBe(code)
    }

    // A valid split takes the largest part's category; an empty list undoes it.
    expect((await finance.SetExpenseSplits(ex.id, parts(['Farmacia', '4000'], ['Hogar', '6000']))).error).toBeFalsy()
    expect((await movOf('2026-03', ex.id)).category).toBe('Hogar')
    expect(must(await finance.GetExpenseSplits(ex.id))).toEqual(parts(['Farmacia', '4000'], ['Hogar', '6000']))
    expect((await finance.SetExpenseSplits(ex.id, [])).error).toBeFalsy()
    expect((await movOf('2026-03', ex.id)).splits).toEqual([])
    expect(must(await finance.GetExpenseSplits(ex.id))).toEqual([])
    expect((await finance.GetExpenseSplits(trashed.id)).error?.code).toBe(ErrNotFound)
  })

  it('counts a split expense in each of its categories', async () => {
    must(await finance.SetSalary('2026-03', '1000000'))
    const pharmacy = must(await finance.CreateCategory('Farmacia'))
    expect((await finance.SetCategoryBudget(pharmacy.id, '2026-03', '3000')).error).toBeFalsy()
    const run = must(await finance.CreateExpense('2026-03-10', 'Súper', 'Comida', '', null, 'unico', '10000', 1))
    expect((await finance.SetExpenseSplits(run.id, parts(['Comida', '6000'], ['Farmacia', '4000']))).error).toBeFalsy()
    // 30.000 in 3 cuotas split 20.000 / 10.000: each 10.000 cuota is 6.667 / 3.333.
    const sofa = must(await finance.CreateExpense('2026-03-12', 'Sillón', 'Hogar', '', null, 'cuotas', '10000', 3))
    expect((await finance.SetExpenseSplits(sofa.id, parts(['Hogar', '20000'], ['Regalos', '10000']))).error).toBeFalsy()

    let sum = must(await finance.MonthlySummary('2026-03'))
    expect(sum.gastos).toBe('20000')
    const shares: [string, string][] = [
      ['Comida', '6000'],
      ['Farmacia', '4000'],
      ['Hogar', '6667'],
      ['Regalos', '3333'],
    ]
    for (const [cat, want] of shares) {
      expect(catTotal(sum.porCategoria, cat), cat).toBe(want)
    }
    expect((await movOf('2026-03', run.id)).splits).toEqual([
      { category: 'Comida', total: '6000' },
      { category: 'Farmacia', total: '4000' },
    ])
    // The Farmacia budget sees its 4.000 share.
    expect(sum.presupuestos).toHaveLength(1)
    expect(sum.presupuestos[0]).toMatchObject({ category: 'Farmacia', spent: '4000', over: true })

    // A refund of the split run comes back in the same proportions.
    must(await finance.CreateRefund(run.id, '2026-03', '1000', 'devolución'))
    sum = must(await finance.MonthlySummary('2026-03'))
    expect(catTotal(sum.porCategoria, 'Farmacia')).toBe('3600')

    // The year and the trend split it too.
    const year = must(await finance.YearSummary(2026))
    expect(year.categoriaMeses.find((r) => r.category === 'Farmacia')?.months[2]).toBe('3600')
    const trend = must(await finance.SpendingTrend('2026-03', 3))
    expect(trend.categories.find((c) => c.category === 'Regalos')?.current).toBe('3333')

    // Search finds it under any part's category, and a rename reaches the parts.
    const found = must(
      await finance.SearchExpenses({ text: '', category: 'Farmacia', tag: '', cardId: null, fromPeriod: '', toPeriod: '', limit: 0, offset: 0 }),
    )
    expect(found.count).toBe(1)
    expect(found.items[0]?.expense.id).toBe(run.id)
    expect(found.items[0]?.splits).toEqual(parts(['Comida', '6000'], ['Farmacia', '4000']))
    must(await finance.UpdateCategory(pharmacy.id, 'Salud'))
    expect(catTotal(must(await finance.MonthlySummary('2026-03')).porCategoria, 'Salud')).toBe('3600')

    // A trashed split expense counts nowhere; restoring it brings its shares back.
    expect((await finance.DeleteExpense(run.id)).error).toBeFalsy()
    expect(catTotal(must(await finance.MonthlySummary('2026-03')).porCategoria, 'Salud')).toBe('0')
    expect((await finance.RestoreExpense(run.id)).error).toBeFalsy()
    expect(catTotal(must(await finance.MonthlySummary('2026-03')).porCategoria, 'Salud')).toBe('3600')
  })
})
