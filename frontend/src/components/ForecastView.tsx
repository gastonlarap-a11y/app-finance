import { useState } from 'react'
import { useAtom } from 'jotai'
import { FinanceService, type CashFlow } from '@/services/finance'
import { periodAtom } from '@/atoms/finance'
import { navigate } from '@/lib/useRoute'
import { useInvalidate, useVersion } from '@/atoms/refresh'
import { useQuery } from '@/lib/useQuery'
import { compare, isNegative, isZero, maxAbs, ratio, sum } from '@/lib/money'
import { formatCLP, periodLabel } from '@/lib/format'
import { Callout, QueryError, Section, SegmentedControl, Skeleton, StatCard, tbl } from './ui'
import { ExportButton } from './ExportButton'
import { ForecastChart } from './ForecastChart'
import { InstallmentPlansPanel } from './InstallmentPlansPanel'
import { exportBasename, forecastTable } from '@/lib/exportTables'

const HORIZONS = [
  { value: '6', label: '6 meses' },
  { value: '12', label: '12 meses' },
  { value: '24', label: '24 meses' },
] as const
type Horizon = (typeof HORIZONS)[number]['value']

// ForecastView answers "how much of my future income is already spoken for?":
// remaining installments + active fixed expenses per month, against the salary
// (the last known one when a month has none yet).
export function ForecastView() {
  const [period, setPeriod] = useAtom(periodAtom)
  const version = useVersion('ledger')
  const invalidate = useInvalidate()
  const [horizon, setHorizon] = useState<Horizon>('12')
  const months = Number(horizon)

  const query = useQuery(`${period}:${months}:${version}`, async () => {
    const res = await FinanceService.CashFlowForecast(period, months)
    if (res.error || !res.data) throw new Error(res.error?.message ?? 'proyección vacía')
    return res.data
  })

  function openMonth(p: string) {
    setPeriod(p)
    navigate({ page: 'resumen' })
  }

  if (query.status === 'error') return <QueryError message={query.error} onRetry={() => invalidate('ledger')} />
  const cash = query.data
  if (!cash) return <ForecastSkeleton />
  const data = cash.months
  const stale = query.status === 'loading'
  const anyVariable = data.some((m) => !isZero(m.gastoVariable) || !isZero(m.porCobrar))

  const scale = maxAbs(data.flatMap((m) => [m.comprometido, m.ingresos]))
  const last = data[data.length - 1]
  const tightest = data.reduce<(typeof data)[number] | undefined>(
    (min, m) => (min === undefined || compare(m.libre, min.libre) < 0 ? m : min),
    undefined,
  )
  const anyEstimated = data.some((m) => m.ingresoEstimado)
  const anySavings = data.some((m) => !isZero(m.ahorro))

  return (
    <div className={`space-y-6 transition-opacity ${stale ? 'opacity-60' : ''}`} aria-busy={stale}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-fg-muted">
          Desde <strong className="text-fg">{periodLabel(period)}</strong>, para los próximos:
        </p>
        <SegmentedControl label="Horizonte" value={horizon} options={HORIZONS} onChange={setHorizon} />
      </div>

      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        {last && (
          <StatCard
            label={`Saldo estimado a ${periodLabel(last.period)}`}
            value={formatCLP(last.saldoEstimado)}
            tone={isNegative(last.saldoEstimado) ? 'danger' : 'success'}
            hint="Lo comprometido, tu gasto habitual y lo que te deben"
          />
        )}
        {tightest && (
          <StatCard
            label="Mes más ajustado"
            value={formatCLP(tightest.libre)}
            tone={isNegative(tightest.libre) ? 'danger' : 'default'}
            hint={`${periodLabel(tightest.period)} · libre tras lo comprometido`}
          />
        )}
        {last && (
          <StatCard
            label={`Saldo proyectado a ${periodLabel(last.period)}`}
            value={formatCLP(last.saldoProyectado)}
            tone={isNegative(last.saldoProyectado) ? 'danger' : 'success'}
            hint="Si sólo ocurriera lo ya comprometido"
          />
        )}
        <StatCard label="Cuotas por pagar" value={formatCLP(sum(data.map((m) => m.cuotas)))} hint={`En los próximos ${months} meses`} />
      </div>

      <Section title="Saldo mes a mes">
        <ForecastChart months={data} onMonth={openMonth} />
      </Section>

      <Assumptions cash={cash} />

      <Section title="Mes a mes" action={<ExportButton build={() => forecastTable(cash)} basename={exportBasename('proyeccion', period)} />}>
        <div className={`@container ${tbl.wrap}`}>
          <table className={tbl.table}>
            <thead className={tbl.thead}>
              <tr>
                <th className={tbl.th}>Mes</th>
                <th className={`${tbl.th} text-right`}>Cuotas</th>
                <th className={`${tbl.th} text-right`}>Fijos</th>
                {anySavings && <th className={`${tbl.th} text-right`}>Ahorro</th>}
                <th className={`${tbl.th} text-right`}>Ingresos</th>
                <th className={`${tbl.th} text-right`}>Libre</th>
                {anyVariable && <th className={`${tbl.th} text-right`}>Variable (est.)</th>}
                <th className={`${tbl.th} hidden text-right @2xl:table-cell`}>Saldo proy.</th>
                <th className={`${tbl.th} text-right`}>Saldo est.</th>
                <th className={`${tbl.th} hidden w-1/4 @4xl:table-cell`}>
                  <span className="sr-only">Comprometido vs ingresos</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {data.map((m) => (
                <tr key={m.period} className={tbl.row}>
                  <td className={`${tbl.td} whitespace-nowrap`}>
                    <button
                      type="button"
                      className="rounded font-medium text-fg hover:text-accent-fg hover:underline"
                      onClick={() => openMonth(m.period)}
                    >
                      {periodLabel(m.period)}
                    </button>
                  </td>
                  <td className={`${tbl.td} ${tbl.num} text-fg-muted`}>{formatCLP(m.cuotas)}</td>
                  <td className={`${tbl.td} ${tbl.num} text-fg-muted`}>{formatCLP(m.fijos)}</td>
                  {anySavings && <td className={`${tbl.td} ${tbl.num} text-fg-muted`}>{formatCLP(m.ahorro)}</td>}
                  <td className={`${tbl.td} ${tbl.num} ${m.ingresoEstimado ? 'italic text-fg-subtle' : 'text-fg-muted'}`}>
                    {formatCLP(m.ingresos)}
                    {m.ingresoEstimado && <span className="sr-only"> (estimado)</span>}
                  </td>
                  <td className={`${tbl.td} ${tbl.num} font-medium ${isNegative(m.libre) ? 'text-negative-fg' : 'text-positive-fg'}`}>
                    {formatCLP(m.libre)}
                  </td>
                  {anyVariable && (
                    <td className={`${tbl.td} ${tbl.num} text-fg-muted`}>
                      {isZero(m.gastoVariable) ? '—' : `−${formatCLP(m.gastoVariable)}`}
                      {!isZero(m.porCobrar) && <span className="block text-xs text-positive-fg">+{formatCLP(m.porCobrar)} te deben</span>}
                    </td>
                  )}
                  <td className={`${tbl.td} ${tbl.num} hidden @2xl:table-cell ${isNegative(m.saldoProyectado) ? 'text-negative-fg' : 'text-fg-muted'}`}>
                    {formatCLP(m.saldoProyectado)}
                  </td>
                  <td className={`${tbl.td} ${tbl.num} font-medium ${isNegative(m.saldoEstimado) ? 'text-negative-fg' : 'text-fg'}`}>
                    {formatCLP(m.saldoEstimado)}
                  </td>
                  <td className={`${tbl.td} hidden @4xl:table-cell`} aria-hidden="true">
                    <div className="relative h-3 w-full overflow-hidden rounded-full bg-sunken">
                      <div className="absolute inset-y-0 left-0 flex" style={{ width: `${ratio(m.comprometido, scale) * 100}%` }}>
                        <div className="h-full bg-accent" style={{ width: `${ratio(m.cuotas, m.comprometido) * 100}%` }} />
                        <div className="h-full flex-1 bg-caution-fg" />
                      </div>
                      <div className="absolute inset-y-0 w-0.5 bg-positive-fg" style={{ left: `${ratio(m.ingresos, scale) * 100}%` }} />
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <div className="mt-3 flex flex-wrap items-center gap-4 text-xs text-fg-muted">
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="inline-block size-2 rounded-full bg-accent" /> Cuotas
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="inline-block size-2 rounded-full bg-caution-fg" /> Fijos
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="inline-block h-2.5 w-0.5 bg-positive-fg" /> Ingresos
          </span>
          {anyEstimated && <span className="italic">Ingresos en cursiva: estimados con el último sueldo registrado.</span>}
        </div>
      </Section>

      <InstallmentPlansPanel period={period} />
    </div>
  )
}

// Assumptions says, in words, what the estimated balance adds on top of the
// committed: never an estimate the user cannot see the basis of.
function Assumptions({ cash }: { cash: CashFlow }) {
  const v = cash.variable
  return (
    <Callout title="Supuestos del saldo estimado">
      <ul className="list-disc space-y-1 pl-5">
        {v.months > 0 ? (
          <li>
            Gasto variable: {formatCLP(v.average)} al mes, el promedio de tus compras de una cuota{' '}
            {v.months === 1 ? `de ${periodLabel(v.from).toLowerCase()}` : `de ${periodLabel(v.from).toLowerCase()} a ${periodLabel(v.to).toLowerCase()}`}{' '}
            (menos sus reembolsos). Al mes en curso se le descuenta lo que ya registraste.
          </li>
        ) : (
          <li>Aún no hay un mes completo con gastos para estimar tu gasto variable: el saldo estimado sólo suma lo comprometido.</li>
        )}
        {cash.porCobrarEn !== '' && (
          <li>
            Lo que te deben ({formatCLP(cash.porCobrar)}) se cuenta en {periodLabel(cash.porCobrarEn).toLowerCase()}.
          </li>
        )}
        <li>Las compras en cuotas y los gastos fijos ya están en lo comprometido; un mes conciliado parte de su saldo real.</li>
      </ul>
    </Callout>
  )
}

function ForecastSkeleton() {
  return (
    <div role="status" className="space-y-6">
      <span className="sr-only">Cargando la proyección…</span>
      <div className="grid gap-4 sm:grid-cols-3">
        {[0, 1, 2].map((i) => (
          <Skeleton key={i} className="h-24 w-full rounded-xl" />
        ))}
      </div>
      <Skeleton className="h-96 w-full rounded-xl" />
    </div>
  )
}
