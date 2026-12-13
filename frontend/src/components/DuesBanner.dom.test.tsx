import { describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { Due } from '@/services/contract'
import { DuesBanner } from './DuesBanner'

const due: Due = {
  kind: 'tarjeta', refId: 3, label: 'Tarjeta de prueba', period: '2026-11', dueDate: '2026-12-05', amount: '120000', overdue: false,
}

vi.mock('@/services/finance', () => ({
  FinanceService: { UpcomingDues: () => Promise.resolve({ data: [due] }) },
}))

describe('DuesBanner', () => {
  it('links each due to the month it bills', async () => {
    await render(<DuesBanner />)
    const link = page.getByRole('link', { name: 'Tarjeta de prueba' })
    await expect.element(link).toBeVisible()
    await expect.element(link).toHaveAttribute('href', '#/resumen?mes=2026-11')
  })
})
