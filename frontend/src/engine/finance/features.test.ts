// Mirror of backend/finance/features_test.go and the cross-user checks in
// backend/users/isolation_test.go: same scenarios, same expected numbers, so the
// web engine and the Go backend can never drift apart silently.
import { beforeEach, describe, expect, it } from 'vitest'
import { createTestDb } from '@/engine/testing/db'
import { createFinanceService } from '@/engine/finance/service'
import { createSession, createUsersService } from '@/engine/users/service'
import { blankStatement, statementLine } from '@/engine/testing/cardStatement'
import type {
  CardStatementInput,
  ExpenseFilter,
  FinanceServiceContract,
  ImportBatch,
  OpResult,
  UsersServiceContract,
} from '@/services/contract'

let finance: FinanceServiceContract
let users: UsersServiceContract

beforeEach(async () => {
  const db = await createTestDb()
  const session = createSession(db)
  finance = createFinanceService(db, session)
  users = createUsersService(db, session)
})

const filter = (f: Partial<ExpenseFilter> = {}): ExpenseFilter => ({
  text: '',
  category: '',
  tag: '',
  cardId: null,
  fromPeriod: '',
  toPeriod: '',
  limit: 0,
  offset: 0,
  ...f,
})

function ok<T extends { error?: unknown }>(r: T): T {
  expect(r.error).toBeUndefined()
  return r
}

describe('borrar filas inexistentes', () => {
  it('devuelve NOT_FOUND en vez de éxito silencioso', async () => {
    const cat = ok(await finance.CreateCategory('Comida'))
    ok(await finance.DeleteCategory(cat.data!.id))
    const calls: Array<() => Promise<OpResult>> = [
      () => finance.DeleteCategory(cat.data!.id),
      () => finance.DeleteCard(999),
      () => finance.DeleteExpense(999),
      () => finance.DeleteIncome(999),
      () => finance.DeleteMerchant(999),
      () => finance.DeleteFixedExpense(999),
      () => finance.SetInstallmentPaid(999, true),
    ]
    for (const call of calls) expect((await call()).error?.code).toBe('NOT_FOUND')
  })
})

describe('renombrar categoría', () => {
  it('cascadea también a los gastos fijos', async () => {
    const cat = ok(await finance.CreateCategory('Servicios'))
    ok(await finance.CreateFixedExpense('Luz', 'Servicios', null, '2030-01', '30000', 1, 'CLP'))
    ok(await finance.UpdateCategory(cat.data!.id, 'Hogar'))
    expect((await finance.ListFixedExpenses())[0]?.category).toBe('Hogar')
  })

  it('alcanza también a los gastos de la papelera', async () => {
    const cat = ok(await finance.CreateCategory('Comida')).data!
    const shop = ok(await finance.CreateMerchant('Lider')).data!
    const ex = ok(await finance.CreateExpense('2030-01-05', 'Super', 'Comida', 'Lider', null, 'unico', '10000', 1)).data!
    ok(await finance.DeleteExpense(ex.id))
    ok(await finance.UpdateCategory(cat.id, 'Supermercado'))
    ok(await finance.UpdateMerchant(shop.id, 'Líder'))
    ok(await finance.RestoreExpense(ex.id))
    const [back] = await finance.ListExpenses('2030-01')
    expect([back?.category, back?.merchant]).toEqual(['Supermercado', 'Líder'])
  })
})

describe('YearSummary.categoriaMeses', () => {
  it('desglosa por categoría y mes, consistente con porCategoria', async () => {
    ok(await finance.CreateExpense('2030-03-10', 'Tele', 'Hogar', '', null, 'cuotas', '1000', 3))
    ok(await finance.CreateExpense('2030-01-05', 'Pan', '', '', null, 'unico', '200', 1))
    ok(await finance.CreateFixedExpense('Internet', 'Hogar', null, '2030-02', '500', 1, 'CLP'))

    const y = ok(await finance.YearSummary(2030)).data!
    expect(y.categoriaMeses).toHaveLength(2)
    const hogar = y.categoriaMeses[0]!
    expect(hogar.category).toBe('Hogar')
    expect(hogar.months).toEqual(['0', '500', '1500', '1500', '1500', '500', '500', '500', '500', '500', '500', '500'])
    expect(hogar.total).toBe('8500')
    expect(y.categoriaMeses[1]).toMatchObject({ category: 'Sin categoría', total: '200' })
    expect(y.porCategoria[0]).toEqual({ category: 'Hogar', total: '8500' })
  })
})

