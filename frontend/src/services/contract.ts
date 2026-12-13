// Hand-written mirror of the Go domain types and bound service surfaces
// (backend/finance, backend/users), field-by-field from their `json:` tags.
// The web build (--mode web) aliases '@/services/{finance,users,settings}' to
// '@/services/web/*', whose implementations must satisfy these contracts; the
// desktop build keeps using the Wails-generated bindings, which serialize to
// exactly these shapes. Dates are RFC3339/SQLite TIMESTAMP strings; money is
// always a decimal string (never a JS number).

export interface AppError {
  code: string
  message: string
}

export interface OpResult {
  error?: AppError | null
}

export interface Result<T> {
  data?: T | null
  error?: AppError | null
}

// ---------- finance models ----------

export interface Card {
  id: number
  userId: number
  name: string
  creditLimit: string
  billingDay: number
  lastDigits: string // last 4 digits, '' = not informed
  accountId: number | null // the account it is paid from
  paymentDay: number | null // day of the month its statement is paid; null = the month after its cutoff
  color: string // looks.json color key, '' = automatic
  createdAt: string
  deletedAt?: string | null
}

// Accounts (checking, savings, cash): a lens on the same ledger, with a
// balance each; the app's total balance does not change.
export interface Account {
  id: number
  userId: number
  name: string
  kind: string // 'corriente' | 'vista' | 'digital' (prepaid wallet: Mercado Pago…) | 'efectivo' | 'ahorro' | 'otra'
  openingBalance: string
  openingPeriod: string // YYYY-MM the balance counts from
  receivesSalary: boolean
  createdAt: string
}

export interface AccountView extends Account {
  startBalance: string // the month starts from it: the previous close (the real one where reconciled)
  balance: string // at the close of the month asked for (always the computed one)
  ingresos: string // that month
  gastos: string // that month
  transferIn: string // that month, from other own accounts (not income)
  transferOut: string // that month, to other own accounts (not spending)
  // The account's real balance at that month's close against the computed
  // one; null until the account is reconciled that month. From the next month
  // on, the balance starts from the real one.
  conciliacion: ReconciliationStatus | null
}

// How much a transfer moves each month: 'fixed' moves its amount;
// 'salary_rest' moves the month's salary minus its amount, which stays in the
// source account (the account the salary lands in).
export type TransferMode = 'fixed' | 'salary_rest'

// Money moved between two own accounts: neither spending nor income, so only
// the two accounts' balances move. One-off when endPeriod === startPeriod;
// every month from startPeriod when endPeriod is ''.
export interface Transfer {
  id: number
  userId: number
  fromAccountId: number
  toAccountId: number
  description: string
  mode: string // TransferMode (Go serializes a plain string)
  amount: string // salary_rest: what stays in the source account
  startPeriod: string // YYYY-MM
  endPeriod: string // YYYY-MM last month; '' = every month
  createdAt: string
}

export type TransferResult = Result<Transfer>

// What applying the suggested catalog added.
export interface CatalogSummary {
  categories: number
  merchants: number
  rules: number
}

export type CatalogResult = Result<CatalogSummary>

// What a card's statements billed up to a month and had not been paid by its
// close: a liability of the account that pays the card (its purchases leave
// that account in the month the statement is paid).
export interface CardOwed {
  cardId: number
  name: string
  owed: string
  paymentPeriod: string // YYYY-MM the earliest of it is paid
}

export interface AccountsSummary {
  accounts: AccountView[]
  unassignedIngresos: string // the month's income no account claims
  unassignedGastos: string
  cards: CardOwed[] // cards with something billed and not yet paid, by name
}

// The app's balance at a month's close as the bank shows it through the
// accounts: their real closing balances minus what the cards owed then. The
// accounts savings goals follow stay apart (their money is already Ahorro).
export interface AccountsClosing {
  complete: boolean // every account that counts is reconciled that month
  missing: string[] // accounts still to reconcile that month, by name
  accounts: string // Σ real closing balances outside savings goals
  cardsOwed: string
  total: string // accounts − cardsOwed
  saved: string // Σ balances of the accounts goals follow (left out)
  unassignedIngresos: string // the month's movements no account claims: not in the sum
  unassignedGastos: string
}

export type AccountsClosingResult = Result<AccountsClosing>

// Net worth at a month's close (backend/finance/networth.go):
// patrimonio = cuentas − deudaTarjetas − cuotasPorFacturar + porCobrar.
export interface NetWorthMonth {
  period: string
  cuentas: string // Σ account balances (the real one where reconciled), goal accounts included
  enMetas: string // part of cuentas in accounts a savings goal follows
  deudaTarjetas: string // card charges billed by the close, paid after it
  cuotasPorFacturar: string // cuotas of purchases made by the close, billed after it
  porCobrar: string // what others still owed at the close
  patrimonio: string
  conciliado: boolean // every open account has its real balance that month
}

export type NetWorthResult = Result<NetWorthMonth[]>

export interface AccountResult {
  data?: Account | null
  error?: AppError | null
}

export interface AccountsResult {
  data?: AccountsSummary | null
  error?: AppError | null
}

export interface Category {
  id: number
  userId: number
  name: string
  rollover: boolean // unspent budget carries into the next month
  icon: string // looks.json icon key, '' = automatic
  color: string // looks.json color key, '' = automatic
  createdAt: string
  deletedAt?: string | null
}

export interface Merchant {
  id: number
  userId: number
  name: string
  category: string // usual category (Apple → Tecnología); '' = none
  createdAt: string
  deletedAt?: string | null
}

export interface Income {
  id: number
  userId: number
  period: string
  description: string
  amount: string
  accountId: number | null // lands in this account
  createdAt: string
  deletedAt?: string | null
}

