import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { RecurringSuggestion } from '@/services/contract'
import { recurringDismissKey } from '@/lib/recurring'
import { RecurringSuggestions } from './RecurringSuggestions'

const netflix: RecurringSuggestion = {
  description: 'Netflix',
  merchant: 'Netflix',
  category: 'Entretención',
  cardId: null,
  amount: '9990',
  periods: ['2026-09', '2026-10', '2026-11'],
  nextPeriod: '2026-12',
}
const gym: RecurringSuggestion = { ...netflix, description: 'Gimnasio', merchant: 'SmartFit', amount: '19990' }

const state = vi.hoisted(() => ({ activeId: 1 }))

vi.mock('@/services/finance', () => ({
  FinanceService: {
    DetectRecurring: () => Promise.resolve({ data: [netflix, gym] }),
  },
}))

vi.mock('@/services/users', () => ({
  UsersService: {
    ActiveUser: () => Promise.resolve({ data: { id: state.activeId, name: 'Perfil', createdAt: '' } }),
    ListUsers: () => Promise.resolve([]),
  },
}))

beforeEach(() => {
  state.activeId = 1
  localStorage.removeItem(recurringDismissKey(1))
  localStorage.removeItem(recurringDismissKey(2))
})

describe('RecurringSuggestions', () => {
  const item = (name: string) => page.getByRole('listitem').filter({ hasText: name })

  it('«Ignorar» survives a new launch (remount)', async () => {
    const first = await render(<RecurringSuggestions period="2026-12" />)
    await item('Netflix').getByRole('button', { name: 'Ignorar' }).click()
    await expect.element(item('Netflix')).not.toBeInTheDocument()
    await first.unmount()

    await render(<RecurringSuggestions period="2026-12" />)
    await expect.element(item('Gimnasio')).toBeVisible()
    await expect.element(item('Netflix')).not.toBeInTheDocument()
  })

  it('is remembered per profile', async () => {
    localStorage.setItem(recurringDismissKey(1), JSON.stringify(['Netflix|Netflix']))
    state.activeId = 2
    await render(<RecurringSuggestions period="2026-12" />)
    await expect.element(item('Netflix')).toBeVisible()
  })

  it('a corrupt stored value dismisses nothing', async () => {
    localStorage.setItem(recurringDismissKey(1), '{not json')
    await render(<RecurringSuggestions period="2026-12" />)
    await expect.element(item('Netflix')).toBeVisible()
  })
})
