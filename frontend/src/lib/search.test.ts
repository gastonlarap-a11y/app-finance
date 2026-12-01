import { describe, expect, it, vi } from 'vitest'
import type { ExpenseFilter, ExpenseHit, ExpenseSearchResult } from '@/services/contract'
import { SEARCH_PAGE_MAX, fetchSearch, type SearchCriteria } from '@/lib/search'

const criteria: SearchCriteria = { text: 'super', category: '', tag: '', cardId: null, fromPeriod: '', toPeriod: '' }

// fakeBackend serves `total` matches, capped per request like search.go.
function fakeBackend(total: number) {
  return vi.fn(async (f: ExpenseFilter): Promise<ExpenseSearchResult> => {
    const limit = Math.min(f.limit > 0 ? f.limit : 50, SEARCH_PAGE_MAX)
    const end = Math.min(total, f.offset + limit)
    // Only expense.id matters here; the cast keeps the fixture small.
    const items = Array.from(
      { length: Math.max(0, end - f.offset) },
      (_, i) => ({ expense: { id: f.offset + i + 1 } }) as unknown as ExpenseHit,
    )
    return Promise.resolve({ data: { items, count: total, sum: '999' } })
  })
}

describe('fetchSearch', () => {
  it('one request when the rows fit in a page', async () => {
    const search = fakeBackend(30)
    const res = await fetchSearch(search, criteria, 50)
    expect(res.items).toHaveLength(30)
    expect(res.count).toBe(30)
    expect(search).toHaveBeenCalledTimes(1)
    expect(search).toHaveBeenCalledWith({ ...criteria, limit: 50, offset: 0 })
  })

  it('pages past the backend cap, without gaps or repeats', async () => {
    const search = fakeBackend(450)
    const res = await fetchSearch(search, criteria, 350)
    expect(res.items.map((h) => h.expense.id)).toEqual(Array.from({ length: 350 }, (_, i) => i + 1))
    expect(search.mock.calls.map(([f]) => [f.offset, f.limit])).toEqual([
      [0, 200],
      [200, 150],
    ])
  })

  it('Infinity loads every match, keeping count and sum of all of them', async () => {
    const search = fakeBackend(401)
    const res = await fetchSearch(search, criteria, Infinity)
    expect(res.items).toHaveLength(401)
    expect(res).toMatchObject({ count: 401, sum: '999' })
    expect(search).toHaveBeenCalledTimes(3)
  })

  it('no matches: one request, empty result', async () => {
    const search = fakeBackend(0)
    const res = await fetchSearch(search, criteria, Infinity)
    expect(res).toEqual({ items: [], count: 0, sum: '999' })
    expect(search).toHaveBeenCalledTimes(1)
  })

  it('a business error rejects with its message', async () => {
    const search = vi.fn(() => Promise.resolve({ error: { code: 'VALIDATION', message: 'el período inicial es posterior al final' } }))
    await expect(fetchSearch(search, criteria, 50)).rejects.toThrow('el período inicial es posterior al final')
  })
})