describe('presupuestos por categoría', () => {
  it('rigen desde su mes, se exceden, se quitan y viajan con la categoría', async () => {
    const cat = ok(await finance.CreateCategory('Comida'))
    const id = cat.data!.id
    ok(await finance.SetCategoryBudget(id, '2030-01', '100000'))
    ok(await finance.SetCategoryBudget(id, '2030-03', '80000'))
    ok(await finance.RemoveCategoryBudget(id, '2030-05'))
    ok(await finance.CreateExpense('2030-03-02', 'Super', 'Comida', '', null, 'unico', '90000', 1))

    const at = async (period: string) => ok(await finance.MonthlySummary(period)).data!.presupuestos
    expect(await at('2029-12')).toEqual([])
    expect(await at('2030-02')).toMatchObject([{ budget: '100000', over: false }])
    expect(await at('2030-03')).toMatchObject([{ budget: '80000', spent: '90000', remaining: '-10000', over: true }])
    expect(await at('2030-06')).toEqual([])

    ok(await finance.UpdateCategory(id, 'Alimentación'))
    expect(ok(await finance.ListCategoryBudgets('2030-03')).data).toEqual([
      { categoryId: id, category: 'Alimentación', amount: '80000', effectiveFrom: '2030-03', rollover: false },
    ])
    ok(await finance.DeleteCategory(id))
    expect(ok(await finance.ListCategoryBudgets('2030-03')).data).toEqual([])
    expect((await finance.SetCategoryBudget(id, '2030-03', '1')).error?.code).toBe('NOT_FOUND')
    ok(await finance.RestoreCategory(id))
    expect(ok(await finance.ListCategoryBudgets('2030-03')).data).toHaveLength(1)
  })
})

describe('proyección de compromisos', () => {
  it('suma cuotas y fijos futuros contra el sueldo (estimado si falta)', async () => {
    ok(await finance.SetSalary('2029-12', '1000000'))
    ok(await finance.SetSalary('2030-02', '1200000'))
    ok(await finance.CreateIncome('2030-03', 'Bono', '50000'))
    ok(await finance.CreateExpense('2030-01-10', 'Notebook', 'Tecno', '', null, 'cuotas', '100000', 2))
    ok(await finance.CreateFixedExpense('Plan', 'Servicios', null, '2030-02', '20000', 1, 'CLP'))

    const f = ok(await finance.CommitmentsForecast('2030-01', 3)).data!
    expect(f).toEqual([
      {
        period: '2030-01', cuotas: '100000', fijos: '0', comprometido: '100000', ahorro: '0', ingresos: '1000000',
        ingresoEstimado: true, libre: '900000', saldoProyectado: '1900000',
      },
      {
        period: '2030-02', cuotas: '100000', fijos: '20000', comprometido: '120000', ahorro: '0', ingresos: '1200000',
        ingresoEstimado: false, libre: '1080000', saldoProyectado: '2980000',
      },
      {
        period: '2030-03', cuotas: '0', fijos: '20000', comprometido: '20000', ahorro: '0', ingresos: '1250000',
        ingresoEstimado: true, libre: '1230000', saldoProyectado: '4210000',
      },
    ])
    expect((await finance.CommitmentsForecast('2030-01', 0)).error?.code).toBe('VALIDATION_ERROR')
    expect((await finance.CommitmentsForecast('2030-01', 37)).error?.code).toBe('VALIDATION_ERROR')
  })
})

