import { describe, expect, it } from 'vitest'
import type { InstallmentPlan } from '@/services/contract'
import { byCard, releases } from './plans'

const plan = (over: Partial<InstallmentPlan>): InstallmentPlan => ({
  expenseId: 1, description: 'Compra', merchant: '', category: '', cardId: null, cardName: '', total: 6,
  remainingCount: 1, remaining: '10000', monthly: '10000', lastPeriod: '2027-01', ...over,
})

const tele = plan({ expenseId: 1, description: 'Televisor', cardId: 3, cardName: 'Visa', remaining: '300000', monthly: '50000', lastPeriod: '2027-06' })
const sofa = plan({ expenseId: 2, description: 'Sillón', remaining: '200000', monthly: '100000', lastPeriod: '2027-02' })
const phone = plan({ expenseId: 3, description: 'Celular', cardId: 3, cardName: 'Visa', remaining: '120000', monthly: '40000', lastPeriod: '2027-02' })

describe('releases', () => {
  it('groups the plans by the month after their last cuota, soonest first', () => {
    expect(releases([tele, sofa, phone])).toEqual([
      { from: '2027-03', monthly: '140000', plans: [sofa, phone] },
      { from: '2027-07', monthly: '50000', plans: [tele] },
    ])
  })

  it('crosses the year', () => {
    expect(releases([plan({ lastPeriod: '2026-12' })])[0]?.from).toBe('2027-01')
  })
})

describe('byCard', () => {
  it('adds the plans up per card, the heaviest first, purchases without a card apart', () => {
    expect(byCard([tele, sofa, phone])).toEqual([
      { cardId: 3, cardName: 'Visa', remaining: '420000', monthly: '90000', count: 2 },
      { cardId: null, cardName: '', remaining: '200000', monthly: '100000', count: 1 },
    ])
  })
})
