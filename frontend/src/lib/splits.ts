// Expense splits in the UI: the form's checks before saving (the same rules as
// backend/finance/split.go, so the user hears them before anything is saved)
// and the one-line text that exports and rows use.
import type { SplitInput } from '@/services/contract'
import { Money } from '@/engine/decimal'
import { MAX_SPLIT_PARTS, MIN_SPLIT_PARTS, shareOut } from '@/engine/finance/splits'
import { formatCLP } from '@/lib/format'
import { compare, isZero, subtract, sum } from '@/lib/money'

export { MAX_SPLIT_PARTS, MIN_SPLIT_PARTS }

// A part's amount as typed: '' (not yet filled) counts as 0.
const typed = (amount: string) => (amount.trim() === '' ? '0' : amount.trim())

// splitGap is what is left to share out: total − Σ parts (negative = too much).
export function splitGap(total: string, parts: readonly SplitInput[]): string {
  return subtract(total, sum(parts.map((p) => typed(p.amount))))
}

// splitProblem says why the parts cannot be saved as a split of `total`, or
// null when they can.
export function splitProblem(total: string, parts: readonly SplitInput[]): string | null {
  if (parts.length < MIN_SPLIT_PARTS) return `Divide el gasto en al menos ${MIN_SPLIT_PARTS} partes.`
  if (parts.length > MAX_SPLIT_PARTS) return `Divide el gasto en hasta ${MAX_SPLIT_PARTS} partes.`
  const seen = new Set<string>()
  for (const p of parts) {
    const category = p.category.trim()
    if (category === '') return 'Elige la categoría de cada parte.'
    if (seen.has(category.toLowerCase())) return `«${category}» está dos veces: usa una parte por categoría.`
    seen.add(category.toLowerCase())
    if (compare(typed(p.amount), '0') <= 0) return 'Cada parte necesita un monto mayor a $0.'
  }
  const gap = splitGap(total, parts)
  if (!isZero(gap)) {
    const added = sum(parts.map((p) => typed(p.amount)))
    return `Las partes suman ${formatCLP(added)} y el gasto es de ${formatCLP(total)}.`
  }
  return null
}

// largestPart is the part whose category the expense takes (ties: the first).
export function largestPart(parts: readonly SplitInput[]): SplitInput | undefined {
  return parts.reduce<SplitInput | undefined>((best, p) => (!best || compare(typed(p.amount), typed(best.amount)) > 0 ? p : best), undefined)
}

// withFirstAbsorbing gives the first part what the others leave of `total`, so
// splitting a piece off ("4.000 were pharmacy") needs one amount, not two. It
// leaves the parts alone when the others already take it all.
export function withFirstAbsorbing(parts: readonly SplitInput[], total: string): SplitInput[] {
  const [first, ...rest] = parts
  if (!first || total === '') return [...parts]
  const left = splitGap(total, rest)
  return compare(left, '0') > 0 ? [{ ...first, amount: left }, ...rest] : [...parts]
}

// fitParts scales stored parts to the expense's current total when they no
// longer add up to it (the bank merge or an edit changed the amount): they are
// proportional weights, so the shares the user sees are the ones that count.
export function fitParts(parts: readonly SplitInput[], total: string): SplitInput[] {
  if (parts.length === 0 || total === '' || isZero(splitGap(total, parts))) return [...parts]
  const shares = shareOut(
    Money.fromString(total),
    parts.map((p) => ({ category: p.category, amount: Money.fromString(typed(p.amount)) })),
  )
  return shares.map((s) => ({ category: s.category, amount: s.total.toString() }))
}

// splitText is the one-line form of a split for exports and screen readers:
// «Comida $6.000 · Farmacia $4.000».
export function splitText(shares: readonly { category: string; amount: string }[]): string {
  return shares.map((s) => `${s.category} ${formatCLP(s.amount)}`).join(' · ')
}
