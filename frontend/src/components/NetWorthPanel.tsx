import { CircleCheck, Landmark } from 'lucide-react'
import { FinanceService, type NetWorthMonth } from '@/services/finance'
import { useInvalidate, useVersion } from '@/atoms/refresh'
import { useQuery } from '@/lib/useQuery'
import { navigate } from '@/lib/useRoute'
import { abs, compare, isNegative, isZero, ratio, subtract } from '@/lib/money'
import { currentPeriod, formatCLP, monthLabel, periodLabel } from '@/lib/format'
import { exportBasename, netWorthTable } from '@/lib/exportTables'
import { Button, EmptyState, QueryError, Section, Skeleton, Toggletip, tbl } from './ui'
import { ExportButton } from './ExportButton'

// NetWorthPanel is the year's net worth, month by month: what the accounts hold
// minus what the cards owe (billed or still to bill) plus what others owe the
// user (backend/finance/networth.go). Months not closed yet are left out.
export function NetWorthPanel({ year }: { year: number }) {
  const version = useVersion('ledger')
  const invalidate = useInvalidate()
  const from = `${year}-01`
  const to = [`${year}-12`, currentPeriod()].sort()[0]! // two YYYY-MM strings: the earlier one
  const query = useQuery(`networth:${from}:${to}:${version}`, async () => {
    if (to < from) return [] // a future year has no closed month
    const res = await FinanceService.NetWorthHistory(from, to)
    if (res.error || !res.data) throw new Error(res.error?.message ?? 'patrimonio vacío')
    return res.data
  })

  const title = `Patrimonio ${year}`
  if (query.status === 'error') return <QueryError message={query.error} onRetry={() => invalidate('ledger')} />
  const months = query.data
  if (!months) {
    return (
      <Section title={title}>
        <Skeleton className="h-32 w-full" />
      </Section>
    )
  }
  if (months.length === 0) {
    return (
      <Section title={title}>
        <EmptyState
          icon={Landmark}
          title="Sin cuentas en este año"
          action={
            <Button variant="secondary" onClick={() => navigate({ page: 'config', section: 'cuentas' })}>
              Agregar una cuenta
            </Button>
          }
        >
          El patrimonio se calcula con el saldo de tus cuentas. Agrega tu cuenta corriente o de ahorro con su saldo inicial.
        </EmptyState>
      </Section>
    )
  }
  const stale = query.status === 'loading'
  const last = months[months.length - 1]!
  const first = months[0]!

  return (
    <Section
      title={title}
      action={<ExportButton build={() => netWorthTable(months, year)} basename={exportBasename('patrimonio', String(year))} />}
    >
      <div className={`space-y-4 transition-opacity ${stale ? 'opacity-60' : ''}`} aria-busy={stale}>
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div>
            <div className="flex items-center gap-1 text-sm text-fg-muted">
              Al cierre de {periodLabel(last.period).toLowerCase()}
              <Toggletip label="Cómo se calcula el patrimonio">
                Cuentas (el saldo real si el mes está conciliado) − lo que deben las tarjetas (facturado sin pagar y cuotas
                por facturar) + lo que te deben. Una meta de ahorro sin cuenta no se suma: esa plata ya está en tus cuentas.
              </Toggletip>
            </div>
            <div className={`text-2xl font-semibold tabular-nums ${isNegative(last.patrimonio) ? 'text-negative-fg' : 'text-fg'}`}>
              {formatCLP(last.patrimonio)}
            </div>
            {!isZero(last.enMetas) && (
              <p className="text-xs text-fg-muted">
                {formatCLP(last.enMetas)} de tus cuentas están en las de tus metas de ahorro.
              </p>
            )}
          </div>
          {months.length > 1 && <Change from={first} to={last} />}
        </div>

        {months.length > 1 && <NetWorthLine months={months} />}

        <div className={tbl.wrap}>
          <table className={tbl.table}>
            <thead className={tbl.thead}>
              <tr>
                <th className={tbl.th}>Mes</th>
                <th className={`${tbl.th} text-right`}>Cuentas</th>
                <th className={`${tbl.th} text-right`}>Tarjetas por pagar</th>
                <th className={`${tbl.th} text-right`}>Cuotas por facturar</th>
                <th className={`${tbl.th} text-right`}>Te deben</th>
                <th className={`${tbl.th} text-right`}>Patrimonio</th>
              </tr>
            </thead>
            <tbody>
              {months.map((m) => (
                <tr key={m.period} className={tbl.row}>
                  <td className={tbl.td}>
                    <span className="inline-flex items-center gap-1 font-medium text-fg">
                      {monthLabel(m.period)}
                      {m.conciliado && (
                        <span className="text-fg-subtle">
                          <CircleCheck aria-hidden="true" className="size-3.5" />
                          <span className="sr-only"> (conciliado con el banco)</span>
                        </span>
                      )}
                    </span>
                  </td>
                  <td className={`${tbl.td} ${tbl.num} text-fg-muted`}>
                    {formatCLP(m.cuentas)}
                    {!isZero(m.enMetas) && <div className="text-xs text-fg-subtle">{formatCLP(m.enMetas)} en metas</div>}
                  </td>
                  <td className={`${tbl.td} ${tbl.num} text-fg-muted`}>{formatCLP(m.deudaTarjetas)}</td>
                  <td className={`${tbl.td} ${tbl.num} text-fg-muted`}>{formatCLP(m.cuotasPorFacturar)}</td>
                  <td className={`${tbl.td} ${tbl.num} text-fg-muted`}>{formatCLP(m.porCobrar)}</td>
                  <td className={`${tbl.td} ${tbl.num} font-semibold ${isNegative(m.patrimonio) ? 'text-negative-fg' : 'text-fg'}`}>
                    {formatCLP(m.patrimonio)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <p className="flex items-center gap-1 text-xs text-fg-subtle">
          <CircleCheck aria-hidden="true" className="size-3.5" />
          Mes conciliado: usa los saldos reales que anotaste. Los demás, el saldo que calcula la app.
        </p>
      </div>
    </Section>
  )
}

// Change says how net worth moved over the range, in words (never color alone).
function Change({ from, to }: { from: NetWorthMonth; to: NetWorthMonth }) {
  const delta = subtract(to.patrimonio, from.patrimonio)
  const since = `desde ${periodLabel(from.period).toLowerCase()}`
  if (isZero(delta)) return <div className="text-sm text-fg-muted">Sin cambio {since}</div>
  return (
    <div className="text-sm text-fg-muted">
      {isNegative(delta) ? 'Bajó' : 'Subió'} <span className="font-medium tabular-nums text-fg">{formatCLP(abs(delta))}</span> {since}
    </div>
  )
}

// NetWorthLine draws the months as one line scaled between their lowest and
// highest value (net worth can be negative), with a faint zero line when the
// range crosses it. Reconciled months are filled dots, computed ones hollow;
// the table above-below carries every number.
function NetWorthLine({ months }: { months: NetWorthMonth[] }) {
  const w = 600
  const h = 120
  const pad = 8
  const values = months.map((m) => m.patrimonio)
  const lo = values.reduce((a, v) => (compare(v, a) < 0 ? v : a))
  const hi = values.reduce((a, v) => (compare(v, a) > 0 ? v : a))
  const span = subtract(hi, lo)
  const yOf = (v: string) => h - pad - ratio(subtract(v, lo), span) * (h - pad * 2)
  const step = (w - pad * 2) / (months.length - 1)
  const points = months.map((m, i) => ({ x: pad + i * step, y: yOf(m.patrimonio), m }))
  const crossesZero = compare(lo, '0') < 0 && compare(hi, '0') > 0
  return (
    <figure>
      <svg
        viewBox={`0 0 ${w} ${h}`}
        className="h-32 w-full"
        role="img"
        aria-label={`Patrimonio de ${periodLabel(months[0]!.period).toLowerCase()} a ${periodLabel(months[months.length - 1]!.period).toLowerCase()}: de ${formatCLP(values[0])} a ${formatCLP(values[values.length - 1])}`}
      >
        {crossesZero && (
          <line x1={pad} x2={w - pad} y1={yOf('0')} y2={yOf('0')} stroke="var(--color-line)" strokeWidth="1" strokeDasharray="4 4" />
        )}
        <polyline
          points={points.map((p) => `${p.x},${p.y}`).join(' ')}
          fill="none"
          stroke="var(--color-accent-fg)"
          strokeWidth="2"
          strokeLinejoin="round"
          strokeLinecap="round"
        />
        {points.map((p) => (
          <circle
            key={p.m.period}
            cx={p.x}
            cy={p.y}
            r="4"
            fill={p.m.conciliado ? 'var(--color-accent-fg)' : 'var(--color-panel)'}
            stroke="var(--color-accent-fg)"
            strokeWidth="2"
          />
        ))}
      </svg>
      <figcaption className="flex justify-between text-xs text-fg-subtle">
        <span>{monthLabel(months[0]!.period)}</span>
        <span>{monthLabel(months[months.length - 1]!.period)}</span>
      </figcaption>
    </figure>
  )
}
