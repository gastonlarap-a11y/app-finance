import { describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { CashFlow, CashFlowMonth } from '@/services/contract'
import { formatCLP } from '@/lib/format'
import { ForecastView } from './ForecastView'

const month = (period: string, over: Partial<CashFlowMonth>): CashFlowMonth => ({
  period, cuotas: '100000', fijos: '0', comprometido: '100000', ahorro: '0', ingresos: '2000000',
  ingresoEstimado: false, libre: '1900000', saldoProyectado: '1900000', gastoVariable: '0', porCobrar: '0',
  saldoEstimado: '1900000', ...over,
})

const cash: CashFlow = {
  months: [
    month('2026-10', { gastoVariable: '70000', porCobrar: '50000', saldoEstimado: '1880000' }),
    month('2026-11', { saldoProyectado: '3800000', gastoVariable: '100000', saldoEstimado: '3680000' }),
  ],
  variable: { average: '100000', from: '2026-07', to: '2026-09', months: 3 },
  porCobrar: '50000',
  porCobrarEn: '2026-10',
}

vi.mock('@/services/finance', () => ({
  FinanceService: {
    CashFlowForecast: () => Promise.resolve({ data: cash }),
    ActiveInstallmentPlans: () => Promise.resolve({ data: { plans: [], months: [], remaining: '0' } }),
    ListCards: () => Promise.resolve([]),
  },
}))

describe('ForecastView', () => {
  it('shows the estimated balance and the assumptions behind it', async () => {
    await render(<ForecastView />)
    await expect.element(page.getByText('Supuestos del saldo estimado')).toBeVisible()
    const text = () => document.body.textContent ?? ''
    await expect.poll(text).toContain(`Gasto variable: ${formatCLP('100000')} al mes`)
    await expect.poll(text).toContain('de julio de 2026 a septiembre de 2026')
    await expect.poll(text).toContain(`Lo que te deben (${formatCLP('50000')}) se cuenta en octubre de 2026`)
    await expect.poll(text).toContain('Saldo estimado a Noviembre de 2026')
    await expect.poll(text).toContain(formatCLP('3680000'))
    const headers = [...document.querySelectorAll('thead th')].map((th) => th.textContent?.trim())
    expect(headers).toEqual(expect.arrayContaining(['Variable (est.)', 'Saldo est.']))
  })
})
