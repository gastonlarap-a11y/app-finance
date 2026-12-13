import { describe, expect, it } from 'vitest'
import { page, userEvent } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { CashFlowMonth } from '@/services/contract'
import { formatCLP } from '@/lib/format'
import { ForecastChart } from './ForecastChart'

const month = (period: string, saldoEstimado: string, saldoProyectado: string): CashFlowMonth => ({
  period, cuotas: '0', fijos: '0', comprometido: '0', ahorro: '0', ingresos: '0', ingresoEstimado: false, libre: '0',
  saldoProyectado, gastoVariable: '0', porCobrar: '0', saldoEstimado,
})

describe('ForecastChart', () => {
  it('writes the last month, the one pointed at, and says when it goes below zero', async () => {
    const opened: string[] = []
    const months = [month('2027-01', '300000', '500000'), month('2027-02', '-120000', '200000'), month('2027-03', '50000', '400000')]
    await render(<ForecastChart months={months} onMonth={(p) => opened.push(p)} />)
    const text = () => document.body.textContent ?? ''
    await expect.poll(text).toContain(`Marzo de 2027: saldo estimado ${formatCLP('50000')}`)

    const feb = page.getByRole('button', { name: /^Febrero de 2027: saldo estimado/ })
    await userEvent.hover(feb)
    await expect.poll(text).toContain(`Febrero de 2027: saldo estimado ${formatCLP('-120000')}`)
    await expect.poll(text).toContain('(bajo cero)')
    await feb.click()
    expect(opened).toEqual(['2027-02'])
  })

  it('draws nothing for a single month', async () => {
    await render(<ForecastChart months={[month('2027-01', '1', '1')]} onMonth={() => {}} />)
    expect(document.querySelector('svg')).toBeNull()
  })
})
