import { describe, expect, it } from 'vitest'
import { page, userEvent } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { YearMonth } from '@/services/contract'
import { formatCLP } from '@/lib/format'
import { YearChart } from './YearChart'

const month = (n: number, over: Partial<YearMonth> = {}): YearMonth => ({
  period: `2026-${String(n).padStart(2, '0')}`,
  ingresos: '0', gastos: '0', ahorro: '0', balance: '0', saldo: '0', alcanza: true, conciliado: false, ...over,
})

const months = Array.from({ length: 12 }, (_, i) => month(i + 1))
months[0] = month(1, { ingresos: '2000000', gastos: '1500000', balance: '500000' })
months[1] = month(2, { ingresos: '2000000', gastos: '2300000', balance: '-300000', alcanza: false })

describe('YearChart', () => {
  it('writes the latest month with movement, and the one pointed at or focused', async () => {
    const opened: string[] = []
    await render(<YearChart months={months} onMonth={(p) => opened.push(p)} />)
    const text = () => document.body.textContent ?? ''
    await expect.poll(text).toContain(`Febrero de 2026: ingresos ${formatCLP('2000000')} · gastos ${formatCLP('2300000')}`)
    await expect.poll(text).toContain('(no alcanzó)')

    const enero = page.getByRole('button', { name: /^Enero de 2026: ingresos/ })
    await userEvent.hover(enero)
    await expect.poll(text).toContain(`Enero de 2026: ingresos ${formatCLP('2000000')} · gastos ${formatCLP('1500000')}`)
    await enero.click()
    expect(opened).toEqual(['2026-01'])
  })
})
