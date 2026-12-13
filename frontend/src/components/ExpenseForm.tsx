import { useState, type SubmitEvent } from 'react'
import { ChevronRight } from 'lucide-react'
import { FinanceService, KIND_CUOTAS, KIND_UNICO, type Card, type Expense, type ImportItemView, type SplitInput } from '@/services/finance'
import { errMsg, failed } from '@/lib/result'
import { errorText, useQuery } from '@/lib/useQuery'
import { compare, perInstallment, times, toPesos } from '@/lib/money'
import { fitParts, largestPart, splitProblem, withFirstAbsorbing } from '@/lib/splits'
import { SplitEditor } from './SplitEditor'
import { formatAmount, formatCLP, periodLabel, shiftPeriod, todayISO } from '@/lib/format'
import { periodOf } from '@/engine/finance/period'
import { Button, Callout, Field, LookIcon, Modal, MoneyInput, Select, Textarea, inputCls } from './ui'

// MAX_NOTE mirrors backend/finance/note.go maxNoteLen (characters).
const MAX_NOTE = 500
import { AccountSelect, useAccounts } from './Accounts'
import { useCategoryLooks, useMerchantCategories } from './useCategoryLooks'

const MAX_CUOTAS = 120

// The engine's periodOf (a port of Go's): a card purchase on/after the cutoff
// day rolls to the next month. Preview only — the backend computes the real
// periods, from the card's statements when it has them.
function computeFirstPeriod(dateStr: string, billingDay: number): string {
  if (!dateStr) return ''
  const [year, month, day] = dateStr.split('-').map(Number)
  return periodOf({ year: year ?? 0, month: month ?? 1, day: day ?? 1 }, billingDay)
}

// The last payment kind used for a new expense, remembered per device: most
// people buy either at once or in cuotas, so the next one starts the same way.
// A convenience only: storage may be unavailable (private mode) and that is fine.
const LAST_KIND_KEY = 'expense-form-last-kind'

function loadLastKind(): { kind: string; total: string } {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(LAST_KIND_KEY) ?? 'null')
    if (raw && typeof raw === 'object' && 'kind' in raw && 'total' in raw) {
      const { kind, total } = raw
      if ((kind === KIND_UNICO || kind === KIND_CUOTAS) && typeof total === 'string' && parseCuotas(total) !== null) return { kind, total }
    }
  } catch {
    // Unreadable: the default below.
  }
  return { kind: KIND_CUOTAS, total: '12' }
}

function saveLastKind(kind: string, total: string): void {
  try {
    localStorage.setItem(LAST_KIND_KEY, JSON.stringify({ kind, total }))
  } catch {
    // Not persisted: the next expense starts at the default.
  }
}

// parseCuotas validates the installments field: a whole number 1..MAX_CUOTAS.
function parseCuotas(raw: string): number | null {
  if (!/^\d+$/.test(raw.trim())) return null
  const n = Number(raw)
  return n >= 1 && n <= MAX_CUOTAS ? n : null
}

// What the form edits: an existing expense, a movement detected by the import
// inbox (confirmed into a new expense), or nothing (a new manual expense).
export type ExpenseFormTarget =
  | { mode: 'create' }
  | { mode: 'edit'; expense: Expense; tags: readonly string[]; splits: readonly SplitInput[] }
  | { mode: 'confirm'; item: ImportItemView }

// parseTags reads the comma-separated tags field ("viaje, Trabajo").
function parseTags(raw: string): string[] {
  return raw
    .split(',')
    .map((t) => t.trim())
    .filter((t) => t !== '')
}

type Props = {
  cards: Card[]
  categories: string[]
  merchants: string[]
  target: ExpenseFormTarget
  onClose: () => void
  onSaved: () => void
}

interface Draft {
  description: string
  amount: string
  category: string
  merchant: string
  cardId: string
  kind: string
  total: string
  date: string
}

