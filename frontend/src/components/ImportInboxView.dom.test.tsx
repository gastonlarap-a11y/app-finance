import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { ImportItemView } from '@/services/contract'
import { ImportInboxView } from './ImportInboxView'

const item = (over: Partial<ImportItemView>): ImportItemView => ({
  id: 1,
  userId: 1,
  source: 'csv',
  issuer: 'itaú csv',
  date: '2026-09-15',
  description: 'TRANSFERENCIA A MERCADOPAGO',
  amount: '50000',
  currency: 'CLP',
  cardLastDigits: '',
  installmentsTotal: 1,
  hint: '',
  status: 'pendiente',
  reference: '',
  expenseId: null,
  matchedItemId: null,
  createdAt: '',
  kind: 'gasto',
  statementLineId: null,
  installmentNumber: 1,
  installmentAmount: '',
  firstPeriod: '',
  incomeId: null,
  fixedExpenseId: null,
  fixedPeriod: '',
  refundId: null,
  transferId: null,
  transferPeriod: '',
  aiCategory: '',
  cardId: null,
  cardName: '',
  rulePattern: '',
  suggestedMerchant: '',
  suggestedCategory: '',
  suggestedPattern: '',
  duplicateExpenseId: null,
  duplicateDescription: '',
  duplicateDate: '',
  matchedSource: '',
  matchedDate: '',
  suggestedAmountClp: '',
  suggestedFixedId: null,
  suggestedFixedDescription: '',
  suggestedFixedPeriod: '',
  suggestedRefundExpenseId: null,
  suggestedRefundDescription: '',
  suggestedTransferId: null,
  suggestedTransferDescription: '',
  suggestedTransferPeriod: '',
  duplicateItemId: null,
  duplicateItemSource: '',
  duplicateItemStatus: '',
  duplicateItemDescription: '',
  reopenable: false,
  ...over,
})

const state = vi.hoisted(() => ({
  items: [] as ImportItemView[],
  calls: [] as unknown[][],
}))

vi.mock('@/services/finance', () => ({
  KIND_CUOTAS: 'cuotas',
  KIND_UNICO: 'unico',
  FinanceService: {
    ListImportItems: () => Promise.resolve({ data: state.items }),
    ListCards: () => Promise.resolve([]),
    ListCategories: () => Promise.resolve([]),
    ListMerchants: () => Promise.resolve([]),
    ListMerchantRules: () => Promise.resolve([]),
    LinkImportItemToTransfer: (...args: unknown[]) => {
      state.calls.push(['LinkImportItemToTransfer', ...args])
      return Promise.resolve({})
    },
    DiscardImportItem: (...args: unknown[]) => {
      state.calls.push(['DiscardImportItem', ...args])
      return Promise.resolve({})
    },
  },
}))

beforeEach(() => {
  state.items = []
  state.calls = []
})

describe('inbox suggestions for transfers and duplicates', () => {
  it('links a movement to the transfer it looks like', async () => {
    state.items = [item({ suggestedTransferId: 5, suggestedTransferDescription: 'Carga Mercado Pago', suggestedTransferPeriod: '2026-09' })]
    await render(<ImportInboxView tab="bandeja" />)
    await expect.element(page.getByText(/¿Es tu transferencia «Carga Mercado Pago»/)).toBeVisible()
    await page.getByRole('button', { name: 'Sí, es esa transferencia' }).click()
    await expect.poll(() => state.calls).toEqual([['LinkImportItemToTransfer', 1, 5, '2026-09']])
  })

  it('discards a movement already imported from another format', async () => {
    state.items = [
      item({
        id: 7,
        description: 'Compra Panaderia La Espiga',
        duplicateItemId: 3,
        duplicateItemSource: 'pdf_account',
        duplicateItemStatus: 'confirmado',
        duplicateItemDescription: 'COMPRA PANADERIA LA ESPIGA',
      }),
    ]
    await render(<ImportInboxView tab="bandeja" />)
    await expect.element(page.getByText(/ya importaste desde cartola \(«COMPRA PANADERIA LA ESPIGA», confirmado\)/)).toBeVisible()
    await page.getByRole('button', { name: 'Sí, descartar este' }).click()
    await expect.poll(() => state.calls).toEqual([['DiscardImportItem', 7]])
  })

  it('shows the bank code of a statement line but never the Message-ID of an email', async () => {
    state.items = [
      item({ id: 1, description: 'COMPRA SUPERMERCADO', reference: 'OP-12345678' }),
      item({ id: 2, source: 'email', description: 'Compra en farmacia', reference: '<abc123@correo.test>' }),
    ]
    await render(<ImportInboxView tab="bandeja" />)
    await expect.element(page.getByText('OP-12345678')).toBeVisible()
    await expect.element(page.getByText('Compra en farmacia')).toBeVisible()
    await expect.element(page.getByText('<abc123@correo.test>')).not.toBeInTheDocument()
  })

  it("names the AI's category for an email no rule covers", async () => {
    state.items = [item({ id: 3, source: 'email', description: 'Compra en farmacia', suggestedCategory: 'Salud' })]
    await render(<ImportInboxView tab="bandeja" />)
    await expect.element(page.getByText('Categoría sugerida por la IA: Salud')).toBeVisible()
  })

  it('filters a long inbox by text and origin', async () => {
    state.items = [
      ...[1, 2, 3, 4, 5].map((id) => item({ id, description: `COMPRA SUPER ${id}` })),
      item({ id: 6, source: 'email', description: 'Pedido farmacia' }),
    ]
    await render(<ImportInboxView tab="bandeja" />)
    await expect.element(page.getByText('6 de 6 movimientos')).toBeVisible()
    await page.getByRole('searchbox', { name: 'Buscar en la bandeja' }).fill('farmacia')
    await expect.element(page.getByText('1 de 6 movimientos')).toBeVisible()
    await expect.element(page.getByText('COMPRA SUPER 1')).not.toBeInTheDocument()
    await page.getByRole('button', { name: 'Quitar filtros' }).click()
    await page.getByRole('combobox', { name: 'Filtrar por origen' }).selectOptions('csv')
    await expect.element(page.getByText('5 de 6 movimientos')).toBeVisible()
    await expect.element(page.getByText('Pedido farmacia')).not.toBeInTheDocument()
  })

  it('shows no filters for a short inbox', async () => {
    state.items = [item({})]
    await render(<ImportInboxView tab="bandeja" />)
    await expect.element(page.getByText('TRANSFERENCIA A MERCADOPAGO')).toBeVisible()
    expect(document.querySelector('input[type=search]')).toBeNull()
  })
})