export interface Expense {
  id: number
  userId: number
  date: string
  description: string
  category: string
  merchant: string
  bankDescription: string // the bank's descriptor once merged with a bank movement ('' = none)
  note: string // the user's free text (SetExpenseNote); '' = none
  // A purchase in another currency: its pesos stay in installmentAmount (what
  // every total uses) plus the original total and the rate used.
  currency: string // 'CLP' unless bought in another currency
  originalAmount: string // total in `currency`; '' for CLP
  fxRate: string // pesos per unit of `currency`; '' for CLP
  cardId: number | null
  accountId: number | null // paid from this account (null = its card's, or none)
  kind: string
  installmentAmount: string
  installmentsTotal: number
  createdAt: string
  deletedAt?: string | null
}

export interface Installment {
  id: number
  userId: number
  expenseId: number
  number: number
  total: number
  period: string
  amount: string
  status: string
  paidAt: string | null
  expense?: Expense | null
}

// A month's salary: the one confirmed for it or, without one, the base salary
// in effect (expected).
export interface PeriodSalary {
  userId: number
  period: string
  amount: string
  expected: boolean // the base salary, not confirmed for the month
}

// The base salary in effect at a month: expected every month from
// effectiveFrom on until a later one takes over or it ends.
export interface BaseSalary {
  effectiveFrom: string // YYYY-MM
  amount: string
}

export type BaseSalaryResult = Result<BaseSalary>

export interface FixedExpense {
  id: number
  userId: number
  description: string
  category: string
  cardId: number | null
  accountId: number | null // paid from this account (wins over its card's); null = its card's, or none
  startPeriod: string
  endPeriod: string
  intervalMonths: number // bills every N months from startPeriod (1, 2, 3, 4, 6, 12)
  currency: string // 'CLP' | 'UF': currency of its amounts
  dueDay: number | null // day of the month it falls due (1–31; null = no reminder)
  createdAt: string
  deletedAt?: string | null
}

// A payment coming up (or just missed) that is still unpaid: a card's
// statement ("pagar hasta") or a fixed expense with a due day.
export interface Due {
  kind: string // 'tarjeta' | 'fijo'
  refId: number // card id | fixed expense id
  label: string
  period: string // YYYY-MM billed
  dueDate: string // YYYY-MM-DD
  amount: string // still pending, in pesos
  overdue: boolean
}

export interface DuesResult {
  data?: Due[] | null
  error?: AppError | null
}

export interface FixedExpenseView extends FixedExpense {
  currentAmount: string // in its currency
  currentAmountClp: string // the same in pesos (UF at the month's value)
  nextPeriod: string // next month it bills ('' when it has ended)
  cardName: string
  active: boolean
}

// One month's UF value (pesos per UF on day 1), as downloaded by lib/uf.ts.
export interface UFValueInput {
  period: string // YYYY-MM
  value: string
}

export interface Movimiento {
  source: string
  installmentId: number
  expenseId: number
  fixedId: number | null
  refundId: number | null // set only for refunds (negative amount)
  description: string
  bankDescription: string // the bank's descriptor of a cuota's expense once merged ('' otherwise)
  note: string // a cuota's expense note ('' otherwise)
  // The amount's share per category when the expense is split between
  // categories (SetExpenseSplits); [] otherwise.
  splits: CategoryTotal[]
  currency: string // a cuota's expense bought in another currency; '' for pesos
  originalAmount: string // that purchase's total in `currency`; '' for pesos
  category: string
  merchant: string
  cardId: number | null
  cardName: string
  kind: string
  number: number
  total: number
  amount: string
  status: string
  date: string | null
  ufAmount: string | null // the charge in UF when priced in UF (amount is its peso conversion)
  estimado: boolean // amount rests on an estimated UF value
  // A cuota of a plan (total > 1): what its cuotas billed up to this month add
  // up to, what the later ones will, and how many those are (null / 0
  // otherwise). By month, not by paid status: a prepaid plan is all "so far".
  soFar: string | null
  remaining: string | null
  remainingCount: number
  tags: string[] // tags of the expense behind a cuota
  references: string[] // the bank's codes for that expense, one per statement that reported it
  fromEmail: boolean // a purchase email added or completed that expense on its own (desktop mail reader)
}

export interface CategoryTotal {
  category: string
  total: string
}

// One part of a split expense as the form sends it (amount: decimal string).
export interface SplitInput {
  category: string
  amount: string
}

export interface CardDebt {
  card: Card
  gastoMes: string
  cupoUsado: string
  cupoDisponible: string
}

export interface MonthlySummary {
  period: string
  salary: string // the confirmed one, or the expected base salary
  salaryExpected: boolean // salary is the base salary, not confirmed for the month
  extras: string
  ingresos: string
  acumulado: string
  disponible: string
  gastos: string
  pendiente: string
  pagado: string
  ahorro: string // savings contributions of the month (leave disponible, not gastos)
  balance: string // disponible − gastos − ahorro
  alcanza: boolean
  porCategoria: CategoryTotal[]
  porTarjeta: CardDebt[]
  movimientos: Movimiento[]
  incomes: Income[]
  // Only categories with a cap in effect this month.
  presupuestos: BudgetStatus[]
  // The reconciled month the carried balance starts from ('' = the whole history).
  acumuladoDesde: string
  // This month's real closing balance against the computed one; null until reconciled.
  conciliacion: ReconciliationStatus | null
}

// Reconciliation: the real account balance at the close of a month (may be negative).
export interface Reconciliation {
  id: number
  userId: number
  period: string // YYYY-MM of the close
  amount: string
  createdAt: string
  updatedAt: string
}

export interface ReconciliationStatus {
  saldoReal: string
  calculado: string // the month's balance
  diferencia: string // saldoReal − calculado (negative: money is missing)
}

export interface BudgetStatus {
  categoryId: number
  category: string
  budget: string
  carried: string // unspent budget brought from earlier months (rollover categories)
  spent: string
  remaining: string // budget + carried − spent; negative when over budget
  over: boolean
  near: boolean // spent 80 % or more of the cap, without exceeding it
}

export interface CategoryBudgetView {
  categoryId: number
  category: string
  amount: string
  effectiveFrom: string // YYYY-MM
  rollover: boolean // unspent budget carries into the next month
}

