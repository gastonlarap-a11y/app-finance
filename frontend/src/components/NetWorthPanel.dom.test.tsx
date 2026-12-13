import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { NetWorthMonth } from '@/services/contract'
import { formatCLP } from '@/lib/format'
import { NetWorthPanel } from './NetWorthPanel'

const month = (period: string, patrimonio: string, conciliado = false): NetWorthMonth => ({
  period,
  cuentas: '3000000',
  enMetas: '0',
  deudaTarjetas: '200000',
  cuotasPorFacturar: '200000',
  porCobrar: '0',
  patrimonio,
  conciliado,
})

const state = vi.hoisted(() => ({ months: [] as NetWorthMonth[], asked: [] as string[][] }))

vi.mock('@/services/finance', () => ({
  FinanceService: {
    NetWorthHistory: (from: string, to: string) => {
      state.asked.push([from, to])
      return Promise.resolve({ data: state.months })
    },
  },
}))

beforeEach(() => {
  state.months = []
  state.asked = []
})

describe('NetWorthPanel', () => {
  it('shows the last close, the change and every month, reconciled ones marked', async () => {
    state.months = [month('2025-01', '2600000'), month('2025-02', '-150000', true), month('2025-03', '4600000')]
    await render(<NetWorthPanel year={2025} />)
    await expect.element(page.getByRole('heading', { name: 'Patrimonio 2025' })).toBeVisible()
    expect(state.asked).toEqual([['2025-01', '2025-12']])
    const text = () => document.body.textContent ?? ''
    await expect.poll(text).toContain('Al cierre de marzo de 2025')
    await expect.poll(text).toContain('Subió $2.000.000 desde enero de 2025')
    await expect
      .element(page.getByRole('img', { name: 'Patrimonio de enero de 2025 a marzo de 2025: de $2.600.000 a $4.600.000' }))
      .toBeVisible()
    // February is reconciled and negative: marked, and its value shown signed.
    const feb = [...document.querySelectorAll('tbody tr')].find((tr) => tr.textContent?.includes('conciliado con el banco'))
    expect(feb?.textContent).toContain(formatCLP('-150000'))
  })

  it('without accounts it says how to start', async () => {
    await render(<NetWorthPanel year={2025} />)
    await expect.element(page.getByText('Sin cuentas en este año')).toBeVisible()
    await expect.element(page.getByRole('button', { name: 'Agregar una cuenta' })).toBeVisible()
  })

  it('a future year asks nothing', async () => {
    await render(<NetWorthPanel year={2099} />)
    await expect.element(page.getByText('Sin cuentas en este año')).toBeVisible()
    expect(state.asked).toEqual([])
  })

  it('says how much of the accounts follows a savings goal', async () => {
    state.months = [{ ...month('2025-01', '2600000'), enMetas: '500000' }]
    await render(<NetWorthPanel year={2025} />)
    await expect.element(page.getByText(`${formatCLP('500000')} de tus cuentas están en las de tus metas de ahorro.`)).toBeVisible()
    await expect.element(page.getByText(`${formatCLP('500000')} en metas`)).toBeVisible()
  })
})
