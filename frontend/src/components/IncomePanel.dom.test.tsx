import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page, userEvent } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { Account, BaseSalary, PeriodSalary } from '@/services/contract'
import { currentPeriod } from '@/lib/format'
import { IncomePanel } from './IncomePanel'

const state = vi.hoisted(() => ({
  salary: null as PeriodSalary | null,
  base: null as BaseSalary | null,
  accounts: [] as Account[],
  calls: [] as unknown[][],
}))

vi.mock('@/services/finance', () => ({
  FinanceService: {
    GetSalary: () => Promise.resolve({ data: state.salary }),
    GetBaseSalary: () => Promise.resolve(state.base ? { data: state.base } : {}),
    ListIncomes: () => Promise.resolve([]),
    ListAccounts: () => Promise.resolve({ data: { accounts: state.accounts, unassignedIngresos: '0', unassignedGastos: '0', cards: [] } }),
    CreateIncome: (...args: unknown[]) => {
      state.calls.push(['CreateIncome', ...args])
      return Promise.resolve({ data: { id: 41 } })
    },
    SetIncomeAccount: (...args: unknown[]) => {
      state.calls.push(['SetIncomeAccount', ...args])
      return Promise.resolve({})
    },
    SetSalary: (...args: unknown[]) => {
      state.calls.push(['SetSalary', ...args])
      return Promise.resolve({})
    },
    SetBaseSalary: (...args: unknown[]) => {
      state.calls.push(['SetBaseSalary', ...args])
      return Promise.resolve({})
    },
  },
}))

beforeEach(() => {
  state.salary = null
  state.base = null
  state.accounts = []
  state.calls = []
})

describe('recurring salary in the Ingresos panel', () => {
  it('shows the expected base salary and confirms it', async () => {
    const period = currentPeriod()
    state.salary = { userId: 1, period, amount: '2300000', expected: true }
    state.base = { effectiveFrom: '2026-09', amount: '2300000' }
    await render(<IncomePanel />)
    await expect.element(page.getByText('Esperado')).toBeVisible()
    await expect.element(page.getByText(/se repite cada mes/)).toBeVisible()
    await page.getByRole('button', { name: 'Confirmar' }).click()
    await expect.poll(() => state.calls).toEqual([['SetSalary', period, '2300000']])
  })

  it('offers to repeat a confirmed salary every month', async () => {
    const period = currentPeriod()
    state.salary = { userId: 1, period, amount: '2300000', expected: false }
    await render(<IncomePanel />)
    await expect.element(page.getByText(/Sin sueldo base/)).toBeVisible()
    await page.getByRole('button', { name: 'Repetir este sueldo cada mes' }).click()
    await expect.poll(() => state.calls).toEqual([['SetBaseSalary', period, '2300000']])
  })

  it('puts a new extra income in the account chosen before adding it', async () => {
    const period = currentPeriod()
    state.salary = { userId: 1, period, amount: '0', expected: false }
    state.accounts = [
      { id: 5, userId: 1, name: 'Cuenta vista', kind: 'vista', openingBalance: '0', openingPeriod: period, receivesSalary: false, createdAt: '' },
    ]
    await render(<IncomePanel />)
    await page.getByRole('combobox', { name: 'Cuenta del ingreso extra' }).selectOptions('5')
    await userEvent.fill(page.getByRole('textbox', { name: 'Descripción del ingreso extra' }), 'Bono')
    await userEvent.fill(page.getByRole('textbox', { name: 'Monto del ingreso extra' }), '100000')
    await page.getByRole('button', { name: 'Agregar ingreso extra' }).click()
    await expect.poll(() => state.calls).toEqual([
      ['CreateIncome', period, 'Bono', '100000'],
      ['SetIncomeAccount', 41, 5],
    ])
  })
})
