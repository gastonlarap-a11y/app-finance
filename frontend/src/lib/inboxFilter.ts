import type { ImportItemView } from '@/services/contract'
import { fold } from './monthFilters'

export interface InboxFilter {
  text: string // every word must appear (case and accents ignored)
  source: string // ImportSource; '' = any
}

export const NO_INBOX_FILTER: InboxFilter = { text: '', source: '' }

// Fewer items than this need no filters: they all fit on screen.
export const INBOX_FILTER_FROM = 6

// filterInbox keeps the items matching f: the words against the bank's
// descriptor, the suggested merchant and category, the card and the code.
export function filterInbox(items: readonly ImportItemView[], f: InboxFilter): ImportItemView[] {
  const words = fold(f.text).split(/\s+/).filter(Boolean)
  return items.filter((it) => {
    if (f.source !== '' && it.source !== f.source) return false
    if (words.length === 0) return true
    const hay = fold([it.description, it.suggestedMerchant, it.suggestedCategory, it.cardName, it.reference].join(' '))
    return words.every((w) => hay.includes(w))
  })
}

// sourcesOf lists the sources present, in first-seen order.
export function sourcesOf(items: readonly ImportItemView[]): string[] {
  return [...new Set(items.map((it) => it.source))]
}
