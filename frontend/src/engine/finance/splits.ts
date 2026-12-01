// Mirror of backend/finance/split.go: a split expense spreads one charge over
// several categories. The expense stays ONE charge; only the per-category sums
// share each cuota and each refund out in the parts' proportions.
import { Money } from '@/engine/decimal'
import type { CategoryTotal } from '@/services/contract'

export const MIN_SPLIT_PARTS = 2
export const MAX_SPLIT_PARTS = 10

export interface SplitPart {
  category: string
  amount: Money
}

export interface Share {
  category: string
  total: Money
}

// shareOut divides amount in the parts' proportions, rounded to whole pesos;
// the last part takes the remainder, so the shares always add up exactly.
export function shareOut(amount: Money, parts: readonly SplitPart[]): Share[] {
  const weight = parts.reduce((acc, p) => acc.add(p.amount), Money.zero())
  let left = amount
  return parts.map((p, i) => {
    const share = i < parts.length - 1 && !weight.isZero() ? amount.mulDivRound(p.amount, weight) : left
    left = left.sub(share)
    return { category: p.category, total: share }
  })
}

// Splitter knows every split expense of the user (loaded once per summary).
export class Splitter {
  constructor(private readonly byExpense: ReadonlyMap<number, readonly SplitPart[]>) {}

  // each calls add with every category share of amount for expenseId, whose
  // own category is `category` when it is not split.
  each(expenseId: number, category: string, amount: Money, add: (category: string, share: Money) => void): void {
    const parts = this.byExpense.get(expenseId)
    if (!parts || parts.length === 0) {
      add(category, amount)
      return
    }
    for (const sh of shareOut(amount, parts)) add(sh.category, sh.total)
  }

  // shares lists the shares of amount for expenseId ([] when it is not split).
  shares(expenseId: number, amount: Money): CategoryTotal[] {
    const parts = this.byExpense.get(expenseId)
    if (!parts || parts.length === 0) return []
    return shareOut(amount, parts).map((s) => ({ category: s.category, total: s.total.toString() }))
  }
}
