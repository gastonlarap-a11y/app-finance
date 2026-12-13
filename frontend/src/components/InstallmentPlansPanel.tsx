import { useState } from 'react'
import { useSetAtom } from 'jotai'
import { CreditCard, Plus } from 'lucide-react'
import { FinanceService } from '@/services/finance'
import { quickAddAtom } from '@/atoms/finance'
import { useInvalidate, useVersion } from '@/atoms/refresh'
import { useQuery } from '@/lib/useQuery'
import { formatCLP, periodLabel, shiftPeriod } from '@/lib/format'
import { autoColor, cardColor } from '@/lib/look'
import { byCard, releases } from '@/lib/plans'
import { isZero } from '@/lib/money'
import { Button, ColorDot, EmptyState, QueryError, Section, Skeleton, tbl } from './ui'

// Release groups listed before «Ver todas».
const SOON = 4

// InstallmentPlansPanel is Proyección's «Cuotas en curso»: the purchases in
// cuotas still billing from the selected month on, when each card frees up
// («desde marzo pagas $140.000 menos al mes») and what each one carries.
export function InstallmentPlansPanel({ period }: { period: string }) {
  const version = useVersion('ledger')
  const invalidate = useInvalidate()
  const openNewExpense = useSetAtom(quickAddAtom)
  const [showAll, setShowAll] = useState(false)
  // Plans billing after the month before: the selected month included, like
  // the rest of Proyección.
  const query = useQuery(`plans:${period}:${version}`, async () => {
    const [res, cards] = await Promise.all([FinanceService.ActiveInstallmentPlans(shiftPeriod(period, -1)), FinanceService.ListCards()])
    if (res.error || !res.data) throw new Error(res.error?.message ?? 'cuotas no disponibles')
    return { plans: res.data, colors: new Map(cards.map((c) => [c.id, cardColor(c)])) }
  })

  if (query.status === 'error') return <QueryError message={query.error} onRetry={() => invalidate('ledger')} />
  if (!query.data) {
    return (
      <Section title="Cuotas en curso">
        <Skeleton className="h-32 w-full" />
      </Section>
    )
  }
  const { plans: data, colors } = query.data
  const stale = query.status === 'loading'
  const dot = (cardId: number | null) => (cardId == null ? null : (colors.get(cardId) ?? autoColor(cardId)))

  if (data.plans.length === 0) {
    return (
      <Section title="Cuotas en curso">
        <EmptyState
          icon={CreditCard}
          title="Sin compras en cuotas"
          action={
            <Button variant="secondary" icon={Plus} onClick={() => openNewExpense(true)}>
              Agregar gasto
            </Button>
          }
        >
          Desde {periodLabel(period).toLowerCase()} no te queda ninguna cuota por pagar.
        </EmptyState>
      </Section>
    )
  }

  const thisMonth = data.months[0]?.amount ?? '0'
  const amountIn = new Map(data.months.map((m) => [m.period, m.amount]))
  const all = releases(data.plans)
  const shown = showAll ? all : all.slice(0, SOON)
  const cards = byCard(data.plans)

  return (
    <Section title="Cuotas en curso">
      <div className={`@container space-y-5 transition-opacity ${stale ? 'opacity-60' : ''}`} aria-busy={stale}>
        <p className="text-sm text-fg-muted">
          Desde {periodLabel(period).toLowerCase()} te quedan <strong className="tabular-nums text-fg">{formatCLP(data.remaining)}</strong> en
          cuotas de {data.plans.length} {data.plans.length === 1 ? 'compra' : 'compras'}; ese mes pagas{' '}
          <strong className="tabular-nums text-fg">{formatCLP(thisMonth)}</strong>.
        </p>

        <div className="grid gap-5 @3xl:grid-cols-2">
          <div>
            <h3 className="mb-2 text-sm font-medium text-fg">Cuándo se liberan</h3>
            <ol className="space-y-2">
              {shown.map((r) => (
                <li key={r.from} className="rounded-lg bg-sunken px-3 py-2 text-sm ring-1 ring-inset ring-line">
                  <div className="flex flex-wrap items-baseline justify-between gap-x-3">
                    <strong className="font-medium text-fg">Desde {periodLabel(r.from).toLowerCase()}</strong>
                    <span className="tabular-nums text-positive-fg">−{formatCLP(r.monthly)} al mes</span>
                  </div>
                  <div className="text-xs text-fg-muted">
                    Terminan: {r.plans.map((p) => p.description).join(', ')}
                    {isZero(amountIn.get(r.from) ?? '0') ? (
                      <> · sin cuotas desde ahí</>
                    ) : (
                      <> · quedas en {formatCLP(amountIn.get(r.from) ?? '0')} al mes</>
                    )}
                  </div>
                </li>
              ))}
            </ol>
            {all.length > SOON && (
              <div className="mt-1 flex justify-end">
                <Button variant="quiet" size="sm" onClick={() => setShowAll((v) => !v)}>
                  {showAll ? 'Ver menos' : `Ver todas (${all.length})`}
                </Button>
              </div>
            )}
          </div>

          <div>
            <h3 className="mb-2 text-sm font-medium text-fg">Por tarjeta</h3>
            <ul className="divide-y divide-line text-sm">
              {cards.map((c) => (
                <li key={c.cardId ?? 'none'} className="flex items-center justify-between gap-3 py-2">
                  <span className="flex min-w-0 items-center gap-2">
                    {dot(c.cardId) && <ColorDot color={dot(c.cardId)!} />}
                    <span className="truncate text-fg">{c.cardName || 'Sin tarjeta'}</span>
                    <span className="shrink-0 text-xs text-fg-subtle">
                      {c.count} {c.count === 1 ? 'compra' : 'compras'}
                    </span>
                  </span>
                  <span className="shrink-0 text-right tabular-nums">
                    <span className="text-fg">{formatCLP(c.remaining)}</span>
                    <span className="block text-xs text-fg-muted">{formatCLP(c.monthly)} al mes</span>
                  </span>
                </li>
              ))}
            </ul>
          </div>
        </div>

        <div className={`@container ${tbl.wrap}`}>
          <table className={tbl.table}>
            <thead className={tbl.thead}>
              <tr>
                <th className={tbl.th}>Compra</th>
                <th className={`${tbl.th} hidden @xl:table-cell`}>Tarjeta</th>
                <th className={`${tbl.th} text-right`}>Cuota</th>
                <th className={`${tbl.th} text-right`}>Quedan</th>
                <th className={`${tbl.th} hidden text-right @xl:table-cell`}>Saldo</th>
                <th className={`${tbl.th} text-right`}>Última</th>
              </tr>
            </thead>
            <tbody>
              {data.plans.map((p) => (
                <tr key={p.expenseId} className={tbl.row}>
                  <td className={tbl.td}>
                    <div className="font-medium text-fg">{p.description}</div>
                    {p.merchant && <div className="text-xs text-fg-subtle">{p.merchant}</div>}
                  </td>
                  <td className={`${tbl.td} hidden @xl:table-cell`}>
                    <span className="flex items-center gap-2 text-fg-muted">
                      {dot(p.cardId) && <ColorDot color={dot(p.cardId)!} />}
                      {p.cardName || '—'}
                    </span>
                  </td>
                  <td className={`${tbl.td} ${tbl.num}`}>{formatCLP(p.monthly)}</td>
                  <td className={`${tbl.td} ${tbl.num} text-fg-muted`}>
                    {p.remainingCount} de {p.total}
                  </td>
                  <td className={`${tbl.td} ${tbl.num} hidden text-fg-muted @xl:table-cell`}>{formatCLP(p.remaining)}</td>
                  <td className={`${tbl.td} whitespace-nowrap text-right text-fg-muted`}>{periodLabel(p.lastPeriod)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </Section>
  )
}
