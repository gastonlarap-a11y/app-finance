import { describe, expect, it } from 'vitest'
import type { ImportItemView } from '@/services/contract'
import { filterInbox, NO_INBOX_FILTER, sourcesOf } from './inboxFilter'

const item = (id: number, over: Partial<ImportItemView>) =>
  ({ id, source: 'cartola', description: '', suggestedMerchant: '', suggestedCategory: '', cardName: '', reference: '', ...over }) as ImportItemView

const items = [
  item(1, { description: 'COMPRA CAFETERIA CENTRO', suggestedCategory: 'Comida' }),
  item(2, { source: 'email', description: 'Pedido farmacia', suggestedMerchant: 'Farmacia Ñuñoa' }),
  item(3, { source: 'estado', description: 'PAGO AUTOPISTA', cardName: 'Visa', reference: '12345678' }),
]

describe('filterInbox', () => {
  it('keeps everything without a filter', () => {
    expect(filterInbox(items, NO_INBOX_FILTER)).toHaveLength(3)
  })

  it('matches every word, ignoring case and accents, across the item', () => {
    expect(filterInbox(items, { text: 'nunoa farmacia', source: '' }).map((i) => i.id)).toEqual([2])
    expect(filterInbox(items, { text: 'comida', source: '' }).map((i) => i.id)).toEqual([1])
    expect(filterInbox(items, { text: '1234', source: '' }).map((i) => i.id)).toEqual([3])
    expect(filterInbox(items, { text: 'visa cafe', source: '' })).toEqual([])
  })

  it('filters by source', () => {
    expect(filterInbox(items, { text: '', source: 'email' }).map((i) => i.id)).toEqual([2])
  })
})

describe('sourcesOf', () => {
  it('lists each source once', () => {
    expect(sourcesOf([...items, item(4, {})])).toEqual(['cartola', 'email', 'estado'])
  })
})
