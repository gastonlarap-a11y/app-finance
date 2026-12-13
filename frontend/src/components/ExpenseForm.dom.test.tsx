import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page, userEvent } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { Card } from '@/services/contract'
import { ExpenseForm } from './ExpenseForm'

const state = vi.hoisted(() => ({ calls: [] as Array<[string, ...unknown[]]> }))

vi.mock('@/services/finance', () => ({
  KIND_CUOTAS: 'cuotas',
  KIND_UNICO: 'unico',
  FinanceService: {
    ListTags: () => Promise.resolve([]),
    LatestFxRate: () => Promise.resolve({ data: '' }),
    ListAccounts: () => Promise.resolve({ data: { accounts: [], unassignedIngresos: '0', unassignedGastos: '0', cards: [] } }),
    ListCategories: () => Promise.resolve([]),
    ListMerchants: () => Promise.resolve([]),
    CreateExpense: (...args: unknown[]) => {
      state.calls.push(['CreateExpense', ...args])
      return Promise.resolve({ data: { id: 7 } })
    },
    DeferExpense: (...args: unknown[]) => {
      state.calls.push(['DeferExpense', ...args])
      return Promise.resolve({})
    },
    UpdateExpense: (...args: unknown[]) => {
      state.calls.push(['UpdateExpense', ...args])
      return Promise.resolve({ data: { id: args[0] } })
    },
    SetExpenseNote: (...args: unknown[]) => {
      state.calls.push(['SetExpenseNote', ...args])
      return Promise.resolve({})
    },
    SetExpenseSplits: (...args: unknown[]) => {
      state.calls.push(['SetExpenseSplits', ...args])
      return Promise.resolve({})
    },
  },
}))

const visa: Card = {
  id: 3,
  userId: 1,
  name: 'Visa',
  creditLimit: '1000000',
  billingDay: 24,
  lastDigits: '',
  paymentDay: null,
  accountId: null,
  color: '',
  createdAt: '',
  deletedAt: null,
}

// «Más opciones» folds the secondary fields away.
const openMore = () => page.getByText('Más opciones').click()

beforeEach(() => {
  state.calls = []
  localStorage.clear()
})

describe('ExpenseForm', () => {
  it('saves a purchase whose first cuota the bank postponed, then moves its plan', async () => {
    await render(
      <ExpenseForm cards={[visa]} categories={[]} merchants={[]} target={{ mode: 'create' }} onClose={() => {}} onSaved={() => {}} />,
    )
    await userEvent.fill(page.getByRole('textbox', { name: 'Descripción' }), 'Refrigerador')
    await userEvent.fill(page.getByRole('textbox', { name: /Monto por cuota/ }), '50000')
    await page.getByRole('combobox', { name: 'Tarjeta' }).selectOptions('3')
    await userEvent.fill(page.getByLabelText('Fecha de compra'), '2030-01-26')
    // Bought after the 24th cutoff: billed in February.
    await expect.element(page.getByText(/Primera cuota en:/)).toHaveTextContent('Primera cuota en: Febrero de 2030')

    await openMore()
    await page.getByRole('checkbox', { name: 'El banco posterga la primera cuota' }).click()
    const first = page.getByLabelText('Primera cuota en')
    await expect.element(first).toHaveValue('2030-03')
    await userEvent.fill(first, '2030-05')
    await page.getByRole('button', { name: 'Agregar' }).click()

    await expect.poll(() => state.calls.map((c) => c[0])).toEqual(['CreateExpense', 'DeferExpense'])
    expect(state.calls[1]).toEqual(['DeferExpense', 7, '2030-05'])
  })

  it('does not move the plan when the postponement is left unchecked', async () => {
    await render(
      <ExpenseForm cards={[visa]} categories={[]} merchants={[]} target={{ mode: 'create' }} onClose={() => {}} onSaved={() => {}} />,
    )
    await userEvent.fill(page.getByRole('textbox', { name: 'Descripción' }), 'Notebook')
    await userEvent.fill(page.getByRole('textbox', { name: /Monto por cuota/ }), '100000')
    await page.getByRole('button', { name: 'Agregar' }).click()
    await expect.poll(() => state.calls.map((c) => c[0])).toEqual(['CreateExpense'])
  })

  it('saves a note with the new expense', async () => {
    await render(
      <ExpenseForm cards={[visa]} categories={[]} merchants={[]} target={{ mode: 'create' }} onClose={() => {}} onSaved={() => {}} />,
    )
    await userEvent.fill(page.getByRole('textbox', { name: 'Descripción' }), 'Perfume')
    await userEvent.fill(page.getByRole('textbox', { name: /Monto por cuota/ }), '45000')
    await openMore()
    await userEvent.fill(page.getByRole('textbox', { name: 'Nota (opcional)' }), 'Regalo de cumpleaños')
    await expect.element(page.getByText('20 de 500 caracteres. Se puede buscar.')).toBeVisible()
    await page.getByRole('button', { name: 'Agregar' }).click()
    await expect.poll(() => state.calls.map((c) => c[0])).toEqual(['CreateExpense', 'SetExpenseNote'])
    expect(state.calls[1]).toEqual(['SetExpenseNote', 7, 'Regalo de cumpleaños'])
  })

  it('an edit that leaves the note alone does not resend it', async () => {
    const expense = {
      id: 12, userId: 1, date: '2030-01-10T00:00:00Z', description: 'Perfume', category: '', merchant: '', bankDescription: '',
      note: 'Regalo de cumpleaños', currency: 'CLP', originalAmount: '', fxRate: '', cardId: null, accountId: null,
      kind: 'unico', installmentAmount: '45000', installmentsTotal: 1, createdAt: '',
    }
    await render(
      <ExpenseForm
        cards={[visa]}
        categories={[]}
        merchants={[]}
        target={{ mode: 'edit', expense, tags: [], splits: [] }}
        onClose={() => {}}
        onSaved={() => {}}
      />,
    )
    await expect.element(page.getByRole('textbox', { name: 'Nota (opcional)' })).toHaveValue('Regalo de cumpleaños')
    await userEvent.fill(page.getByRole('textbox', { name: 'Descripción' }), 'Perfume Natura')
    await page.getByRole('button', { name: 'Guardar' }).click()
    await expect.poll(() => state.calls.map((c) => c[0])).toEqual(['UpdateExpense'])
  })
})