describe('búsqueda de gastos', () => {
  it('filtra por texto, categoría, tarjeta y rango, pagina y escapa comodines', async () => {
    const card = ok(await finance.CreateCard('Visa', '1000000', 24, ''))
    ok(await finance.CreateExpense('2030-01-05', 'Supermercado Lider', 'Comida', 'Lider', null, 'unico', '30000', 1))
    ok(await finance.CreateExpense('2030-02-05', 'Zapatillas', 'Ropa', 'Falabella', card.data!.id, 'cuotas', '20000', 3))
    ok(await finance.CreateExpense('2030-03-05', 'Descuento 100%_off', '', '', null, 'unico', '1000', 1))
    const deleted = ok(await finance.CreateExpense('2030-01-06', 'Lider borrado', 'Comida', '', null, 'unico', '5000', 1))
    ok(await finance.DeleteExpense(deleted.data!.id))

    const cases: Array<[string, Partial<ExpenseFilter>, number, string]> = [
      ['sin filtros', {}, 3, 'Descuento 100%_off'],
      ['texto en comercio', { text: 'falabella' }, 1, 'Zapatillas'],
      ['excluye borrados', { text: 'lider' }, 1, 'Supermercado Lider'],
      ['% y _ literales', { text: '100%_' }, 1, 'Descuento 100%_off'],
      ['% solo', { text: '%' }, 1, 'Descuento 100%_off'],
      ['categoría', { category: 'Comida' }, 1, 'Supermercado Lider'],
      ['sin categoría', { category: 'Sin categoría' }, 1, 'Descuento 100%_off'],
      ['tarjeta', { cardId: card.data!.id }, 1, 'Zapatillas'],
      ['rango con cuotas posteriores', { fromPeriod: '2030-04', toPeriod: '2030-04' }, 1, 'Zapatillas'],
      ['paginado', { limit: 1, offset: 1 }, 3, 'Zapatillas'],
    ]
    for (const [name, f, count, first] of cases) {
      const res = ok(await finance.SearchExpenses(filter(f))).data!
      expect(res.count, name).toBe(count)
      expect(res.items[0]?.expense.description, name).toBe(first)
    }

    const hit = ok(await finance.SearchExpenses(filter({ text: 'zapatillas' }))).data!.items[0]!
    expect(hit).toMatchObject({ cardName: 'Visa', firstPeriod: '2030-02', lastPeriod: '2030-04', total: '60000' })
    expect((await finance.SearchExpenses(filter({ fromPeriod: '2030-05', toPeriod: '2030-01' }))).error?.code).toBe(
      'VALIDATION_ERROR',
    )
  })

  // Mirror of TestSearchIgnoresAccents.
  it('ignora mayúsculas y tildes más allá de ASCII', async () => {
    ok(await finance.CreateExpense('2030-01-05', 'Café con leche', '', '', null, 'unico', '3000', 1))
    ok(await finance.CreateExpense('2030-01-06', 'Estacionamiento', '', 'ÑUÑOA PARKING', null, 'unico', '2000', 1))
    ok(await finance.CreateExpense('2030-01-07', 'Pan', '', 'Cafetería Ágil', null, 'unico', '1500', 1))
    for (const [text, want] of [
      ['cafe', ['Pan', 'Café con leche']],
      ['CAFÉ CON', ['Café con leche']],
      ['ñuñoa', ['Estacionamiento']],
      ['nunoa', ['Estacionamiento']],
      ['agil', ['Pan']],
    ] as const) {
      const res = ok(await finance.SearchExpenses(filter({ text }))).data!
      expect(res.items.map((it) => it.expense.description), text).toEqual(want)
    }
  })
})

