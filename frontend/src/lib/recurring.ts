// «Ignorar» on a recurring-charge suggestion (Gastos fijos) is remembered per
// profile on this device, like hiding the Guía de inicio: a hint the user
// already answered must not come back on every launch. Not synced between
// devices — a hint is not worth a table, a migration and its sync triggers.

// MAX_KEPT bounds the stored list; the oldest dismissals go first.
const MAX_KEPT = 200

export function recurringDismissKey(userId: number): string {
  return `app-finance:recurring-dismissed:${userId}`
}

// suggestionKey identifies a suggestion across launches (the detector groups
// one-off charges by merchant and description).
export function suggestionKey(s: { merchant: string; description: string }): string {
  return `${s.merchant}|${s.description}`
}

export function loadDismissed(userId: number): ReadonlySet<string> {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(recurringDismissKey(userId)) ?? '[]')
    return new Set(Array.isArray(raw) ? raw.filter((k): k is string => typeof k === 'string') : [])
  } catch {
    return new Set() // storage blocked or a corrupt value: nothing dismissed
  }
}

export function dismissSuggestion(userId: number, key: string): void {
  const keys = [...loadDismissed(userId)].filter((k) => k !== key)
  keys.push(key)
  try {
    localStorage.setItem(recurringDismissKey(userId), JSON.stringify(keys.slice(-MAX_KEPT)))
  } catch {
    // Storage blocked: dismissed for this session only (the caller keeps it in state).
  }
}