describe('ExpenseForm: dividir entre categorías', () => {
  const categories = ['Comida', 'Farmacia', 'Hogar']

  async function newPurchase(amount: string) {
    await render(
      <ExpenseForm cards={[]} categories={categories} merchants={[]} target={{ mode: 'create' }} onClose={() => {}} onSaved={() => {}} />,
    )
    await userEvent.fill(page.getByRole('textbox', { name: 'Descripción' }), 'Supermercado')
    await page.getByRole('combobox', { name: 'Tipo' }).selectOptions('unico')
    await userEvent.fill(page.getByRole('textbox', { name: /Monto total/ }), amount)
    await page.getByRole('combobox', { name: 'Categoría', exact: true }).selectOptions('Comida')
    await openMore()
    await page.getByRole('checkbox', { name: 'Dividir entre categorías' }).click()
  }

  it('saves the parts after the expense, which takes the largest part’s category', async () => {
    await newPurchase('10000')
    // Starts from the whole purchase in its category plus an empty part.
    await expect.element(page.getByRole('combobox', { name: 'Categoría de la parte 1' })).toHaveValue('Comida')
    await expect.element(page.getByRole('textbox', { name: 'Monto de la parte 1' })).toHaveValue('10.000')
    await page.getByRole('combobox', { name: 'Categoría de la parte 2' }).selectOptions('Farmacia')
    // Splitting a piece off: the first part keeps what is left.
    await userEvent.fill(page.getByRole('textbox', { name: 'Monto de la parte 2' }), '4000')
    await expect.element(page.getByRole('textbox', { name: 'Monto de la parte 1' })).toHaveValue('6.000')
    await expect.element(page.getByText(/^Las partes suman el total/)).toBeVisible()
    await page.getByRole('button', { name: 'Agregar', exact: true }).click()

    await expect.poll(() => state.calls.map((c) => c[0])).toEqual(['CreateExpense', 'SetExpenseSplits'])
    expect(state.calls[0]?.[3]).toBe('Comida')
    expect(state.calls[1]).toEqual([
      'SetExpenseSplits',
      7,
      [
        { category: 'Comida', amount: '6000' },
        { category: 'Farmacia', amount: '4000' },
      ],
    ])
  })

  it('does not save anything while the parts do not add up', async () => {
    await newPurchase('10000')
    // Typing the first part's amount makes it the user's: it no longer absorbs.
    await userEvent.fill(page.getByRole('textbox', { name: 'Monto de la parte 1' }), '7000')
    await page.getByRole('combobox', { name: 'Categoría de la parte 2' }).selectOptions('Farmacia')
    await userEvent.fill(page.getByRole('textbox', { name: 'Monto de la parte 2' }), '4000')
    await expect.element(page.getByText(/^Sobra \$1\.000/)).toBeVisible()
    await page.getByRole('button', { name: 'Agregar', exact: true }).click()
    await expect.element(page.getByRole('alert')).toHaveTextContent('Las partes suman $11.000 y el gasto es de $10.000.')
    expect(state.calls).toEqual([])
  })

  it('an edit leaves an untouched split alone, and unticking it undoes the split', async () => {
    // The bank merge left the purchase at 10.200 after it was split 6.000 / 4.000.
    const expense = {
      id: 21, userId: 1, date: '2030-01-10T00:00:00Z', description: 'Supermercado', category: 'Comida', merchant: '',
      bankDescription: '', note: '', currency: 'CLP', originalAmount: '', fxRate: '', cardId: null, accountId: null,
      kind: 'unico', installmentAmount: '10200', installmentsTotal: 1, createdAt: '',
    }
    const splits = [
      { category: 'Comida', amount: '6000' },
      { category: 'Farmacia', amount: '4000' },
    ]
    const { unmount } = await render(
      <ExpenseForm cards={[]} categories={categories} merchants={[]} target={{ mode: 'edit', expense, tags: [], splits }} onClose={() => {}} onSaved={() => {}} />,
    )
    // Shown scaled to the current total, so they still add up.
    await expect.element(page.getByRole('textbox', { name: 'Monto de la parte 1' })).toHaveValue('6.120')
    await expect.element(page.getByRole('textbox', { name: 'Monto de la parte 2' })).toHaveValue('4.080')
    await expect.element(page.getByRole('combobox', { name: 'Categoría', exact: true })).toBeDisabled()
    await userEvent.fill(page.getByRole('textbox', { name: 'Descripción' }), 'Supermercado Líder')
    await page.getByRole('button', { name: 'Guardar' }).click()
    await expect.poll(() => state.calls.map((c) => c[0])).toEqual(['UpdateExpense'])
    await unmount()

    state.calls = []
    await render(
      <ExpenseForm cards={[]} categories={categories} merchants={[]} target={{ mode: 'edit', expense, tags: [], splits }} onClose={() => {}} onSaved={() => {}} />,
    )
    await page.getByRole('checkbox', { name: 'Dividir entre categorías' }).click()
    await page.getByRole('button', { name: 'Guardar' }).click()
    await expect.poll(() => state.calls.map((c) => c[0])).toEqual(['UpdateExpense', 'SetExpenseSplits'])
    expect(state.calls[1]).toEqual(['SetExpenseSplits', 21, []])
  })
})