export interface YearMonth {
  period: string
  ingresos: string
  gastos: string
  ahorro: string
  balance: string // ingresos − gastos − ahorro
  saldo: string
  alcanza: boolean
  conciliado: boolean // saldo is the reconciled real balance, not a sum
}

export interface YearSummary {
  year: number
  months: YearMonth[]
  porCategoria: CategoryTotal[]
  categoriaMeses: CategoryYearRow[]
  totalIngresos: string
  totalGastos: string
  totalAhorro: string
  totalBalance: string
}

// One category's spending per month of a year: months has 12 entries (Jan first).
export interface CategoryYearRow {
  category: string
  months: string[]
  total: string
}

export interface ForecastMonth {
  period: string
  cuotas: string
  fijos: string
  comprometido: string
  ahorro: string // savings contributions already registered for the month
  ingresos: string
  ingresoEstimado: boolean // no salary saved: the last known one is reused
  libre: string // ingresos − comprometido − ahorro + refunds already recorded
  saldoProyectado: string
}

// ---------- savings goals ----------

export interface SavingsGoal {
  id: number
  userId: number
  name: string
  targetAmount: string
  targetPeriod: string // YYYY-MM, '' = no target month
  icon: string // looks.json icon key, '' = automatic
  // The savings account it follows: it holds that account's balance and the
  // transfers into it are each month's Ahorro. null = contributions by hand.
  accountId: number | null
  createdAt: string
  deletedAt?: string | null
}

export interface SavingsContribution {
  id: number
  userId: number
  goalId: number
  period: string
  amount: string
  createdAt: string
}

export interface SavingsGoalView extends SavingsGoal {
  saved: string
  remaining: string
  monthsLeft: number
  monthlyNeeded: string // 0 without target month, once reached, or when it passed
  overdue: boolean // past its target month and still short
  contributions: SavingsContribution[] // newest first; withdrawals are negative
}

// ---------- spending trend ----------

export interface TrendMonth {
  period: string
  gastos: string
}

export interface CategoryTrend {
  category: string
  current: string
  previous: string
  average: string // average of the window's earlier months (rounded)
}

export interface SpendingTrend {
  months: TrendMonth[] // oldest first, the selected month last
  current: string
  previous: string
  average: string
  categories: CategoryTrend[] // by current spend, descending
}

// ---------- recurring detection ----------

export interface RecurringSuggestion {
  description: string
  merchant: string
  category: string
  cardId: number | null
  amount: string // most recent amount
  periods: string[] // months it appeared in (ascending)
  nextPeriod: string
}

// ---------- export (reports) ----------

export type ExportColumnKind = 'text' | 'money' | 'int'

export interface ExportColumn {
  title: string
  kind: ExportColumnKind
}

// Cells are strings; money cells hold decimal strings.
export interface ExportTable {
  sheet: string
  columns: ExportColumn[]
  rows: string[][]
}

// Empty strings / null mean "any"; the period range matches expenses with at
// least one installment inside it.
export interface ExpenseFilter {
  text: string
  category: string
  tag: string // tag name, any case; '' = any
  cardId: number | null
  fromPeriod: string
  toPeriod: string
  limit: number // 0 = default (50), max 200
  offset: number
}

export interface ExpenseHit {
  expense: Expense
  cardName: string
  firstPeriod: string
  lastPeriod: string
  total: string
  paidCount: number
  tags: string[]
  references: string[] // the bank's codes for it, one per statement
  splits: SplitInput[] // its parts when divided between categories; [] otherwise
}

export type ExpenseSplitsResult = Result<SplitInput[]>

export interface ExpenseSearch {
  items: ExpenseHit[]
  count: number
  sum: string // Σ total of every match, not only this page
}

// Tag: a label across categories (viaje, trabajo, deducible).
export interface Tag {
  id: number
  userId: number
  name: string
  createdAt: string
}

export interface TagView extends Tag {
  count: number // live expenses carrying it
}

// ---------- import inbox ----------

// 'email' is legacy and read-only: the bank-alert mail sync (v0.3–v0.9) staged
// it; old items still carry it and still reconcile with statement lines, but
// nothing produces new ones.
export type ImportSource = 'email' | 'pdf_account' | 'pdf_card' | 'csv'
export type ImportStatus = 'pendiente' | 'confirmado' | 'descartado' | 'conciliado'
// '' = no hint; card_payment warns before counting card purchases twice.
export type ImportHint = '' | 'card_payment' | 'transfer'

export interface ImportItem {
  id: number
  userId: number
  source: string // ImportSource (Go serializes a plain string)
  issuer: string
  date: string // YYYY-MM-DD
  description: string // the bank's descriptor, verbatim
  amount: string
  currency: string
  cardLastDigits: string
  installmentsTotal: number
  hint: string // ImportHint
  status: string // ImportStatus
  reference: string // the bank's operation code as printed ('' = none): proof for a dispute
  expenseId: number | null
  matchedItemId: number | null
  createdAt: string
  // Card-statement items carry what the bank already knows about them.
  kind: string // 'gasto' | 'abono' (a credit, confirmed as an extra income)
  statementLineId: number | null
  installmentNumber: number // cuota n of installmentsTotal on the statement
  installmentAmount: string // the bank's exact cuota; '' = unknown
  firstPeriod: string // YYYY-MM of cuota 1; '' = derived from the date
  incomeId: number | null
  // A charge linked to a fixed expense marks that month of it as paid.
  fixedExpenseId: number | null
  fixedPeriod: string // YYYY-MM marked paid; '' = not linked
  refundId: number | null // a credit confirmed as the refund of an expense
  // One leg of a transfer between own accounts: neither spending nor income.
  transferId: number | null
  transferPeriod: string // YYYY-MM of that transfer; '' = not linked
  aiCategory: string // the category the AI chose for a purchase email ('' = none)
}

