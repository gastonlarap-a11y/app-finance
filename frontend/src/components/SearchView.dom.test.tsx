import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { ExpenseFilter, ExpenseHit, ExportTable } from '@/services/contract'
import { SearchView } from './SearchView'

const TOTAL = 260

function hit(id: number): ExpenseHit {
  return {
    expense: {
      id,
      userId: 1,
      date: '2026-11-15T00:00:00Z',
      description: `Compra ${id}`,
      category: 'Comida',
      merchant: '',
      bankDescription: '',
      note: '',
      currency: 'CLP',
      originalAmount: '',
      fxRate: '',
      cardId: null,
      accountId: null,
      kind: 'unico',
      installmentAmount: '1000',
      installmentsTotal: 1,
      createdAt: '',
    },
    cardName: '',
    firstPeriod: '2026-11',
    lastPeriod: '2026-11',
    total: '1000',
    paidCount: 0,
    tags: [],
    references: [],
    splits: [],
  }
}

const state = vi.hoisted(() => ({ requests: [] as ExpenseFilter[], exported: [] as ExportTable[], deleted: [] as number[] }))

vi.mock('@/services/finance', () => ({
  KIND_UNICO: 'unico',
  FinanceService: {
    ListCategories: () => Promise.resolve([]),
    ListCards: () => Promise.resolve([]),
    ListTags: () => Promise.resolve([]),
    ListMerchants: () => Promise.resolve([]),
    GetExpenseSplits: () => Promise.resolve({ data: [] }),
    DeleteExpense: (id: number) => {
      state.deleted.push(id)
      return Promise.resolve({})
    },
    // Capped at 200 rows per request, like search.go.
    SearchExpenses: (f: ExpenseFilter) => {
      state.requests.push(f)
      const limit = Math.min(f.limit, 200)
      const items = Array.from({ length: Math.max(0, Math.min(TOTAL, f.offset + limit) - f.offset) }, (_, i) => hit(f.offset + i + 1))
      return Promise.resolve({ data: { items, count: TOTAL, sum: String(TOTAL * 1000) } })
    },
  },
}))

vi.mock('@/services/reports', () => ({
  saveTable: (table: ExportTable) => {
    state.exported.push(table)
    return Promise.resolve({ status: 'saved', where: 'busqueda.csv' })
  },
}))

beforeEach(() => {
  state.requests = []
  state.deleted = []
  state.exported = []
})

describe('SearchView', () => {
  it('«Cargar más» goes past the 200-row cap of a single request', async () => {
    await render(<SearchView />)
    await expect.element(page.getByText(`Mostrando 50 de ${TOTAL}`)).toBeVisible()
    for (let shown = 100; shown <= 250; shown += 50) {
      await page.getByRole('button', { name: 'Cargar más' }).click()
      await expect.element(page.getByText(`Mostrando ${shown} de ${TOTAL}`)).toBeVisible()
    }
    await page.getByRole('button', { name: 'Cargar más' }).click()
    // All 260 on screen: the footer goes away.
    await expect.element(page.getByText(/^Mostrando/)).not.toBeInTheDocument()
    await expect.element(page.getByText(`Compra ${TOTAL}`, { exact: true })).toBeVisible()
    expect(state.requests.every((f) => f.limit <= 200)).toBe(true)
  })

  it('exports every match, not only the rows on screen', async () => {
    await render(<SearchView />)
    await expect.element(page.getByText(`Mostrando 50 de ${TOTAL}`)).toBeVisible()
    await page.getByRole('button', { name: /CSV|Excel/ }).click()
    await vi.waitFor(() => expect(state.exported).toHaveLength(1))
    expect(state.exported[0]?.rows).toHaveLength(TOTAL)
  })

  it('edits or deletes a match from its row', async () => {
    await render(<SearchView />)
    await page.getByRole('button', { name: 'Acciones de Compra 1', exact: true }).click()
    await page.getByRole('menuitem', { name: 'Editar' }).click()
    await expect.element(page.getByRole('dialog', { name: 'Editar gasto' })).toBeVisible()
    await page.getByRole('button', { name: 'Cancelar' }).click()

    await page.getByRole('button', { name: 'Acciones de Compra 2', exact: true }).click()
    await page.getByRole('menuitem', { name: 'Eliminar' }).click()
    await page.getByRole('dialog', { name: 'Eliminar gasto' }).getByRole('button', { name: 'Eliminar' }).click()
    await expect.poll(() => state.deleted).toEqual([2])
  })
})
