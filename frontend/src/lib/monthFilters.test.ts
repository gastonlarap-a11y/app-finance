import { describe, expect, it } from 'vitest'
import type { BudgetStatus, Movimiento } from '@/services/contract'
import { categoryRows, filterMovements, isFiltering, movType, NO_FILTER, totalOf } from './monthFilters'

const mov = (over: Partial<Movimiento>): Movimiento => ({
  source: 'cuota', installmentId: 1, expenseId: 1, fixedId: null, refundId: null, description: 'Compra',
  bankDescription: '', note: '', splits: [], currency: '', originalAmount: '', category: 'Comida', merchant: '',
  cardId: null, cardName: '', kind: 'unico', number: 1, total: 1, amount: '1000', status: 'pendiente', date: null,
  ufAmount: null, estimado: false, soFar: null, remaining: null, remainingCount: 0, tags: [], references: [],
  fromEmail: false, ...over,
})

const cafe = mov({ installmentId: 1, description: 'Café de la esquina', category: 'Comida', amount: '3500', status: 'pagado', fromEmail: true })
const tv = mov({ installmentId: 2, description: 'Televisor', category: 'Hogar', total: 12, number: 3, amount: '25000', cardId: 7, tags: ['casa'] })
const rent = mov({ installmentId: 0, source: 'fijo', fixedId: 4, description: 'Arriendo', category: 'Hogar', amount: '400000' })
const back = mov({ installmentId: 0, source: 'reembolso', refundId: 9, description: 'Devolución', category: 'Hogar', amount: '-5000' })
const split = mov({ installmentId: 5, description: 'Super', category: 'Comida', splits: [{ category: 'Comida', total: '6000' }, { category: 'Aseo', total: '2000' }], amount: '8000' })
const all = [cafe, tv, rent, back, split]

describe('movType', () => {
  it('names each row the way the user thinks of it', () => {
    expect([cafe, tv, rent, back].map(movType)).toEqual(['unico', 'cuotas', 'fijo', 'reembolso'])
  })
})

describe('filterMovements', () => {
  it('keeps everything with no filter', () => {
    expect(filterMovements(all, NO_FILTER)).toEqual(all)
    expect(isFiltering(NO_FILTER)).toBe(false)
  })

  it('filters by status, type, card and email origin', () => {
    expect(filterMovements(all, { ...NO_FILTER, status: 'pagado' })).toEqual([cafe])
    expect(filterMovements(all, { ...NO_FILTER, type: 'cuotas' })).toEqual([tv])
    expect(filterMovements(all, { ...NO_FILTER, type: 'fijo' })).toEqual([rent])
    expect(filterMovements(all, { ...NO_FILTER, cardId: 7 })).toEqual([tv])
    expect(filterMovements(all, { ...NO_FILTER, fromEmail: true })).toEqual([cafe])
  })

  it('finds a split row under each of its categories', () => {
    expect(filterMovements(all, { ...NO_FILTER, category: 'Aseo' })).toEqual([split])
    expect(filterMovements(all, { ...NO_FILTER, category: 'Comida' })).toEqual([cafe, split])
  })

  it('searches text without case or accents, every word', () => {
    expect(filterMovements(all, { ...NO_FILTER, text: 'CAFE esquina' })).toEqual([cafe])
    expect(filterMovements(all, { ...NO_FILTER, text: 'casa' })).toEqual([tv])
    expect(filterMovements(all, { ...NO_FILTER, text: 'cafe televisor' })).toEqual([])
    expect(isFiltering({ ...NO_FILTER, text: '  ' })).toBe(false)
  })

  it('combines filters', () => {
    expect(filterMovements(all, { ...NO_FILTER, category: 'Hogar', type: 'fijo' })).toEqual([rent])
  })
})

describe('totalOf', () => {
  it('adds the rows exactly, refunds subtracting', () => {
    expect(totalOf([tv, rent, back])).toBe('420000')
    expect(totalOf([])).toBe('0')
  })
})

describe('categoryRows', () => {
  const budget = (category: string): BudgetStatus => ({
    categoryId: 1, category, budget: '100000', carried: '0', spent: '0', remaining: '100000', over: false, near: false,
  })

  it('adds the budgeted categories with nothing spent, after the spent ones', () => {
    const spent = [{ category: 'Hogar', total: '425000' }]
    expect(categoryRows(spent, [budget('Salud'), budget('Hogar'), budget('Ocio')])).toEqual([
      { category: 'Hogar', total: '425000' },
      { category: 'Ocio', total: '0' },
      { category: 'Salud', total: '0' },
    ])
  })
})