export interface ImportItemView extends ImportItem {
  cardId: number | null // card resolved from cardLastDigits
  cardName: string
  rulePattern: string // '' = no rule applies
  suggestedMerchant: string
  suggestedCategory: string
  suggestedPattern: string
  duplicateExpenseId: number | null // live expense that looks like the same purchase
  duplicateDescription: string
  duplicateDate: string // YYYY-MM-DD the user gave that expense (the bank's replaces it on merge)
  matchedSource: string // for conciliado items: the other sighting
  matchedDate: string
  suggestedAmountClp: string // USD items: CLP at the rate of the last USD-debt payment; '' = unknown
  // A pending charge that looks like a fixed expense's monthly bill.
  suggestedFixedId: number | null
  suggestedFixedDescription: string
  suggestedFixedPeriod: string
  // A pending bank credit that looks like the refund of a recent purchase.
  suggestedRefundExpenseId: number | null
  suggestedRefundDescription: string
  // A pending movement that looks like one leg of a transfer between own
  // accounts (same amount, that month): LinkImportItemToTransfer confirms it.
  suggestedTransferId: number | null
  suggestedTransferDescription: string
  suggestedTransferPeriod: string
  // A pending movement that looks like one already imported from another
  // format or bank label: flagged only, never removed on its own.
  duplicateItemId: number | null
  duplicateItemSource: string
  duplicateItemStatus: string
  duplicateItemDescription: string
  reopenable: boolean // confirmed item whose expense/income went to the trash
}

// Refund: money returned for an expense; lowers the gastos of the month it arrives in.
export interface Refund {
  id: number
  userId: number
  expenseId: number
  period: string // YYYY-MM it arrived in
  amount: string // positive
  description: string
  createdAt: string
}

// The part of an expense someone else owes (a split bill). Settling it records
// a refund of the expense in the month the money arrives.
export interface Receivable {
  id: number
  userId: number
  expenseId: number
  person: string
  amount: string // positive
  refundId: number | null // null = still owed
  createdAt: string
}

export interface ReceivableView extends Receivable {
  expenseDescription: string
  expenseDate: string // YYYY-MM-DD
  settledPeriod: string // YYYY-MM; '' = still owed
}

export interface FxRateResult {
  data: string // CLP per USD from the last international card payment; '' = none known
  error?: AppError | null
}

export interface ReceivableResult {
  data?: Receivable | null
  error?: AppError | null
}

export interface ReceivablesResult {
  data?: ReceivableView[] | null
  error?: AppError | null
}

export interface MerchantRule {
  id: number
  userId: number
  pattern: string
  merchant: string
  category: string
  createdAt: string
}

// One movement as a parser extracted it. account/reference only feed the
// deduplication key; amount is a positive decimal string.
export interface ImportCandidate {
  date: string // YYYY-MM-DD
  description: string
  amount: string
  currency: string // '' = CLP
  cardLastDigits: string
  account: string
  reference: string
  installmentsTotal: number // < 1 = 1
  hint: string // ImportHint
  // Optional, set by card statements.
  kind?: string // '' = gasto
  installmentNumber?: number
  installmentAmount?: string
  firstPeriod?: string
}

export interface ImportBatch {
  source: string // ImportSource
  issuer: string
  items: ImportCandidate[]
}

export interface StageSummary {
  added: number
  duplicates: number
  reconciled: number
}

// ---------- card statements ----------

// A credit-card statement exactly as the bank issued it. Money is a decimal
// string (payments/credits negative); rates are percentages ("2.56").
export interface CardStatement {
  id: number
  userId: number
  cardId: number | null
  issuer: string
  kind: string // 'nacional' | 'internacional'
  currency: string // 'CLP' | 'USD'
  cardLastDigits: string
  statementDate: string
  period: string // YYYY-MM billed
  periodFrom: string
  periodTo: string
  dueDate: string
  previousPeriodFrom: string
  previousPeriodTo: string
  nextPeriodFrom: string
  nextPeriodTo: string
  creditLimit: string
  creditUsed: string
  creditAvailable: string
  cashLimit: string
  cashUsed: string
  cashAvailable: string
  previousBalanceStart: string
  previousBilled: string
  previousPaid: string
  previousBalanceEnd: string
  transferFromNational: string
  totalOperations: string
  voluntaryProducts: string
  chargesNet: string
  totalBilled: string
  minimumPayment: string
  prepaymentCost: string
  automaticCharge: string
  unbilledBalance: string
  rateRevolving: string
  rateInstallments: string
  rateCashAdvance: string
  caeRevolving: string
  caeInstallments: string
  caeCashAdvance: string
  caePrepayment: string
  lateInterestRate: string
  fxRate: string // CLP per USD implied by the payment of the USD debt
  fileHash: string
  importedAt: string
}

export interface CardStatementLine {
  id: number
  userId: number
  statementId: number
  position: number
  section: string // 'pago' | 'compra' | 'voluntario' | 'cargo' | 'abono' | 'diferida' (cuotas 00/N, billed from next period)
  place: string
  city: string
  country: string
  operationDate: string
  reference: string
  description: string
  interestRate: string
  operationAmount: string
  totalAmount: string
  installmentNumber: number
  installmentsTotal: number
  installmentAmount: string // charged this period
  originAmount: string
  importItemId: number | null
  installmentId: number | null
}

export interface CardStatementScheduleEntry {
  id: number
  statementId: number
  period: string
  amount: string
}

// What the frontend parser extracts: money as decimal strings ('' = 0).
export interface CardStatementLineInput {
  section: string
  place: string
  city: string
  country: string
  operationDate: string // YYYY-MM-DD
  reference: string
  description: string
  interestRate: string
  operationAmount: string
  totalAmount: string
  installmentNumber: number
  installmentsTotal: number
  installmentAmount: string
  originAmount: string
}

export interface ScheduleInput {
  period: string
  amount: string
}

