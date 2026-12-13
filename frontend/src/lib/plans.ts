import type { InstallmentPlan } from '@/services/contract'
import { shiftPeriod } from './format'
import { compare, sum } from './money'

// A month from which the card stops carrying some plans: their monthly cuota
// is no longer billed.
export interface Release {
  from: string // YYYY-MM: the month after their last cuota
  monthly: string // what stops being billed each month
  plans: InstallmentPlan[]
}

// releases groups the plans by the month they stop billing, soonest first.
export function releases(plans: readonly InstallmentPlan[]): Release[] {
  const byEnd = new Map<string, InstallmentPlan[]>()
  for (const p of plans) byEnd.set(p.lastPeriod, [...(byEnd.get(p.lastPeriod) ?? []), p])
  return [...byEnd.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([last, group]) => ({ from: shiftPeriod(last, 1), monthly: sum(group.map((p) => p.monthly)), plans: group }))
}

export interface CardLoad {
  cardId: number | null
  cardName: string // '' = no card
  remaining: string
  monthly: string // the plans' next cuotas
  count: number
}

// byCard adds the plans up per card, the heaviest first.
export function byCard(plans: readonly InstallmentPlan[]): CardLoad[] {
  const loads = new Map<number | null, InstallmentPlan[]>()
  for (const p of plans) loads.set(p.cardId, [...(loads.get(p.cardId) ?? []), p])
  return [...loads.entries()]
    .map(([cardId, group]) => ({
      cardId,
      cardName: group[0]?.cardName ?? '',
      remaining: sum(group.map((p) => p.remaining)),
      monthly: sum(group.map((p) => p.monthly)),
      count: group.length,
    }))
    .sort((a, b) => compare(b.remaining, a.remaining) || a.cardName.localeCompare(b.cardName))
}
