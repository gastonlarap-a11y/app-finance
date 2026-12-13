import type { BudgetStatus, CategoryTotal, Movimiento } from '@/services/contract'
import { sum } from './money'

// The filters of Resumen's movements table. '' means "any" in every field.
export interface MovFilter {
  category: string
  cardId: number | ''
  status: '' | 'pendiente' | 'pagado'
  type: '' | MovType
  fromEmail: boolean // only the expenses a purchase email added or completed
  text: string
}

export type MovType = 'unico' | 'cuotas' | 'fijo' | 'reembolso'

export const NO_FILTER: MovFilter = { category: '', cardId: '', status: '', type: '', fromEmail: false, text: '' }

export const MOV_TYPES: readonly { value: MovType; label: string }[] = [
  { value: 'unico', label: 'Pago único' },
  { value: 'cuotas', label: 'En cuotas' },
  { value: 'fijo', label: 'Gasto fijo' },
  { value: 'reembolso', label: 'Reembolso' },
]

// movType is what a row is, the way the user thinks of it: a fixed expense, a
// refund, a cuota of a plan, or a purchase paid at once.
export function movType(m: Movimiento): MovType {
  if (m.source === 'fijo') return 'fijo'
  if (m.source === 'reembolso') return 'reembolso'
  return m.total > 1 ? 'cuotas' : 'unico'
}

// A split row belongs to each of its parts' categories.
export function categoriesOf(m: Movimiento): string[] {
  return m.splits.length > 0 ? m.splits.map((s) => s.category) : [m.category]
}

// fold drops case and accents, so "cafe" finds "Café".
export function fold(s: string): string {
  return s.normalize('NFD').replace(/\p{Diacritic}/gu, '').toLowerCase()
}

export function isFiltering(f: MovFilter): boolean {
  return f.category !== '' || f.cardId !== '' || f.status !== '' || f.type !== '' || f.fromEmail || f.text.trim() !== ''
}

export function filterMovements(movs: readonly Movimiento[], f: MovFilter): Movimiento[] {
  const words = fold(f.text).split(/\s+/).filter(Boolean)
  return movs.filter((m) => {
    if (f.category && !categoriesOf(m).includes(f.category)) return false
    if (f.cardId !== '' && m.cardId !== f.cardId) return false
    if (f.status && m.status !== f.status) return false
    if (f.type && movType(m) !== f.type) return false
    if (f.fromEmail && !m.fromEmail) return false
    if (words.length > 0) {
      const hay = fold([m.description, m.merchant, m.note, m.bankDescription, m.category, ...m.tags].join(' '))
      if (!words.every((w) => hay.includes(w))) return false
    }
    return true
  })
}

// totalOf adds the rows' amounts (refunds are negative, so they subtract).
export function totalOf(movs: readonly Movimiento[]): string {
  return sum(movs.map((m) => m.amount))
}

// categoryRows is the "Por categoría" list: the month's spending per category,
// plus every category with a budget and nothing spent yet (at $0), so a budget
// the month has not touched is still in sight.
export function categoryRows(spent: readonly CategoryTotal[], budgets: readonly BudgetStatus[]): CategoryTotal[] {
  const seen = new Set(spent.map((c) => c.category))
  const untouched = budgets
    .filter((b) => !seen.has(b.category))
    .map((b) => ({ category: b.category, total: '0' }))
    .sort((a, b) => a.category.localeCompare(b.category))
  return [...spent, ...untouched]
}