export interface CardStatementInput {
  issuer: string
  kind: string
  currency: string
  cardLastDigits: string
  statementDate: string
  periodFrom: string
  periodTo: string
  dueDate: string
  previousPeriodFrom: string
  previousPeriodTo: string
  nextPeriodFrom: string
  nextPeriodTo: string
  creditLimit: string
  creditUsed: string
  creditAvailable: string
  cashLimit: string
  cashUsed: string
  cashAvailable: string
  previousBalanceStart: string
  previousBilled: string
  previousPaid: string
  previousBalanceEnd: string
  transferFromNational: string
  totalOperations: string
  voluntaryProducts: string
  chargesNet: string
  totalBilled: string
  minimumPayment: string
  prepaymentCost: string
  automaticCharge: string
  unbilledBalance: string
  rateRevolving: string
  rateInstallments: string
  rateCashAdvance: string
  caeRevolving: string
  caeInstallments: string
  caeCashAdvance: string
  caePrepayment: string
  lateInterestRate: string
  fileHash: string
  lines: CardStatementLineInput[]
  schedule: ScheduleInput[]
}

export interface CardStatementImport {
  statementId: number
  alreadyImported: boolean
  added: number
  duplicates: number
  reconciled: number
  linkedInstallments: number // cuotas continuing expenses already in the app
  merged: number // purchases the user had entered by hand, completed with the bank's facts
  paymentsMatched: number // cartola card payments this statement accounts for
}

// A statement compared with the app (appCharges null: card not linked, or USD).
export interface CardStatementView extends CardStatement {
  cardName: string
  bankCharges: string
  bankCredits: string
  appCharges: string | null
  pendingItems: number
}

export interface CardStatementLineView extends CardStatementLine {
  itemStatus: string
  expenseId: number | null
  expenseDescription: string
  redeemedPurchase: string
}

export interface CardStatementDetail {
  statement: CardStatementView
  lines: CardStatementLineView[]
  schedule: CardStatementScheduleEntry[]
}

export interface TrashItem {
  type: string
  id: number
  description: string
  amount?: string | null
  period?: string
  deletedAt: string
}

// ---------- result aliases (named like the Go structs / generated bindings) ----------

export type CardResult = Result<Card>
export type CategoryResult = Result<Category>
export type MerchantResult = Result<Merchant>
export type IncomeResult = Result<Income>
export type ExpenseResult = Result<Expense>
export type SalaryResult = Result<PeriodSalary>
export type FixedExpenseResult = Result<FixedExpense>
export type MonthlySummaryResult = Result<MonthlySummary>
export type YearSummaryResult = Result<YearSummary>
export type TrashResult = Result<TrashItem[]>
export type CategoryBudgetsResult = Result<CategoryBudgetView[]>
export type ForecastResult = Result<ForecastMonth[]>

// A forecast month plus what usually happens on top of the committed
// (backend/finance/cashflow.go).
export interface CashFlowMonth extends ForecastMonth {
  gastoVariable: string // estimated one-off spending still to come that month
  porCobrar: string // pending receivables expected back that month
  saldoEstimado: string // saldoProyectado − variable spending + receivables (restarts at a reconciled close)
}

export interface VariableEstimate {
  average: string // per month
  from: string // the months averaged ('' when there is no history)
  to: string
  months: number
}

export interface CashFlow {
  months: CashFlowMonth[]
  variable: VariableEstimate
  porCobrar: string // every pending receivable
  porCobrarEn: string // the month they count in ('' = outside the horizon)
}

export type CashFlowResult = Result<CashFlow>

// A purchase in cuotas still billing after a month (backend/finance/plans.go).
// By month, not by paid status.
export interface InstallmentPlan {
  expenseId: number
  description: string
  merchant: string
  category: string
  cardId: number | null
  cardName: string
  total: number // cuotas of the plan
  remainingCount: number // cuotas billed after the month
  remaining: string // what those add up to
  monthly: string // the next of them
  lastPeriod: string // the month of its last cuota
}

export interface PlanMonth {
  period: string
  amount: string // what the plans bill that month
}

export interface InstallmentPlans {
  plans: InstallmentPlan[] // the one ending first first
  months: PlanMonth[] // every month from the next one to the last cuota
  remaining: string
}

export type InstallmentPlansResult = Result<InstallmentPlans>
export type ExpenseSearchResult = Result<ExpenseSearch>
export type SavingsGoalResult = Result<SavingsGoal>
export type SavingsContributionResult = Result<SavingsContribution>
export type SpendingTrendResult = Result<SpendingTrend>
export type RecurringResult = Result<RecurringSuggestion[]>
export type StageResult = Result<StageSummary>
export type ImportItemsResult = Result<ImportItemView[]>
export type CardStatementImportResult = Result<CardStatementImport>
export type CardStatementsResult = Result<CardStatementView[]>
export type CardStatementDetailResult = Result<CardStatementDetail>
export type ReconciliationResult = Result<Reconciliation>
export type RefundResult = Result<Refund>

// ---------- users ----------

export interface User {
  id: number
  name: string
  createdAt: string
  deletedAt?: string | null
}

export type UserResult = Result<User>

// ---------- bound service surfaces ----------

export interface FinanceServiceContract {
  GetSalary(period: string): Promise<SalaryResult>
  SetSalary(period: string, amount: string): Promise<SalaryResult>
  DeleteSalary(period: string): Promise<OpResult>
  GetBaseSalary(period: string): Promise<BaseSalaryResult>
  SetBaseSalary(fromPeriod: string, amount: string): Promise<OpResult>
  EndBaseSalary(fromPeriod: string): Promise<OpResult>

  ListCards(): Promise<Card[]>
  CreateCard(name: string, creditLimit: string, billingDay: number, lastDigits: string): Promise<CardResult>
  UpdateCard(id: number, name: string, creditLimit: string, billingDay: number, lastDigits: string): Promise<CardResult>
  DeleteCard(id: number): Promise<OpResult>
  RestoreCard(id: number): Promise<OpResult>

  ListCategories(): Promise<Category[]>
  CreateCategory(name: string): Promise<CategoryResult>
  UpdateCategory(id: number, name: string): Promise<CategoryResult>
  DeleteCategory(id: number): Promise<OpResult>
  RestoreCategory(id: number): Promise<OpResult>

