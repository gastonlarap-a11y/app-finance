import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import { StatementImport } from './StatementImport'

const state = vi.hoisted(() => ({ staged: 0 }))

// Every PDF reads as a cartola with one movement; one named «roto» is not a statement.
vi.mock('@/lib/statements/pdfText', () => ({
  extractRuns: (data: ArrayBuffer) => Promise.resolve(new TextDecoder().decode(data)),
}))
vi.mock('@/lib/statements/detect', () => ({
  parseStatement: (text: string) => {
    if (text.includes('roto')) throw new Error('No reconozco este documento.')
    return { kind: 'batch', format: 'Cartola de prueba', batch: { source: 'x', items: [] }, notes: [], warnings: [] }
  },
}))
vi.mock('@/lib/statements/formats', () => ({ pdfFormatsSummary: () => 'formatos de prueba' }))
vi.mock('@/services/finance', () => ({
  FinanceService: {
    StageImport: () => {
      state.staged++
      return Promise.resolve({ data: { added: 1, duplicates: 0, reconciled: 0 } })
    },
  },
}))

const pdf = (name: string, body = 'cartola') => new File([body], name, { type: 'application/pdf' })

beforeEach(() => {
  state.staged = 0
})

describe('StatementImport', () => {
  it('imports several dropped files and reports each one', async () => {
    const onImported = vi.fn()
    const screen = await render(<StatementImport onImported={onImported} />)
    const zone = screen.container.querySelector('.border-dashed')!
    const files = new DataTransfer()
    files.items.add(pdf('enero.pdf'))
    files.items.add(pdf('febrero.pdf'))
    files.items.add(pdf('roto.pdf', 'roto'))
    zone.dispatchEvent(new DragEvent('drop', { dataTransfer: files, bubbles: true, cancelable: true }))

    await expect.poll(() => state.staged).toBe(2)
    await expect.element(page.getByText('No reconozco este documento.')).toBeVisible()
    await expect.element(page.getByRole('button', { name: 'Cerrar el resultado de enero.pdf' })).toBeVisible()
    await expect.element(page.getByRole('button', { name: 'Cerrar el resultado de febrero.pdf' })).toBeVisible()
    expect(onImported).toHaveBeenCalledTimes(1)
  })

  it('lets the picker choose several files', async () => {
    const screen = await render(<StatementImport onImported={() => {}} />)
    expect(screen.container.querySelector('input[type=file]')?.hasAttribute('multiple')).toBe(true)
  })
})
