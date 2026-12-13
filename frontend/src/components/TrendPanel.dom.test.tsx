import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { SpendingTrend } from '@/services/contract'
import { TrendPanel } from './TrendPanel'

const state = vi.hoisted(() => ({ asked: [] as number[] }))

const trend = (months: number): SpendingTrend => ({
  months: Array.from({ length: months }, (_, i) => ({ period: `2026-${String(i + 1).padStart(2, '0')}`, gastos: '100000' })),
  current: '100000',
  previous: '100000',
  average: '100000',
  categories: Array.from({ length: 8 }, (_, i) => ({ category: `Categoría ${i + 1}`, current: '10000', previous: '10000', average: '10000' })),
})

vi.mock('@/services/finance', () => ({
  FinanceService: {
    ListCategories: () => Promise.resolve([]),
    SpendingTrend: (_period: string, months: number) => {
      state.asked.push(months)
      return Promise.resolve({ data: trend(months) })
    },
  },
}))

beforeEach(() => {
  state.asked = []
})

describe('TrendPanel', () => {
  it('looks back over the months picked', async () => {
    await render(<TrendPanel period="2026-12" />)
    await expect.element(page.getByRole('radio', { name: '6 meses' })).toBeChecked()
    await page.getByRole('radio', { name: '12 meses' }).click()
    await expect.poll(() => state.asked).toEqual([6, 12])
  })

  it('lists the top categories, and all of them on demand', async () => {
    await render(<TrendPanel period="2026-12" />)
    await expect.element(page.getByText('Categoría 6')).toBeVisible()
    expect(document.body.textContent).not.toContain('Categoría 7')
    await page.getByRole('button', { name: 'Ver todas (8)' }).click()
    await expect.element(page.getByText('Categoría 8')).toBeVisible()
  })
})
