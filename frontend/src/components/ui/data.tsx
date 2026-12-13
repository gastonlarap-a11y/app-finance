// Small display pieces for finance data shared by several views.
import { Split, StickyNote } from 'lucide-react'
import { formatCLP } from '@/lib/format'
import { Toggletip } from './Menu'

// Bar is a display-only progress bar; `fill` is a 0..1 proportion (see
// lib/money ratio, which computes it from decimal strings).
export function Bar({ fill, tone = 'primary' }: { fill: number; tone?: 'primary' | 'danger' | 'success' | 'warning' }) {
  const pct = Math.min(100, Math.max(0, fill * 100))
  const bg = { danger: 'bg-negative-fg', success: 'bg-positive-fg', warning: 'bg-caution-fg', primary: 'bg-accent' }[tone]
  return (
    <div className="h-2 w-full overflow-hidden rounded-full bg-sunken" aria-hidden="true">
      <div className={`h-full rounded-full ${bg}`} style={{ width: `${pct}%` }} />
    </div>
  )
}

// TagChips shows an expense's tags (renders nothing without tags).
export function TagChips({ tags }: { tags: readonly string[] }) {
  if (tags.length === 0) return null
  return (
    <span className="mt-0.5 flex flex-wrap gap-1">
      {tags.map((t) => (
        <span key={t} className="rounded-full bg-accent-soft px-2 py-0.5 text-[11px] font-medium text-accent-fg">
          #{t}
        </span>
      ))}
    </span>
  )
}

// SplitShares marks an expense divided between categories; the toggletip lists
// each category's part of the amount shown (a month's cuota, or the purchase).
export function SplitShares({ shares }: { shares: readonly { category: string; amount: string }[] }) {
  if (shares.length === 0) return null
  return (
    <span className="mt-0.5 flex items-center gap-1 text-xs text-fg-muted">
      <Split aria-hidden="true" className="size-3 shrink-0" />
      Dividido en {shares.length} categorías
      <Toggletip label="Ver cómo se divide">
        <ul className="space-y-0.5">
          {shares.map((s) => (
            <li key={s.category} className="flex justify-between gap-4">
              <span>{s.category}</span>
              <span className="tabular-nums">{formatCLP(s.amount)}</span>
            </li>
          ))}
        </ul>
      </Toggletip>
    </span>
  )
}

// BankDescription shows the bank's descriptor of an expense entered by hand
// and then merged with its bank movement, under the user's own description.
export function BankDescription({ text }: { text: string }) {
  if (text === '') return null
  return (
    // Wraps to a second line instead of hiding the end behind a hover-only title (touch has no hover).
    <span className="line-clamp-2 block max-w-[260px] break-all font-mono text-[11px] text-fg-subtle">
      Banco: {text}
    </span>
  )
}

// ExpenseNote shows the user's note under an expense's row (two lines at most;
// the whole note is in the edit form).
export function ExpenseNote({ text }: { text: string }) {
  if (text === '') return null
  return (
    <span className="mt-0.5 flex max-w-[320px] items-start gap-1 text-xs text-fg-muted">
      <StickyNote aria-hidden="true" className="mt-0.5 size-3 shrink-0" />
      <span className="line-clamp-2">{text}</span>
    </span>
  )
}

// BankCodes shows the bank's reference codes of an expense (one per statement
// that reported it), each selectable whole to quote it in a dispute.
export function BankCodes({ codes }: { codes: readonly string[] }) {
  if (codes.length === 0) return null
  return (
    <span className="mt-0.5 flex flex-wrap gap-x-2 text-[11px] text-fg-subtle">
      Cód. banco
      {codes.map((c) => (
        <span key={c} className="select-all font-mono">
          {c}
        </span>
      ))}
    </span>
  )
}
