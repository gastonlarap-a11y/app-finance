// Paged reads of SearchExpenses: the backend caps each request at
// SEARCH_PAGE_MAX rows (backend/finance/search.go maxSearchLimit, mirrored in
// the engine), so showing or exporting more takes several requests.
import type { ExpenseFilter, ExpenseHit, ExpenseSearch, ExpenseSearchResult } from '@/services/contract'

export const SEARCH_PAGE_MAX = 200

export type SearchCriteria = Omit<ExpenseFilter, 'limit' | 'offset'>
type Search = (f: ExpenseFilter) => Promise<ExpenseSearchResult>

// fetchSearch returns the first `upTo` matches of criteria (Infinity = every
// one), with the count and sum of all of them. A business error rejects, like
// any failed load (useQuery turns it into the view's error state).
export async function fetchSearch(search: Search, criteria: SearchCriteria, upTo: number): Promise<ExpenseSearch> {
  const items: ExpenseHit[] = []
  for (;;) {
    const limit = Math.min(SEARCH_PAGE_MAX, upTo - items.length)
    const res = await search({ ...criteria, limit, offset: items.length })
    if (res.error || !res.data) throw new Error(res.error?.message ?? 'búsqueda vacía')
    const { count, sum } = res.data // of every match: the same on each page
    items.push(...res.data.items)
    // Stop on a short page (no more rows) or once enough are loaded.
    if (res.data.items.length < limit || items.length >= Math.min(upTo, count)) return { items, count, sum }
  }
}
