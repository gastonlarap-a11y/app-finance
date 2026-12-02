import { Plus, X } from 'lucide-react'
import type { SplitInput } from '@/services/finance'
import { formatCLP } from '@/lib/format'
import { abs, isNegative, isZero } from '@/lib/money'
import { MAX_SPLIT_PARTS, MIN_SPLIT_PARTS, splitGap } from '@/lib/splits'
import { Button, IconButton, MoneyInput, Select } from './ui'

// SplitEditor edits the parts of a split expense: a category and an amount per
// row, and what is still missing (or over) against the purchase total. The
// form checks the parts again before saving (lib/splits splitProblem).
export function SplitEditor({
  parts,
  onChange,
  total,
  categories,
}: {
  parts: readonly SplitInput[]
  onChange: (parts: SplitInput[]) => void
  total: string // the purchase total (cuota × cuotas); '' while the form lacks it
  categories: readonly string[]
}) {
  const update = (i: number, change: Partial<SplitInput>) => onChange(parts.map((p, j) => (j === i ? { ...p, ...change } : p)))
  const gap = total === '' ? '' : splitGap(total, parts)
  // A category already used by a part (an old one too) stays selectable in its row.
  const optionsFor = (current: string) => (current !== '' && !categories.includes(current) ? [...categories, current] : categories)

  return (
    <div className="space-y-2 rounded-lg bg-sunken p-3 ring-1 ring-inset ring-line">
      <ul className="space-y-2">
        {parts.map((p, i) => (
          // Rows have no id of their own; the position is the identity (as in expense_splits).
          <li key={i} className="flex items-center gap-2">
            <div className="min-w-0 flex-1">
              <Select value={p.category} onChange={(e) => update(i, { category: e.target.value })} aria-label={`Categoría de la parte ${i + 1}`}>
                <option value="">Elige una categoría</option>
                {optionsFor(p.category).map((c) => (
                  <option key={c} value={c}>
                    {c}
                  </option>
                ))}
              </Select>
            </div>
            <div className="w-36 shrink-0">
              <MoneyInput value={p.amount} onChange={(amount) => update(i, { amount })} placeholder="0" aria-label={`Monto de la parte ${i + 1}`} />
            </div>
            <IconButton
              label={`Quitar la parte ${i + 1}`}
              icon={X}
              disabled={parts.length <= MIN_SPLIT_PARTS}
              onClick={() => onChange(parts.filter((_, j) => j !== i))}
            />
          </li>
        ))}
      </ul>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Button
          variant="secondary"
          size="sm"
          icon={Plus}
          disabled={parts.length >= MAX_SPLIT_PARTS}
          // A new part starts with what is left to share out, if anything.
          onClick={() => onChange([...parts, { category: '', amount: gap !== '' && !isNegative(gap) && !isZero(gap) ? gap : '' }])}
        >
          Agregar parte
        </Button>
        <p className="text-xs" aria-live="polite">
          {gap === '' ? (
            <span className="text-fg-muted">Ingresa el monto del gasto para repartirlo.</span>
          ) : isZero(gap) ? (
            <span className="text-positive-fg">Las partes suman el total ({formatCLP(total)}).</span>
          ) : isNegative(gap) ? (
            <span className="text-negative-fg">Sobra {formatCLP(abs(gap))}: las partes superan el total de {formatCLP(total)}.</span>
          ) : (
            <span className="text-caution-fg">Falta repartir {formatCLP(gap)} de {formatCLP(total)}.</span>
          )}
        </p>
      </div>
    </div>
  )
}