function initialDraft(target: ExpenseFormTarget): Draft {
  switch (target.mode) {
    case 'edit': {
      const ex = target.expense
      return {
        description: ex.description,
        amount: ex.installmentAmount,
        category: ex.category,
        merchant: ex.merchant,
        cardId: ex.cardId != null ? String(ex.cardId) : '',
        kind: ex.kind,
        total: String(ex.installmentsTotal),
        date: ex.date.slice(0, 10),
      }
    }
    case 'confirm': {
      // Detected amounts are purchase totals: a cuotas purchase is split into
      // its cuota for the per-month field (the bank's exact cuota when a card
      // statement gives it), which the user reviews. A USD movement starts at
      // its CLP estimate, or empty when there is none yet.
      const it = target.item
      const cuotas = it.installmentsTotal > 1
      const cuota = it.installmentAmount !== '' ? it.installmentAmount : perInstallment(it.amount, it.installmentsTotal)
      return {
        description: it.suggestedMerchant || it.description,
        amount: it.currency !== 'CLP' ? it.suggestedAmountClp : cuotas ? cuota : it.amount,
        category: it.suggestedCategory,
        merchant: it.suggestedMerchant,
        cardId: it.cardId != null ? String(it.cardId) : '',
        kind: cuotas ? KIND_CUOTAS : KIND_UNICO,
        total: String(it.installmentsTotal),
        date: it.date,
      }
    }
    case 'create':
      return { description: '', amount: '', category: '', merchant: '', cardId: '', ...loadLastKind(), date: todayISO() }
  }
}

const TITLES: Record<ExpenseFormTarget['mode'], string> = {
  create: 'Agregar gasto',
  edit: 'Editar gasto',
  confirm: 'Confirmar movimiento',
}