  ListMerchants(): Promise<Merchant[]>
  CreateMerchant(name: string): Promise<MerchantResult>
  UpdateMerchant(id: number, name: string): Promise<MerchantResult>
  DeleteMerchant(id: number): Promise<OpResult>
  RestoreMerchant(id: number): Promise<OpResult>
  // A merchant's usual category ('' = none), proposed by the expense form and imports.
  SetMerchantCategory(merchantID: number, category: string): Promise<OpResult>
  // Adds the suggested Chilean catalog (categories, merchants, import rules) the profile lacks.
  ApplyCatalog(): Promise<CatalogResult>

  ListIncomes(period: string): Promise<Income[]>
  CreateIncome(period: string, description: string, amount: string): Promise<IncomeResult>
  DeleteIncome(id: number): Promise<OpResult>
  RestoreIncome(id: number): Promise<OpResult>

  ListExpenses(period: string): Promise<Expense[]>
  CreateExpense(
    dateStr: string, description: string, category: string, merchant: string,
    cardID: number | null, kind: string, installmentAmount: string, installmentsTotal: number,
  ): Promise<ExpenseResult>
  UpdateExpense(
    id: number, dateStr: string, description: string, category: string, merchant: string,
    cardID: number | null, kind: string, installmentAmount: string, installmentsTotal: number,
  ): Promise<ExpenseResult>
  DeleteExpense(id: number): Promise<OpResult>
  RestoreExpense(id: number): Promise<OpResult>
  SetInstallmentPaid(id: number, paid: boolean): Promise<OpResult>
  SetInstallmentAmount(id: number, amount: string): Promise<OpResult>
  PrepayExpense(expenseID: number, period: string): Promise<OpResult>
  DeferExpense(expenseID: number, period: string): Promise<OpResult>
  SetExpenseCurrency(expenseID: number, currency: string, originalAmount: string, fxRate: string): Promise<OpResult>
  ListAccounts(period: string): Promise<AccountsResult>
  CreateAccount(name: string, kind: string, openingBalance: string, openingPeriod: string, receivesSalary: boolean): Promise<AccountResult>
  UpdateAccount(
    id: number,
    name: string,
    kind: string,
    openingBalance: string,
    openingPeriod: string,
    receivesSalary: boolean,
  ): Promise<AccountResult>
  DeleteAccount(id: number): Promise<OpResult>
  SetExpenseAccount(expenseID: number, accountID: number | null): Promise<OpResult>
  SetIncomeAccount(incomeID: number, accountID: number | null): Promise<OpResult>
  SetCardAccount(cardID: number, accountID: number | null): Promise<OpResult>
  SetCardPaymentDay(cardID: number, day: number | null): Promise<OpResult>
  SetFixedExpenseAccount(fixedExpenseID: number, accountID: number | null): Promise<OpResult>
  ListTransfers(): Promise<Transfer[]>
  CreateTransfer(
    fromAccountID: number,
    toAccountID: number,
    description: string,
    mode: string,
    amount: string,
    startPeriod: string,
    monthly: boolean,
  ): Promise<TransferResult>
  UpdateTransfer(
    id: number,
    fromAccountID: number,
    toAccountID: number,
    description: string,
    mode: string,
    amount: string,
  ): Promise<TransferResult>
  ChangeTransferFrom(
    id: number,
    fromAccountID: number,
    toAccountID: number,
    description: string,
    mode: string,
    amount: string,
    period: string,
  ): Promise<TransferResult>
  EndTransfer(id: number, lastPeriod: string): Promise<OpResult>
  DeleteTransfer(id: number): Promise<OpResult>
  SetAccountReconciliation(accountID: number, period: string, balance: string): Promise<OpResult>
  DeleteAccountReconciliation(accountID: number, period: string): Promise<OpResult>
  AccountsClosing(period: string): Promise<AccountsClosingResult>
  NetWorthHistory(fromPeriod: string, toPeriod: string): Promise<NetWorthResult>
  LatestFxRate(): Promise<FxRateResult>
  CreateRefund(expenseID: number, period: string, amount: string, description: string): Promise<RefundResult>
  CreateReceivable(expenseID: number, person: string, amount: string): Promise<ReceivableResult>
  SettleReceivable(id: number, period: string): Promise<ReceivableResult>
  DeleteReceivable(id: number): Promise<OpResult>
  ListReceivables(): Promise<ReceivablesResult>
  DeleteRefund(id: number): Promise<OpResult>

  ListFixedExpenses(): Promise<FixedExpenseView[]>
  CreateFixedExpense(
    description: string, category: string, cardID: number | null, startPeriod: string, amount: string,
    intervalMonths: number, currency: string,
  ): Promise<FixedExpenseResult>
  UpdateFixedExpense(
    id: number, description: string, category: string, cardID: number | null,
  ): Promise<FixedExpenseResult>
  SetFixedExpenseAmount(id: number, fromPeriod: string, amount: string): Promise<OpResult>
  EndFixedExpense(id: number, fromPeriod: string): Promise<OpResult>
  SetFixedExpenseDueDay(id: number, day: number | null): Promise<OpResult>
  UpcomingDues(today: string, days: number): Promise<DuesResult>
  DeleteFixedExpense(id: number): Promise<OpResult>
  RestoreFixedExpense(id: number): Promise<OpResult>
  SetFixedExpensePaid(id: number, period: string, paid: boolean): Promise<OpResult>
  UFMonthsNeeded(): Promise<string[]>
  SetUFValues(values: UFValueInput[]): Promise<OpResult>

  MonthlySummary(period: string): Promise<MonthlySummaryResult>
  YearSummary(year: number): Promise<YearSummaryResult>
  CommitmentsForecast(fromPeriod: string, months: number): Promise<ForecastResult>
  CashFlowForecast(fromPeriod: string, months: number): Promise<CashFlowResult>
  ActiveInstallmentPlans(period: string): Promise<InstallmentPlansResult>

  SetReconciliation(period: string, amount: string): Promise<ReconciliationResult>
  DeleteReconciliation(period: string): Promise<OpResult>

