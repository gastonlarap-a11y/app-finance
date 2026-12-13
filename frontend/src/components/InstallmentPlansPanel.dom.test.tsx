import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { InstallmentPlan, InstallmentPlans } from '@/services/contract'
import { formatCLP } from '@/lib/format'
import { InstallmentPlansPanel } from './InstallmentPlansPanel'

const plan = (over: Partial<InstallmentPlan>): InstallmentPlan => ({
  expenseId: 1, description: 'Compra', merchant: '', category: '', cardId: null, cardName: '', total: 6,
  remainingCount: 1, remaining: '10000', monthly: '10000', lastPeriod: '2027-01', ...over,
})

const state = vi.hoisted(() => ({ data: null as InstallmentPlans | null, asked: [] as string[] }))

vi.mock('@/services/finance', () => ({
  FinanceService: {
    ActiveInstallmentPlans: (period: string) => {
      state.asked.push(period)
      return Promise.resolve({ data: state.data })
    },
    ListCards: () => Promise.resolve([]),
  },
}))

beforeEach(() => {
  state.asked = []
})

describe('InstallmentPlansPanel', () => {
  it('says what is left, when each card frees up and what each one carries', async () => {
    state.data = {
      plans: [
        plan({ expenseId: 2, description: 'Sillón', remainingCount: 2, total: 3, remaining: '200000', monthly: '100000', lastPeriod: '2027-01' }),
        plan({ expenseId: 1, description: 'Televisor', cardId: 3, cardName: 'Visa', remainingCount: 6, total: 12, remaining: '300000', monthly: '50000', lastPeriod: '2027-06' }),
      ],
      months: [
        { period: '2026-12', amount: '150000' },
        { period: '2027-01', amount: '150000' },
        { period: '2027-02', amount: '50000' },
        { period: '2027-03', amount: '50000' },
        { period: '2027-04', amount: '50000' },
        { period: '2027-05', amount: '50000' },
        { period: '2027-06', amount: '50000' },
      ],
      remaining: '500000',
    }
    await render(<InstallmentPlansPanel period="2026-12" />)
    const text = () => document.body.textContent ?? ''
    // The selected month counts: plans billing after the month before.
    await expect.poll(() => state.asked).toEqual(['2026-11'])
    await expect.poll(text).toContain(`te quedan ${formatCLP('500000')} en cuotas de 2 compras; ese mes pagas ${formatCLP('150000')}`)
    await expect.poll(text).toContain(`Desde febrero de 2027−${formatCLP('100000')} al mes`)
    await expect.poll(text).toContain(`Terminan: Sillón · quedas en ${formatCLP('50000')} al mes`)
    await expect.poll(text).toContain('Terminan: Televisor · sin cuotas desde ahí')
    await expect.element(page.getByText('Sin tarjeta')).toBeVisible()
    await expect.element(page.getByRole('cell', { name: '6 de 12' })).toBeVisible()
  })

  it('says so when nothing is left to pay', async () => {
    state.data = { plans: [], months: [], remaining: '0' }
    await render(<InstallmentPlansPanel period="2026-12" />)
    await expect.element(page.getByText('Sin compras en cuotas')).toBeVisible()
  })
})
