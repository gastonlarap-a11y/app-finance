import { describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import { Provider, createStore } from 'jotai'
import { paletteOpenAtom } from '@/atoms/finance'
import { MobileTopBar } from './MobileTopBar'

vi.mock('@/services/finance', () => ({
  FinanceService: { ListImportItems: () => Promise.resolve({ data: [{ id: 1 }, { id: 2 }, { id: 3 }] }) },
}))

describe('MobileTopBar', () => {
  it('keeps «Ir a…» and the inbox one tap away', async () => {
    const store = createStore()
    await render(
      <Provider store={store}>
        <MobileTopBar onOpenMenu={() => {}} />
      </Provider>,
    )
    await expect.element(page.getByRole('link', { name: '3 movimientos por revisar' })).toHaveAttribute('href', '#/importar')
    await page.getByRole('button', { name: 'Ir a…' }).click()
    expect(store.get(paletteOpenAtom)).toBe(true)
  })
})