  SetCategoryBudget(categoryID: number, fromPeriod: string, amount: string): Promise<OpResult>
  RemoveCategoryBudget(categoryID: number, fromPeriod: string): Promise<OpResult>
  SetCategoryRollover(categoryID: number, on: boolean): Promise<OpResult>
  ListCategoryBudgets(period: string): Promise<CategoryBudgetsResult>
  // Personalization: keys of backend/finance/looks.json, '' = automatic.
  SetCategoryLook(categoryID: number, icon: string, color: string): Promise<OpResult>
  SetCardColor(cardID: number, color: string): Promise<OpResult>
  SetSavingsGoalIcon(goalID: number, icon: string): Promise<OpResult>
  SetSavingsGoalAccount(goalID: number, accountID: number | null): Promise<OpResult>

  SearchExpenses(filter: ExpenseFilter): Promise<ExpenseSearchResult>

  SetExpenseTags(expenseID: number, names: string[]): Promise<OpResult>
  SetExpenseNote(expenseID: number, note: string): Promise<OpResult>
  // Divides an expense between 2–10 categories whose amounts add up to its
  // total; [] undoes the split. The expense takes its largest part's category.
  SetExpenseSplits(expenseID: number, parts: SplitInput[]): Promise<OpResult>
  GetExpenseSplits(expenseID: number): Promise<ExpenseSplitsResult>
  ListTags(): Promise<TagView[]>
  RenameTag(id: number, name: string): Promise<OpResult>
  DeleteTag(id: number): Promise<OpResult>

  ListSavingsGoals(): Promise<SavingsGoalView[]>
  CreateSavingsGoal(name: string, targetAmount: string, targetPeriod: string): Promise<SavingsGoalResult>
  UpdateSavingsGoal(id: number, name: string, targetAmount: string, targetPeriod: string): Promise<SavingsGoalResult>
  DeleteSavingsGoal(id: number): Promise<OpResult>
  RestoreSavingsGoal(id: number): Promise<OpResult>
  AddSavingsContribution(goalID: number, period: string, amount: string): Promise<SavingsContributionResult>
  WithdrawSavings(goalID: number, period: string, amount: string): Promise<SavingsContributionResult>
  DeleteSavingsContribution(id: number): Promise<OpResult>

  SpendingTrend(period: string, months: number): Promise<SpendingTrendResult>
  DetectRecurring(period: string): Promise<RecurringResult>

  StageImport(batch: ImportBatch): Promise<StageResult>
  ListImportItems(status: string): Promise<ImportItemsResult>
  ConfirmImportItem(
    id: number, dateStr: string, description: string, category: string, merchant: string,
    cardID: number | null, kind: string, installmentAmount: string, installmentsTotal: number,
    rulePattern: string,
  ): Promise<ExpenseResult>
  LinkImportItem(id: number, expenseID: number): Promise<OpResult>
  LinkImportItemToFixed(id: number, fixedID: number, period: string): Promise<OpResult>
  LinkImportItemToTransfer(id: number, transferID: number, period: string): Promise<OpResult>
  DiscardImportItem(id: number): Promise<OpResult>
  RestoreImportItem(id: number): Promise<OpResult>
  ListMerchantRules(): Promise<MerchantRule[]>
  DeleteMerchantRule(id: number): Promise<OpResult>
  ConfirmImportItemAsIncome(id: number, period: string, description: string, amount: string): Promise<IncomeResult>
  ConfirmImportItemAsRefund(id: number, expenseID: number, period: string, amount: string): Promise<RefundResult>

  ImportCardStatement(input: CardStatementInput): Promise<CardStatementImportResult>
  ListCardStatements(period: string): Promise<CardStatementsResult>
  GetCardStatement(id: number): Promise<CardStatementDetailResult>
  DeleteCardStatement(id: number): Promise<OpResult>

  ListTrash(): Promise<TrashResult>
  PurgeTrashItem(itemType: string, id: number): Promise<OpResult>
  EmptyTrash(): Promise<OpResult>
}

// ---------- settings (desktop-native; the web build answers with WEB_ONLY errors) ----------

export interface SettingsState {
  dbFolder: string
  driveConnected: boolean
  driveEmail: string
  driveFolderName: string
  clientIdConfigured: boolean
  backupOnClose: boolean
  lastBackup: string | null // RFC3339
  backupLocalDir: string
}

export type StateResult = Result<SettingsState>

export interface ChooseFolderResult {
  canceled?: boolean
  path?: string
  source?: string // where a downloaded backup came from (Drive: device and date)
  error?: AppError | null
}

export interface ApplyFolderResult {
  needsRestart?: boolean
  path?: string
  error?: AppError | null
}

export interface BackupInfo {
  uploaded: boolean
}

export type BackupResult = Result<BackupInfo>

// A restorable backup on this computer (desktop).
export interface BackupFile {
  path: string
  kind: string // respaldo | antes-de-migrar | antes-de-restaurar | anterior
  at: string // RFC3339 (file time)
  size: number // bytes
}

export type BackupFilesResult = Result<BackupFile[]>

// What a backup holds, shown before the user confirms a restore.
export interface BackupSummary {
  profiles: number
  expenses: number
  incomes: number
  firstPeriod: string // YYYY-MM; '' when it has no movements
  lastPeriod: string
  migrations: number // schema updates applied to bring it up to date
  // How it relates to the data here: 'igual' | 'mas-nueva' | 'mas-antigua' |
  // 'divergente' (backend/shared/db/syncstate.go); '' when not compared.
  sync: string
}

export type InspectResult = Result<BackupSummary>

export interface Restored {
  summary: BackupSummary
  safetyCopy: string // the data replaced, kept here to undo
}

export type RestoreResult = Result<Restored>