export function ExpenseForm({ cards, categories, merchants, target, onClose, onSaved }: Props) {
  const [initial] = useState(() => initialDraft(target))
  const [description, setDescription] = useState(initial.description)
  const [amount, setAmount] = useState(initial.amount)
  const [category, setCategory] = useState(initial.category)
  const looks = useCategoryLooks()
  const usualCategory = useMerchantCategories()
  const [merchant, setMerchant] = useState(initial.merchant)

  // Picking a merchant proposes its usual category (Apple → Tecnología), but
  // never replaces one already chosen.
  function pickMerchant(name: string) {
    setMerchant(name)
    const usual = usualCategory.get(name.toLowerCase())
    if (category === '' && usual) setCategory(usual)
  }
  const [cardId, setCardId] = useState<string>(initial.cardId)
  const [kind, setKind] = useState(initial.kind)
  const [total, setTotal] = useState(initial.total)
  const [date, setDate] = useState(initial.date)
  const importItem = target.mode === 'confirm' ? target.item : null
  const [learnRule, setLearnRule] = useState(importItem !== null)
  const [rulePattern, setRulePattern] = useState(importItem ? importItem.rulePattern || importItem.suggestedPattern : '')
  const initialTags = target.mode === 'edit' ? target.tags.join(', ') : ''
  const [tags, setTags] = useState(initialTags)
  const knownTags = useQuery('expense-form-tags', () => FinanceService.ListTags())
  const initialNote = target.mode === 'edit' ? target.expense.note : ''
  const [note, setNote] = useState(initialNote)
  // A purchase in another currency (create/edit; a bank item records its own).
  const initialCurrency = target.mode === 'edit' ? target.expense.currency || 'CLP' : 'CLP'
  const [currency, setCurrency] = useState(initialCurrency)
  const [original, setOriginal] = useState(target.mode === 'edit' ? target.expense.originalAmount : '')
  const [rate, setRate] = useState(target.mode === 'edit' ? target.expense.fxRate : '')
  const foreign = currency !== 'CLP'
  const usdRate = useQuery('expense-form-fx', async () => (await FinanceService.LatestFxRate()).data)
  const accounts = useAccounts()
  const initialAccount = target.mode === 'edit' ? target.expense.accountId : null
  const [accountId, setAccountId] = useState<number | null>(initialAccount)
  // Dividing the purchase between categories (SetExpenseSplits). Stored parts
  // are weights, shown scaled to the expense's current total (fitParts).
  const initialTotal = target.mode === 'edit' ? times(target.expense.installmentAmount, Math.max(target.expense.installmentsTotal, 1)) : ''
  const [initialParts] = useState(() => (target.mode === 'edit' ? fitParts(target.splits, initialTotal) : []))
  const [splitting, setSplitting] = useState(initialParts.length > 0)
  const [parts, setParts] = useState<SplitInput[]>(initialParts)
  const [partsTouched, setPartsTouched] = useState(false)
  // A fresh split's first part takes whatever the others leave, until the user
  // types its amount (withFirstAbsorbing).
  const [firstAbsorbs, setFirstAbsorbs] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  // A rule only helps if it suggests something: it needs a merchant or a category.
  const ruleUseful = merchant !== '' || category !== ''
  const isCuotas = kind === KIND_CUOTAS
  const cuotas = isCuotas ? parseCuotas(total) : 1
  const purchaseTotal = amount !== '' && cuotas !== null ? times(amount, cuotas) : ''
  const selectedCard = cards.find((c) => String(c.id) === cardId)
  // A card statement places a cuota n/N exactly (the backend uses it when the
  // cuota count still matches); otherwise the card's cutoff day decides.
  const statementPlaced = importItem !== null && importItem.firstPeriod !== '' && isCuotas && cuotas === importItem.installmentsTotal
  const firstPeriod = statementPlaced
    ? importItem.firstPeriod
    : isCuotas && selectedCard && date
      ? computeFirstPeriod(date, selectedCard.billingDay)
      : null
  // A new purchase whose first cuota the bank postponed ("primera cuota en 3
  // meses"): saved, then moved (DeferExpense). An existing plan moves from one
  // of its cuotas (CuotaDialog).
  const billedIn = firstPeriod ?? (date ? date.slice(0, 7) : null)
  const canDefer = target.mode === 'create' && isCuotas && billedIn !== null
  const [deferred, setDeferred] = useState(false)
  const [deferTo, setDeferTo] = useState('')
  const deferring = canDefer && deferred && deferTo !== '' && deferTo !== billedIn

  // What is set under «Más opciones», named in its summary.
  const moreFilled = [
    foreign && 'moneda',
    splitting && 'dividido',
    tags.trim() !== '' && 'etiquetas',
    note.trim() !== '' && 'nota',
    accountId !== null && 'cuenta',
    canDefer && deferred && 'primera cuota postergada',
  ].filter((x): x is string => typeof x === 'string')
  const [moreInitiallyOpen] = useState(() => moreFilled.length > 0)

  // Keep the expense's current category/merchant selectable even if it was
  // removed from the managed list (e.g. editing an old expense).
  const categoryOptions = category && !categories.includes(category) ? [...categories, category] : categories
  const merchantOptions = merchant && !merchants.includes(merchant) ? [...merchants, merchant] : merchants

  function toggleSplit(on: boolean) {
    setSplitting(on)
    setPartsTouched(true)
    // Starts from the whole purchase in its category, plus an empty part to fill.
    if (on && parts.length === 0) {
      setParts([{ category, amount: purchaseTotal }, { category: '', amount: '' }])
      setFirstAbsorbs(true)
    }
  }

  function editParts(next: SplitInput[]) {
    // Typing the first part's amount (or removing it) makes it the user's own.
    const firstEdited = next[0]?.amount !== parts[0]?.amount
    if (firstEdited) setFirstAbsorbs(false)
    setParts(firstAbsorbs && !firstEdited ? withFirstAbsorbing(next, purchaseTotal) : next)
    setPartsTouched(true)
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    if (cuotas === null) {
      setError(`Las cuotas deben ser un número entero entre 1 y ${MAX_CUOTAS}.`)
      return
    }
    // The split is saved only when the user changed it, or changed the total it
    // must add up to: untouched parts stay valid weights after any other edit.
    const totalChanged = target.mode !== 'edit' || compare(purchaseTotal || '0', initialTotal || '0') !== 0
    const saveSplit = splitting ? partsTouched || totalChanged : partsTouched && initialParts.length > 0
    if (splitting && saveSplit) {
      const problem = splitProblem(purchaseTotal, parts)
      if (problem) {
        setError(problem)
        return
      }
    }
    // A split expense takes its largest part's category (the backend sets it too).
    const savedCategory = splitting && saveSplit ? (largestPart(parts)?.category.trim() ?? category) : category
    if (deferring && billedIn !== null && deferTo < billedIn) {
      setError(`La primera cuota no puede ser antes de ${periodLabel(billedIn).toLowerCase()}, el mes en que se factura la compra.`)
      return
    }
    setError(null)
    setBusy(true)
    try {
      const card = cardId === '' ? null : Number(cardId)
      const res =
        target.mode === 'edit'
          ? await FinanceService.UpdateExpense(target.expense.id, date, description, savedCategory, merchant, card, kind, amount, cuotas)
          : target.mode === 'confirm'
            ? await FinanceService.ConfirmImportItem(
                target.item.id, date, description, savedCategory, merchant, card, kind, amount, cuotas,
                learnRule && ruleUseful ? rulePattern : '',
              )
            : await FinanceService.CreateExpense(date, description, savedCategory, merchant, card, kind, amount, cuotas)
      const msg = errMsg(res)
      if (msg) {
        setError(msg)
        return
      }
      // Tags and the original currency go in follow-up calls; the expense is
      // already saved, so a failure there is reported (toast) without keeping
      // the form open.
      if (res.data && tags !== initialTags) failed(await FinanceService.SetExpenseTags(res.data.id, parseTags(tags)))
      if (res.data && note.trim() !== initialNote) failed(await FinanceService.SetExpenseNote(res.data.id, note))
      if (res.data && saveSplit) {
        const saved = splitting ? parts.map((p) => ({ category: p.category.trim(), amount: p.amount.trim() })) : []
        failed(await FinanceService.SetExpenseSplits(res.data.id, saved))
      }
      if (res.data && target.mode !== 'confirm' && (foreign || currency !== initialCurrency)) {
        failed(await FinanceService.SetExpenseCurrency(res.data.id, currency, foreign ? original : '', foreign ? rate : ''))
      }
      if (res.data && accountId !== initialAccount) failed(await FinanceService.SetExpenseAccount(res.data.id, accountId))
      if (res.data && deferring) failed(await FinanceService.DeferExpense(res.data.id, deferTo))
      if (target.mode === 'create') saveLastKind(kind, isCuotas ? String(cuotas) : loadLastKind().total)
      onSaved()
      onClose()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title={TITLES[target.mode]} onClose={onClose}>
      <form
        onSubmit={submit}
        // A required field left empty under a folded «Más opciones» could not be
        // shown by the browser: open it so the field gets its message.
        onInvalidCapture={(e) => {
          const fold = (e.target as HTMLElement).closest('details')
          if (fold) fold.open = true
        }}
        className="space-y-4"
        aria-describedby={error ? 'expense-form-error' : undefined}
      >
        {importItem && (
          <p className="rounded-lg bg-sunken px-3 py-2 text-sm text-fg-muted ring-1 ring-inset ring-line">
            Glosa del banco: <span className="font-mono text-fg">{importItem.description}</span> ·{' '}
            <span className="tabular-nums">{formatAmount(importItem.amount, importItem.currency)}</span>
            {importItem.installmentsTotal > 1 && <> en {importItem.installmentsTotal} cuotas</>}
            {importItem.installmentNumber > 1 && <> (el estado de cuenta cobra la cuota {importItem.installmentNumber})</>}
            {importItem.currency !== 'CLP' &&
              (importItem.suggestedAmountClp !== ''
                ? <> · ≈ {formatCLP(importItem.suggestedAmountClp)} al tipo de cambio de tu último pago en dólares; ajústalo si pagaste otro monto.</>
                : <> · Ingresa el monto en pesos: aún no hay un pago en dólares para estimarlo.</>)}
          </p>
        )}
        <Field label="Descripción">
          <input className={inputCls} value={description} onChange={(e) => setDescription(e.target.value)} autoFocus required />
        </Field>

        <div className="grid grid-cols-2 gap-3">
          <Field label="Tipo">
            <Select value={kind} onChange={(e) => setKind(e.target.value)}>
              <option value={KIND_CUOTAS}>En cuotas</option>
              <option value={KIND_UNICO}>Pago único</option>
            </Select>
          </Field>
          {isCuotas ? (
            <Field label="Cuotas totales">
              <input
                className={inputCls}
                type="number"
                inputMode="numeric"
                min={1}
                max={MAX_CUOTAS}
                step={1}
                value={total}
                aria-invalid={cuotas === null}
                onChange={(e) => setTotal(e.target.value)}
              />
            </Field>
          ) : (
            <Field label="Monto total">
              <MoneyInput value={amount} onChange={setAmount} placeholder="150000" required />
            </Field>
          )}
        </div>

        {isCuotas && (
          <Field label="Monto por cuota (mensual)">
            <MoneyInput value={amount} onChange={setAmount} placeholder="150000" required />
          </Field>
        )}

        {isCuotas && amount && cuotas !== null && (
          <p className="text-sm text-fg-muted">
            Total de la compra: <strong className="tabular-nums text-fg">{formatCLP(times(amount, cuotas))}</strong>{' '}
            <span className="text-fg-subtle">
              ({cuotas} × {formatCLP(amount)})
            </span>
          </p>
        )}

        <div className="grid grid-cols-2 gap-3">
          <Field label="Categoría" hint={splitting ? 'Dividido: cuenta la de la parte mayor.' : undefined}>
            <div className="flex items-center gap-2">
              {category !== '' && <LookIcon look={looks.byName(category)} size="md" />}
              <div className="min-w-0 flex-1">
                <Select value={category} onChange={(e) => setCategory(e.target.value)} disabled={splitting}>
                  <option value="">Sin categoría</option>
                  {categoryOptions.map((c) => (
                    <option key={c} value={c}>
                      {c}
                    </option>
                  ))}
                </Select>
              </div>
            </div>
          </Field>
          <Field label="Comercio">
            <Select value={merchant} onChange={(e) => pickMerchant(e.target.value)}>
              <option value="">Sin comercio</option>
              {merchantOptions.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </Select>
          </Field>
        </div>

        <div className="grid grid-cols-2 gap-3">
          <Field label="Tarjeta">
            <Select value={cardId} onChange={(e) => setCardId(e.target.value)}>
              <option value="">Sin tarjeta</option>
              {cards.map((c) => (
                <option key={c.id} value={String(c.id)}>
                  {c.name}
                </option>
              ))}
              {/* The expense's card went to the trash: keep it selectable so saving
                  does not silently move the expense off it (the backend accepts
                  keeping it, not charging new ones to it). */}
              {cardId !== '' && !selectedCard && <option value={cardId}>Tarjeta eliminada</option>}
            </Select>
          </Field>
          <Field label="Fecha de compra">
            <input className={inputCls} type="date" value={date} onChange={(e) => setDate(e.target.value)} required />
          </Field>
        </div>

        {firstPeriod && !(canDefer && deferred) && (
          <p className="text-xs text-fg-muted">
            Primera cuota en: <strong className="text-fg">{periodLabel(firstPeriod)}</strong>
            {statementPlaced && importItem.installmentNumber > 1 && (
              <> · según el estado de cuenta; las {importItem.installmentNumber - 1} cuotas anteriores quedan pagadas</>
            )}
          </p>
        )}

        <p className="text-xs text-fg-subtle">
          {isCuotas
            ? 'La cuota se factura cada mes (según el día de corte de la tarjeta) hasta completar el total.'
            : 'Pago único: se carga una sola vez en el mes de la compra.'}
          {target.mode === 'edit' && ' Las cuotas ya pagadas no cambian: el nuevo monto se aplica a las pendientes.'}
        </p>

        {/* What most purchases do not need, folded away; it opens by itself when
            something in it is set (an edit), and its summary says what is. */}
        <details open={moreInitiallyOpen} className="group rounded-lg ring-1 ring-inset ring-line">
          <summary className="flex cursor-pointer list-none items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium text-fg hover:bg-sunken">
            <ChevronRight aria-hidden="true" className="size-4 text-fg-subtle transition-transform group-open:rotate-90" />
            Más opciones
            {moreFilled.length > 0 && <span className="font-normal text-fg-muted">· {moreFilled.join(', ')}</span>}
          </summary>
          <div className="space-y-4 px-3 pt-1 pb-3">
            {target.mode !== 'confirm' && (
              <div className="space-y-2 rounded-lg bg-sunken p-3 ring-1 ring-inset ring-line">
                <div className="grid grid-cols-3 gap-3">
                  <Field label="Moneda">
                    <Select
                      value={currency}
                      onChange={(e) => {
                        setCurrency(e.target.value)
                        if (e.target.value === 'USD' && rate === '' && usdRate.data) setRate(usdRate.data)
                      }}
                    >
                      <option value="CLP">Pesos (CLP)</option>
                      <option value="USD">Dólares (USD)</option>
                      <option value="EUR">Euros (EUR)</option>
                    </Select>
                  </Field>
                  {foreign && (
                    <>
                      <Field label={`Total en ${currency}`}>
                        <input className={inputCls} inputMode="decimal" value={original} onChange={(e) => setOriginal(e.target.value)} placeholder="120.50" required />
                      </Field>
                      <Field label="Pesos por unidad">
                        <input className={inputCls} inputMode="decimal" value={rate} onChange={(e) => setRate(e.target.value)} placeholder="950" required />
                      </Field>
                    </>
                  )}
                </div>
                {foreign && (
                  <div className="flex flex-wrap items-center gap-2 text-xs text-fg-muted">
                    <span>
                      {toPesos(original, rate) !== '' ? <>≈ {formatCLP(toPesos(original, rate))} en total.</> : 'Indica el total y la tasa.'}
                      {currency === 'USD' && usdRate.data && <> Tu último pago en dólares fue a {usdRate.data}.</>}
                    </span>
                    <Button
                      variant="secondary"
                      size="sm"
                      disabled={toPesos(original, rate) === ''}
                      onClick={() => {
                        const pesos = toPesos(original, rate)
                        setAmount(isCuotas && cuotas !== null ? perInstallment(pesos, cuotas) : pesos)
                      }}
                    >
                      Usar como monto en pesos
                    </Button>
                  </div>
                )}
              </div>
            )}

            <div className="space-y-2">
              <label className="flex items-center gap-2 text-sm text-fg">
                <input type="checkbox" className="size-4 accent-accent" checked={splitting} onChange={(e) => toggleSplit(e.target.checked)} />
                Dividir entre categorías
              </label>
              {splitting && <SplitEditor parts={parts} onChange={editParts} total={purchaseTotal} categories={categoryOptions} />}
            </div>

            <Field label="Etiquetas (separadas por coma)">
              <input
                className={inputCls}
                value={tags}
                onChange={(e) => setTags(e.target.value)}
                placeholder="viaje, trabajo, deducible"
                list="expense-form-tag-options"
              />
              {/* Suggests the next tag after the last comma from the ones already in use. */}
              <datalist id="expense-form-tag-options">
                {(knownTags.data ?? []).map((t) => {
                  const done = tags.includes(',') ? tags.slice(0, tags.lastIndexOf(',') + 1) + ' ' : ''
                  return <option key={t.id} value={done + t.name} />
                })}
              </datalist>
            </Field>

            <Field label="Nota (opcional)" hint={`${[...note].length} de ${MAX_NOTE} caracteres. Se puede buscar.`}>
              <Textarea
                value={note}
                onChange={(e) => setNote(e.target.value)}
                maxLength={MAX_NOTE}
                placeholder="Regalo de cumpleaños, reembolsable por la empresa…"
              />
            </Field>

            <AccountSelect
              accounts={accounts}
              value={accountId}
              onChange={setAccountId}
              label="Cuenta"
              noneLabel={cardId !== '' ? 'La de la tarjeta' : 'Sin cuenta'}
            />

            {canDefer && billedIn !== null && (
              <div className="space-y-2">
                <label className="flex items-center gap-2 text-sm text-fg">
                  <input
                    type="checkbox"
                    className="size-4 accent-accent"
                    checked={deferred}
                    onChange={(e) => {
                      setDeferred(e.target.checked)
                      if (e.target.checked && deferTo === '') setDeferTo(shiftPeriod(billedIn, 1))
                    }}
                  />
                  El banco posterga la primera cuota
                </label>
                {deferred && (
                  <Field label="Primera cuota en" hint="Las cuotas siguen mes a mes desde ahí.">
                    <input type="month" className={inputCls} value={deferTo} min={billedIn} onChange={(e) => setDeferTo(e.target.value)} required />
                  </Field>
                )}
              </div>
            )}
          </div>
        </details>

        {importItem && (
          <div className="space-y-2 rounded-lg bg-sunken p-3 ring-1 ring-inset ring-line">
            <label className="flex items-center gap-2 text-sm text-fg">
              <input type="checkbox" className="size-4 accent-accent" checked={learnRule} onChange={(e) => setLearnRule(e.target.checked)} />
              Recordar comercio y categoría para glosas que empiecen con…
            </label>
            {learnRule && !ruleUseful && (
              <p className="text-xs text-caution-fg">Elige un comercio o una categoría para que la regla sugiera algo.</p>
            )}
            {learnRule && ruleUseful && (
              <Field label="Patrón de la glosa">
                <input
                  className={inputCls}
                  value={rulePattern}
                  onChange={(e) => setRulePattern(e.target.value)}
                  required
                  aria-describedby="rule-pattern-help"
                />
                <p id="rule-pattern-help" className="mt-1 text-xs text-fg-subtle">
                  Se ignoran mayúsculas, números y letras sueltas: «cruz verde» cubre «CRUZ VERDE L9093 CHILLAN C».
                </p>
              </Field>
            )}
          </div>
        )}

        {error && (
          <div id="expense-form-error">
            <Callout tone="negative" role="alert">
              {error}
            </Callout>
          </div>
        )}

        <div className="flex justify-end gap-2 pt-2">
          <Button variant="secondary" onClick={onClose}>
            Cancelar
          </Button>
          <Button type="submit" loading={busy}>
            {target.mode === 'edit' ? 'Guardar' : target.mode === 'confirm' ? 'Confirmar' : 'Agregar'}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
