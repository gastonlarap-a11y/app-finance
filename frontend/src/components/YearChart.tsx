import { useState } from 'react'
import type { YearMonth } from '@/services/contract'
import { isNegative, isZero, maxAbs, ratio } from '@/lib/money'
import { formatCLP, monthLabel, periodLabel } from '@/lib/format'

// YearChart compares each month's income with its spending, side by side. Each
// month is a button: pointing at it, focusing it or tapping it writes its
// figures in the line above (nothing lives only in a hover title), and a click
// opens that month. Red spending marks a month whose money did not cover it;
// the line says it in words too.
export function YearChart({ months, onMonth }: { months: YearMonth[]; onMonth: (period: string) => void }) {
  const [active, setActive] = useState<string | null>(null)
  const top = maxAbs(months.flatMap((m) => [m.ingresos, m.gastos]))
  // Without a month pointed at, the latest one with any movement.
  const fallback = months.findLast((m) => !isZero(m.ingresos) || !isZero(m.gastos)) ?? months[months.length - 1]
  const shown = months.find((m) => m.period === active) ?? fallback

  return (
    <div className="mt-5 space-y-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 text-sm">
        {shown && (
          <p aria-live="polite" className="text-fg-muted">
            <strong className="font-medium text-fg">{periodLabel(shown.period)}</strong>: ingresos{' '}
            <span className="tabular-nums text-fg">{formatCLP(shown.ingresos)}</span> · gastos{' '}
            <span className="tabular-nums text-fg">{formatCLP(shown.gastos)}</span> · balance{' '}
            <span className={`tabular-nums ${isNegative(shown.balance) ? 'text-negative-fg' : 'text-positive-fg'}`}>
              {formatCLP(shown.balance)}
            </span>
            {!shown.alcanza && <span className="text-negative-fg"> (no alcanzó)</span>}
          </p>
        )}
        <div className="flex gap-3 text-xs text-fg-muted" aria-hidden="true">
          <span className="inline-flex items-center gap-1.5">
            <span className="size-2.5 rounded-sm bg-positive-fg" />
            Ingresos
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="size-2.5 rounded-sm bg-accent" />
            Gastos
          </span>
        </div>
      </div>
      <div className="grid grid-cols-12 gap-1" onMouseLeave={() => setActive(null)}>
        {months.map((m) => {
          const on = m.period === shown?.period
          return (
            <button
              key={m.period}
              type="button"
              aria-label={`${periodLabel(m.period)}: ingresos ${formatCLP(m.ingresos)}, gastos ${formatCLP(m.gastos)}. Abrir el mes.`}
              onMouseEnter={() => setActive(m.period)}
              onFocus={() => setActive(m.period)}
              onBlur={() => setActive(null)}
              onClick={() => onMonth(m.period)}
              className={`flex flex-col items-center gap-1 rounded-md px-0.5 pt-1 transition-colors hover:bg-sunken ${on ? 'bg-sunken' : ''}`}
            >
              <span className="flex h-24 w-full items-end justify-center gap-0.5">
                <span className="w-1/2 max-w-3 rounded-t-sm bg-positive-fg" style={{ height: `${Math.round(ratio(m.ingresos, top) * 100)}%` }} />
                <span
                  className={`w-1/2 max-w-3 rounded-t-sm ${m.alcanza ? 'bg-accent' : 'bg-negative-fg'}`}
                  style={{ height: `${Math.round(ratio(m.gastos, top) * 100)}%` }}
                />
              </span>
              <span className={`text-[10px] ${on ? 'font-medium text-fg' : 'text-fg-subtle'}`}>{monthLabel(m.period).slice(0, 3)}</span>
            </button>
          )
        })}
      </div>
    </div>
  )
}