export interface SettingsServiceContract {
  GetState(): Promise<StateResult>
  ChooseDBFolder(): Promise<ChooseFolderResult>
  ApplyDBFolder(path: string): Promise<ApplyFolderResult>
  ConnectDrive(): Promise<OpResult>
  DisconnectDrive(): Promise<OpResult>
  SetDriveFolderName(name: string): Promise<OpResult>
  SetOAuthClient(clientID: string, clientSecret: string): Promise<OpResult>
  SetBackupOnClose(enabled: boolean): Promise<OpResult>
  BackupNow(): Promise<BackupResult>
  ListBackups(): Promise<BackupFilesResult>
  ChooseBackupFile(): Promise<ChooseFolderResult>
  DownloadDriveBackup(): Promise<ChooseFolderResult>
  InspectBackup(path: string): Promise<InspectResult>
  RestoreBackup(path: string): Promise<RestoreResult>
  // Shows one of the app's folders in Finder/Explorer (desktop only).
  OpenFolder(which: AppFolder): Promise<OpResult>
}

// The app's folders OpenFolder can show (Go: settings.Folder*).
export type AppFolder = 'datos' | 'respaldos' | 'registros' | 'correo'

// ---------- purchase emails read by the installed AI (desktop-native: a browser cannot open IMAP
// nor run a CLI; backend/mailsync + backend/shared/ai) ----------

// Engine ids, states and failure kinds travel as plain strings (Go named string types).
export type EngineId = 'claude' | 'codex' | 'gemini' | 'ollama'
export type EngineChoice = EngineId | 'auto'

// One AI engine as this computer has it.
export interface EngineStatus {
  id: string // EngineId
  label: string
  state: string // ready | not_installed | signed_out | server_down | no_model
  version: string
  path: string // the binary found, or Ollama's endpoint
  detail: string
  models: string[] | null // the models it offers: Ollama's downloaded ones, the CLIs' lists (settings page only)
  local: boolean // the text never leaves this computer
}

export type EnginesResult = { data: EngineStatus[] | null; error?: AppError | null }

// The outcome of reading the built-in sample email with one engine.
export interface EngineTest {
  engine: string
  millis: number
  purchase: boolean
  amount: string
  merchant: string
  date: string
  category: string
  correct: boolean // the sample's known answer came back
  errorKind?: string // why the engine could not read it
}

export type EngineTestResult = Result<EngineTest>

// What the settings form saves. An empty password keeps the stored one.
export interface MailAccountInput {
  host: string // '' = Gmail
  port: number // 0 = 993
  username: string
  password: string
  folder: string // '' = INBOX
  startDate: string // YYYY-MM-DD
  autoSync: boolean
  readAll: boolean // send every new email to the AI, not only the ones that look like purchases
  reviewAll: boolean // leave every purchase in the inbox
  extra: string // extra words or senders that mark a purchase email
  engine: string // EngineChoice
  model: string
  notes: string // the person's hints for the AI, added to its instructions (≤ 1000 characters)
  localOnly: boolean
  fallback: boolean
}

// One read of the mailbox and what became of its emails.
export interface MailSyncSummary {
  messages: number
  skipped: number
  read: number
  purchases: number
  unreadable: number
  noAmount: number // purchases whose email shows no amount (order confirmations)
  confirmed: number // became expenses on their own
  merged: number // completed an expense entered by hand
  pending: number // left in the inbox
  duplicates: number
  reconciled: number
}

export interface MailState {
  configured: boolean
  hasPassword: boolean
  host: string
  port: number
  username: string
  folder: string
  startDate: string
  autoSync: boolean
  readAll: boolean
  reviewAll: boolean
  extra: string
  engine: string
  model: string
  notes: string // the person's hints for the AI, added to its instructions (≤ 1000 characters)
  localOnly: boolean
  fallback: boolean
  syncing: boolean
  lastSyncedAt: string | null // RFC3339
  lastError: string
  lastEngine: string
  last: MailSyncSummary
}

export type MailStateResult = Result<MailState>

// Payload of the event emitted after every read.
export interface MailSyncEvent {
  userId: number
  engine?: string
  summary?: MailSyncSummary | null
  error?: string
}

export interface MailSyncServiceContract {
  GetMailState(): Promise<MailStateResult>
  SaveMailAccount(input: MailAccountInput): Promise<OpResult>
  TestMailConnection(): Promise<OpResult>
  SyncNow(): Promise<OpResult>
  ResyncMailFrom(since: string): Promise<OpResult>
  DisconnectMail(): Promise<OpResult>
  ListAIEngines(): Promise<EnginesResult>
  TestAIEngine(engine: string, model: string): Promise<EngineTestResult>
}

// ---------- app updates (desktop-native; the PWA updates itself through its service worker) ----------

export type UpdatePhase = 'idle' | 'checking' | 'downloading' | 'ready' | 'restarting'

export interface ReleaseInfo {
  version: string
  notes: string // markdown, as published on GitHub
  publishedAt: string // RFC3339
  size: number // bytes to download
}

export interface UpdateState {
  currentVersion: string
  phase: string // UpdatePhase (Go serializes a plain string)
  available: ReleaseInfo | null // null = up to date or not checked yet
  lastChecked: string | null // RFC3339
  lastError: string
  blocked: string // why this copy cannot update itself; '' = it can
}

export type UpdateStateResult = Result<UpdateState>

// Payload of the updater's download-progress event (bytes, ~10 per second).
export interface DownloadProgress {
  written: number
  total: number
}

export interface UpdatesServiceContract {
  GetUpdateState(): Promise<UpdateStateResult>
  CheckForUpdate(): Promise<UpdateStateResult>
  InstallUpdate(): Promise<OpResult>
  RestartToUpdate(skipBackup: boolean): Promise<OpResult>
}

export interface UsersServiceContract {
  ListUsers(): Promise<User[]>
  ActiveUser(): Promise<UserResult>
  CreateUser(name: string): Promise<UserResult>
  SwitchUser(id: number): Promise<UserResult>
  RenameUser(id: number, name: string): Promise<UserResult>
  DeleteUser(id: number): Promise<UserResult>
  RestoreUser(id: number): Promise<OpResult>
  ListDeletedUsers(): Promise<User[]>
  PurgeUser(id: number): Promise<OpResult>
}