describe('ExpenseForm: what a new expense starts from', () => {
  const create = () =>
    render(<ExpenseForm cards={[]} categories={[]} merchants={[]} target={{ mode: 'create' }} onClose={() => {}} onSaved={() => {}} />)

  it('starts the next expense with the payment kind of the last one', async () => {
    const first = await create()
    await expect.element(page.getByRole('combobox', { name: 'Tipo' })).toHaveValue('cuotas')
    await userEvent.fill(page.getByRole('textbox', { name: 'Descripción' }), 'Café')
    await page.getByRole('combobox', { name: 'Tipo' }).selectOptions('unico')
    await userEvent.fill(page.getByRole('textbox', { name: /Monto total/ }), '3500')
    await page.getByRole('button', { name: 'Agregar' }).click()
    await expect.poll(() => state.calls.map((c) => c[0])).toEqual(['CreateExpense'])
    await first.unmount()

    await create()
    await expect.element(page.getByRole('combobox', { name: 'Tipo' })).toHaveValue('unico')
  })

  it('folds the secondary fields, and its summary names what is set', async () => {
    await create()
    await expect.element(page.getByRole('textbox', { name: 'Descripción' })).toBeVisible()
    expect(document.querySelector('details')?.open).toBe(false)
    await openMore()
    await userEvent.fill(page.getByRole('textbox', { name: 'Nota (opcional)' }), 'Regalo')
    await expect.element(page.getByText('· nota')).toBeVisible()
  })
})
