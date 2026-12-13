import { useState } from 'react'
import type { CashFlowMonth } from '@/services/contract'
import { isNegative, maxAbs, ratio } from '@/lib/money'
import { formatCLP, monthLabel, periodLabel } from '@/lib/format'

const W = 600
const H = 160
const PAD = 10

// ForecastChart draws the balance month by month: the estimated one (what is
// committed, plus the usual spending and what others owe) as the main line, the
// projected one (only what is committed) dashed, and $0 as a reference, so the
// months that go below it stand out. Each month is a column you can point at,
// focus or tap: its figures are written above the chart; a click opens it.
export function ForecastChart({ months, onMonth }: { months: CashFlowMonth[]; onMonth: (period: string) => void }) {
  const [active, setActive] = useState<string | null>(null)
  if (months.length < 2) return null
  const top = maxAbs(months.flatMap((m) => [m.saldoEstimado, m.saldoProyectado, '0']))
  const anyNegative = months.some((m) => isNegative(m.saldoEstimado) || isNegative(m.saldoProyectado))
  // Zero sits at the bottom unless some month goes below it.
  const yOf = (v: string) => {
    const span = H - PAD * 2
    if (!anyNegative) return H - PAD - ratio(v, top) * span
    const mid = PAD + span / 2
    return isNegative(v) ? mid + ratio(v, top) * (span / 2) : mid - ratio(v, top) * (span / 2)
  }
  const xOf = (i: number) => ((i + 0.5) / months.length) * W
  const line = (pick: (m: CashFlowMonth) => string) => months.map((m, i) => `${xOf(i)},${yOf(pick(m))}`).join(' ')
  const shown = months.find((m) => m.period === active) ?? months[months.length - 1]!
  const cols = { gridTemplateColumns: `repeat(${months.length}, minmax(0, 1fr))` }

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 text-sm">
        <p aria-live="polite" className="text-fg-muted">
          <strong className="font-medium text-fg">{periodLabel(shown.period)}</strong>: saldo estimado{' '}
          <span className={`tabular-nums ${isNegative(shown.saldoEstimado) ? 'text-negative-fg' : 'text-fg'}`}>{formatCLP(shown.saldoEstimado)}</span>{' '}
          · proyectado{' '}
          <span className={`tabular-nums ${isNegative(shown.saldoProyectado) ? 'text-negative-fg' : 'text-fg'}`}>{formatCLP(shown.saldoProyectado)}</span>
          {isNegative(shown.saldoEstimado) && <span className="text-negative-fg"> (bajo cero)</span>}
        </p>
        <div className="flex gap-3 text-xs text-fg-muted" aria-hidden="true">
          <span className="inline-flex items-center gap-1.5">
            <span className="h-0.5 w-4 bg-accent-fg" />
            Estimado
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-0 w-4 border-t-2 border-dashed border-fg-subtle" />
            Proyectado
          </span>
        </div>
      </div>
      <div className="relative" onMouseLeave={() => setActive(null)}>
        {/* The month being read, shaded behind the lines (not over them). */}
        <div className="absolute inset-0 grid" style={cols} aria-hidden="true">
          {months.map((m) => (
            <span key={m.period} className={`rounded-md ${m.period === shown.period ? 'bg-sunken' : ''}`} />
          ))}
        </div>
        <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="relative h-40 w-full" aria-hidden="true">
          <line x1={0} x2={W} y1={yOf('0')} y2={yOf('0')} stroke="var(--color-line-strong)" strokeWidth="1" vectorEffect="non-scaling-stroke" />
          <polyline
            points={line((m) => m.saldoProyectado)}
            fill="none"
            stroke="var(--color-fg-subtle)"
            strokeWidth="2"
            strokeDasharray="6 5"
            vectorEffect="non-scaling-stroke"
          />
          <polyline
            points={line((m) => m.saldoEstimado)}
            fill="none"
            stroke="var(--color-accent-fg)"
            strokeWidth="2.5"
            strokeLinejoin="round"
            vectorEffect="non-scaling-stroke"
          />
        </svg>
        {/* The month columns, over the chart: the points sit at their centers. */}
        <div className="absolute inset-0 grid" style={cols}>
          {months.map((m) => {
            const below = isNegative(m.saldoEstimado)
            return (
              <button
                key={m.period}
                type="button"
                aria-label={`${periodLabel(m.period)}: saldo estimado ${formatCLP(m.saldoEstimado)}, proyectado ${formatCLP(m.saldoProyectado)}. Abrir el mes.`}
                onMouseEnter={() => setActive(m.period)}
                onFocus={() => setActive(m.period)}
                onBlur={() => setActive(null)}
                onClick={() => onMonth(m.period)}
                className="relative rounded-md"
              >
                <span
                  className={`absolute left-1/2 size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-panel ${below ? 'bg-negative-fg' : 'bg-accent-fg'}`}
                  style={{ top: `${(yOf(m.saldoEstimado) / H) * 100}%` }}
                />
              </button>
            )
          })}
        </div>
      </div>
      <div className="grid text-center text-[10px] text-fg-subtle" style={cols} aria-hidden="true">
        {months.map((m) => (
          <span key={m.period}>{monthLabel(m.period).slice(0, months.length > 12 ? 1 : 3)}</span>
        ))}
      </div>
    </div>
  )
}