describe('aislamiento en escrituras por id y lecturas agregadas', () => {
  it('otro perfil no puede tocar ni ver filas ajenas', async () => {
    const period = '2030-01'
    const fe = ok(await finance.CreateFixedExpense('Netflix', 'Servicios', null, period, '8000', 1, 'CLP'))
    const cat = ok(await finance.CreateCategory('Servicios'))
    ok(await finance.SetCategoryBudget(cat.data!.id, period, '50000'))
    ok(await finance.CreateExpense(`${period}-10`, 'Cine', 'Servicios', '', null, 'cuotas', '10000', 3))
    const blank = { currency: '', cardLastDigits: '', account: '', reference: '', installmentsTotal: 0, hint: '' }
    const batch: ImportBatch = {
      source: 'pdf_account',
      issuer: 'itau',
      items: [
        { ...blank, date: `${period}-05`, description: 'CRUZ VERDE L9093 CHILLAN C', amount: '16182' },
        { ...blank, date: `${period}-06`, description: 'ENTEL PCS PAGO ENSANTIAGO C', amount: '16990', reference: '0606 77777777' },
      ],
    }
    expect(ok(await finance.StageImport(batch)).data?.added).toBe(2)
    // Newest first: [0] is Entel (confirmed below), [1] Cruz Verde (stays pending).
    const pending = ok(await finance.ListImportItems('pendiente')).data!
    const [otherItemID, itemID] = [pending[0]!.id, pending[1]!.id]
    const expense = ok(await finance.CreateExpense(`${period}-05`, 'Farmacia', 'Salud', '', null, 'unico', '16182', 1))
    ok(
      await finance.ConfirmImportItem(otherItemID, `${period}-06`, 'Entel', 'Servicios', 'Entel', null, 'unico', '16990', 1, 'entel pcs'),
    )
    const rules = await finance.ListMerchantRules()
    expect(rules).toHaveLength(1)
    expect(ok(await finance.SearchExpenses(filter({ text: '77777777' }))).data?.count).toBe(1)
    const statement: CardStatementInput = {
      ...blankStatement,
      issuer: 'itau',
      kind: 'nacional',
      currency: 'CLP',
      cardLastDigits: '4321',
      statementDate: `${period}-25`,
      periodTo: `${period}-25`,
      totalBilled: '5000',
      lines: [
        statementLine({ section: 'abono', operationDate: `${period}-20`, description: 'CASHBACK', installmentAmount: '-5000' }),
      ],
    }
    const imported = ok(await finance.ImportCardStatement(statement)).data!
    expect(imported.added).toBe(1)
    const creditID = ok(await finance.ListImportItems('pendiente')).data!.find((it) => it.kind === 'abono')!.id
    // Reconciliations may not be in the future: this one closes a past month.
    const reconciled = '2026-01'
    ok(await finance.SetReconciliation(reconciled, '123456'))
    // UF values are public data, but which months are needed depends on the profile.
    ok(await finance.CreateFixedExpense('Arriendo', '', null, reconciled, '10', 12, 'UF'))
    expect((await finance.UFMonthsNeeded())[0]).toBe(reconciled)
    const refund = ok(await finance.CreateRefund(expense.data!.id, period, '1000', '')).data!
    const owed = ok(await finance.CreateReceivable(expense.data!.id, 'Ana', '1000')).data!
    const acct = ok(await finance.CreateAccount('Corriente', 'corriente', '0', period, true)).data!
    const cuotaID = ok(await finance.MonthlySummary(period)).data!.movimientos.find(
      (m) => m.expenseId === expense.data!.id,
    )!.installmentId
    ok(await finance.SetFixedExpenseDueDay(fe.data!.id, 10))
    expect(ok(await finance.UpcomingDues(`${period}-05`, 10)).data).toHaveLength(1)
    // Created after the statement import so it plays no part in its card matching.
    const card = ok(await finance.CreateCard('Visa', '1000000', 24, '')).data!
    const goal = ok(await finance.CreateSavingsGoal('Viaje', '500000', '')).data!
    const savingsAcct = ok(await finance.CreateAccount('Ahorro', 'ahorro', '0', period, false)).data!
    const transfer = ok(await finance.CreateTransfer(acct.id, savingsAcct.id, 'Ahorro mensual', 'fixed', '1000', period, true)).data!
    // A month already closed, so it can be reconciled (period is in the future).
    const closed = '2026-01'
    const pastAcct = ok(await finance.CreateAccount('Vista', 'vista', '0', closed, false)).data!
    ok(await finance.SetAccountReconciliation(pastAcct.id, closed, '1000'))
    const merchant = ok(await finance.CreateMerchant('Farmacia del barrio')).data!

    ok(await finance.SetBaseSalary('2026-03', '1000000'))

    ok(await users.CreateUser('Camila'))
    const writes: Array<() => Promise<OpResult>> = [
      () => finance.SetFixedExpenseAmount(fe.data!.id, period, '1'),
      () => finance.SetFixedExpensePaid(fe.data!.id, period, true),
      () => finance.SetCategoryBudget(cat.data!.id, period, '1'),
      () => finance.RemoveCategoryBudget(cat.data!.id, period),
      () => finance.SetCategoryRollover(cat.data!.id, true),
      () => finance.PurgeTrashItem('expense', expense.data!.id),
      () => finance.PrepayExpense(expense.data!.id, period),
      () => finance.DeferExpense(expense.data!.id, period),
      () => finance.SetExpenseCurrency(expense.data!.id, 'USD', '1', '1'),
      () => finance.SetExpenseNote(expense.data!.id, 'x'),
      () =>
        finance.SetExpenseSplits(expense.data!.id, [
          { category: 'a', amount: '1' },
          { category: 'b', amount: '1' },
        ]),
      () => finance.SetExpenseSplits(expense.data!.id, []),
      () => finance.GetExpenseSplits(expense.data!.id),
      () => finance.SetInstallmentAmount(cuotaID, '1'),
      () => finance.SetFixedExpenseDueDay(fe.data!.id, null),
      () => finance.DeleteFixedExpense(fe.data!.id),
      () => finance.ConfirmImportItem(itemID, `${period}-05`, 'x', '', '', null, 'unico', '1', 1, ''),
      () => finance.LinkImportItem(itemID, expense.data!.id),
      () => finance.LinkImportItemToTransfer(itemID, transfer.id, period),
      () => finance.DiscardImportItem(itemID),
      () => finance.RestoreImportItem(itemID),
      () => finance.DeleteMerchantRule(rules[0]!.id),
      () => finance.ConfirmImportItemAsIncome(creditID, period, 'x', '1'),
      () => finance.GetCardStatement(imported.statementId),
      () => finance.DeleteCardStatement(imported.statementId),
      () => finance.DeleteReconciliation(reconciled),
      () => finance.CreateRefund(expense.data!.id, period, '1', ''),
      () => finance.DeleteRefund(refund.id),
      () => finance.CreateReceivable(expense.data!.id, 'x', '1'),
      () => finance.SettleReceivable(owed.id, period),
      () => finance.DeleteReceivable(owed.id),
      () => finance.UpdateAccount(acct.id, 'x', 'vista', '0', period, false),
      () => finance.DeleteAccount(acct.id),
      () => finance.SetExpenseAccount(expense.data!.id, acct.id),
      () => finance.SetExpenseAccount(expense.data!.id, null),
      () => finance.ConfirmImportItemAsRefund(creditID, expense.data!.id, period, '1'),
      () => finance.SetCategoryLook(cat.data!.id, 'tag', 'blue'),
      () => finance.SetCardColor(card.id, 'blue'),
      () => finance.SetCardPaymentDay(card.id, null),
      () => finance.SetSavingsGoalIcon(goal.id, 'car'),
      () => finance.SetSavingsGoalAccount(goal.id, null),
      () => finance.CreateTransfer(acct.id, savingsAcct.id, 'x', 'fixed', '1', period, false),
      () => finance.UpdateTransfer(transfer.id, acct.id, savingsAcct.id, 'x', 'fixed', '1'),
      () => finance.ChangeTransferFrom(transfer.id, acct.id, savingsAcct.id, 'x', 'fixed', '1', period),
      () => finance.SetAccountReconciliation(pastAcct.id, closed, '5'),
      () => finance.DeleteAccountReconciliation(pastAcct.id, closed),
      () => finance.EndTransfer(transfer.id, period),
      () => finance.DeleteTransfer(transfer.id),
      () => finance.SetFixedExpenseAccount(fe.data!.id, null),
      () => finance.SetMerchantCategory(merchant.id, ''),
    ]
    for (const w of writes) expect((await w()).error?.code).toBe('NOT_FOUND')
    for (const status of ['pendiente', 'confirmado']) {
      expect(ok(await finance.ListImportItems(status)).data).toEqual([])
    }
    expect(await finance.ListMerchantRules()).toEqual([])
    // Keys are per profile: the same statement is new for Camila, never reconciled with Gastón's.
    expect(ok(await finance.StageImport(batch)).data).toEqual({ added: 2, duplicates: 0, reconciled: 0 })
    expect(ok(await finance.ListCardStatements('')).data).toEqual([])
    const hers = ok(await finance.ImportCardStatement(statement)).data!
    expect(hers.alreadyImported).toBe(false)
    expect(hers.statementId).not.toBe(imported.statementId)

    expect(ok(await finance.SearchExpenses(filter())).data?.count).toBe(0)
    expect(ok(await finance.SearchExpenses(filter({ text: '77777777' }))).data?.count).toBe(0) // Gastón's bank code
    expect(ok(await finance.ListReceivables()).data).toEqual([])
    expect(ok(await finance.ListAccounts(period)).data?.accounts).toEqual([])
    expect(ok(await finance.CashFlowForecast(period, 3)).data).toMatchObject({ variable: { average: '0' }, porCobrar: '0' })
    expect(ok(await finance.ActiveInstallmentPlans('2000-01')).data).toEqual({ plans: [], months: [], remaining: '0' })
    expect(ok(await finance.NetWorthHistory('2026-01', '2026-01')).data).toEqual([])
    expect(ok(await finance.UpcomingDues(`${period}-05`, 10)).data).toEqual([])
    expect(ok(await finance.ListCategoryBudgets(period)).data).toEqual([])
    for (const m of ok(await finance.CommitmentsForecast(period, 3)).data!) expect(m.comprometido).toBe('0')
    expect(ok(await finance.YearSummary(2030)).data?.categoriaMeses).toEqual([])
    const hersFeb = ok(await finance.MonthlySummary('2026-02')).data!
    expect([hersFeb.acumuladoDesde, hersFeb.acumulado]).toEqual(['', '0'])
    // Gastón's base salary is his only.
    expect(ok(await finance.MonthlySummary('2026-03')).data).toMatchObject({ salary: '0', salaryExpected: false })
    expect(ok(await finance.GetBaseSalary('2026-03')).data).toBeUndefined()
    expect(ok(await finance.AccountsClosing('2026-01')).data).toMatchObject({ complete: false, missing: [], accounts: '0' })
    expect(await finance.UFMonthsNeeded()).toEqual([])
    expect(await finance.ListTransfers()).toEqual([])
    // The catalog lands in Camila's own profile, never in Gastón's (checked below).
    expect(ok(await finance.ApplyCatalog()).data!.merchants).toBeGreaterThan(0)

    ok(await users.SwitchUser(1))
    expect(await finance.ListMerchants()).toHaveLength(1)
    expect((await finance.ListTransfers()).map((t) => t.endPeriod)).toEqual([''])
    const vista = ok(await finance.ListAccounts(closed)).data!.accounts.find((a) => a.id === pastAcct.id)
    expect(vista?.conciliacion?.saldoReal).toBe('1000')
    expect(ok(await finance.MonthlySummary('2026-02')).data!.acumuladoDesde).toBe(reconciled)
    const mv = ok(await finance.MonthlySummary(period)).data!.movimientos.find((m) => m.fixedId === fe.data!.id)
    expect(mv).toMatchObject({ amount: '8000', status: 'pendiente' })
    const pendingIDs = ok(await finance.ListImportItems('pendiente')).data!.map((it) => it.id)
    expect(pendingIDs.sort((a, b) => a - b)).toEqual([itemID, creditID].sort((a, b) => a - b))
    ok(await finance.GetCardStatement(imported.statementId))
  })
})
