// Mirror of backend/finance/account_test.go: accounts as a lens on the ledger.
import { beforeEach, describe, expect, it } from 'vitest'
import { createTestDb } from '@/engine/testing/db'
import { createFinanceService } from '@/engine/finance/service'
import { createSession } from '@/engine/users/service'
import { blankStatement } from '@/engine/testing/cardStatement'
import type { AccountsSummary, FinanceServiceContract } from '@/services/contract'

let finance: FinanceServiceContract
let db: Awaited<ReturnType<typeof createTestDb>>

beforeEach(async () => {
  db = await createTestDb()
  finance = createFinanceService(db, createSession(db))
})

async function at(period: string): Promise<AccountsSummary> {
  const r = await finance.ListAccounts(period)
  expect(r.error).toBeUndefined()
  return r.data!
}

describe('cuentas', () => {
  it('cada cuenta sigue sus movimientos', async () => {
    const checking = (await finance.CreateAccount('Cuenta corriente', 'corriente', '100000', '2030-01', true)).data!
    const cash = (await finance.CreateAccount('Efectivo', 'efectivo', '20000', '2030-01', false)).data!
    const card = (await finance.CreateCard('Visa', '1000000', 24, '')).data!
    expect((await finance.SetCardAccount(card.id, checking.id)).error).toBeUndefined()

    await finance.SetSalary('2030-01', '500000')
    await finance.CreateExpense('2030-01-05', 'Super', '', '', card.id, 'unico', '80000', 1)
    const lunch = (await finance.CreateExpense('2030-01-06', 'Almuerzo', '', '', null, 'unico', '5000', 1)).data!
    expect((await finance.SetExpenseAccount(lunch.id, cash.id)).error).toBeUndefined()
    const bonus = (await finance.CreateIncome('2030-01', 'Venta', '30000')).data!
    expect((await finance.SetIncomeAccount(bonus.id, cash.id)).error).toBeUndefined()
    await finance.CreateExpense('2030-01-07', 'Sin cuenta', '', '', null, 'unico', '1000', 1)

    const jan = await at('2030-01')
    const byName = new Map(jan.accounts.map((a) => [a.name, a]))
    // The card's 80.000 leaves the checking account when January's statement is paid, in February.
    expect(byName.get('Cuenta corriente')).toMatchObject({ balance: '600000', ingresos: '500000', gastos: '0' })
    expect(byName.get('Efectivo')).toMatchObject({ balance: '45000' })
    expect([jan.unassignedGastos, jan.unassignedIngresos]).toEqual(['1000', '0'])
    expect((await at('2030-02')).accounts[0]).toMatchObject({ balance: '520000', gastos: '80000' })

    await finance.UpdateAccount(cash.id, 'Efectivo', 'efectivo', '20000', '2030-01', true)
    for (const a of (await at('2030-01')).accounts) expect(a.receivesSalary).toBe(a.id === cash.id)
    expect((await finance.DeleteAccount(cash.id)).error).toBeUndefined()
    const after = await at('2030-01')
    expect([after.accounts.length, after.unassignedGastos]).toEqual([1, '6000'])

    // An account a transfer moves money to or from is not deleted.
    const savings = (await finance.CreateAccount('Ahorro', 'ahorro', '0', '2030-01', false)).data!
    const tr = (await finance.CreateTransfer(checking.id, savings.id, 'Ahorro mensual', 'fixed', '10000', '2030-01', true)).data!
    expect((await finance.DeleteAccount(savings.id)).error?.code).toBe('CONFLICT')
    expect((await finance.DeleteTransfer(tr.id)).error).toBeUndefined()
    expect((await finance.DeleteAccount(savings.id)).error).toBeUndefined()

    for (const [n, k, o, p] of [['', 'corriente', '0', '2030-01'], ['X', 'banco', '0', '2030-01'], ['X', 'vista', 'abc', '2030-01'], ['X', 'vista', '0', '2030-1']]) {
      expect((await finance.CreateAccount(n!, k!, o!, p!, false)).error?.code).toBe('VALIDATION_ERROR')
    }
    expect((await finance.SetExpenseAccount(lunch.id, 999)).error?.code).toBe('NOT_FOUND')
  })
})

// Mirror of backend/finance/cardpayment_test.go: a card purchase is its month's
// spending, but leaves the account that pays the card when the statement is paid.
describe('pago de la tarjeta', () => {
  const owedOf = async (period: string, card: number) => (await at(period)).cards.find((c) => c.cardId === card)
  const itauAt = async (period: string) => (await at(period)).accounts.find((a) => a.name === 'Itaú')!

  it('sale de la cuenta el mes en que se paga el estado', async () => {
    const itau = (await finance.CreateAccount('Itaú', 'corriente', '1000000', '2026-08', false)).data!
    const card = (await finance.CreateCard('Itaú Mastercard', '2000000', 24, '1234')).data!
    expect((await finance.SetCardAccount(card.id, itau.id)).error).toBeUndefined()
    await finance.CreateExpense('2026-08-10', 'Zapatillas', '', '', card.id, 'unico', '100000', 1)
    await finance.CreateFixedExpense('Netflix', '', card.id, '2026-08', '10000', 1, 'CLP')
    const cash = (await finance.CreateExpense('2026-08-15', 'Feria', '', '', null, 'unico', '5000', 1)).data!
    expect((await finance.SetExpenseAccount(cash.id, itau.id)).error).toBeUndefined()

    expect((await finance.MonthlySummary('2026-08')).data!.gastos).toBe('115000')
    expect(await itauAt('2026-08')).toMatchObject({ balance: '995000', gastos: '5000' })
    expect(await owedOf('2026-08', card.id)).toEqual({ cardId: card.id, name: 'Itaú Mastercard', owed: '110000', paymentPeriod: '2026-09' })
    expect(await itauAt('2026-09')).toMatchObject({ balance: '885000', gastos: '110000' })
    expect(await owedOf('2026-09', card.id)).toMatchObject({ owed: '10000', paymentPeriod: '2026-10' })

    // Paid on the 28th, after the 24th cutoff: the same month.
    expect((await finance.SetCardPaymentDay(card.id, 28)).error).toBeUndefined()
    expect((await itauAt('2026-08')).balance).toBe('885000')
    expect(await owedOf('2026-08', card.id)).toBeUndefined()

    // An imported statement's «pagar hasta» wins over the payment day.
    const imp = await finance.ImportCardStatement({
      ...blankStatement,
      issuer: 'itau', kind: 'nacional', currency: 'CLP', cardLastDigits: '1234',
      statementDate: '2026-08-24', periodTo: '2026-08-24', dueDate: '2026-10-02',
    })
    expect(imp.error).toBeUndefined()
    expect((await itauAt('2026-09')).balance).toBe('985000')
    expect(await owedOf('2026-09', card.id)).toMatchObject({ owed: '110000', paymentPeriod: '2026-10' })
  })

  // Mirror of TestACardChargeLeavesTheAccountWhenMarkedPaid. The stamps use
  // Go's format: a database made on the desktop reads the same on the iPad.
  it.each([
    ['pagada el 28, después del corte del 24: en agosto', '2026-08-28 20:00:00-04:00', '900000', ''],
    ['pendiente: cuando vence el estado, en septiembre', null, '1000000', '100000'],
    ['marcada en noviembre: igual septiembre, su vencimiento', '2026-11-15 12:00:00+00:00', '1000000', '100000'],
    ['marcada antes de facturarse: agosto, su mes', '2026-07-30 12:00:00+00:00', '900000', ''],
  ])('una cuota marcada pagada sale cuando se marcó (%s)', async (_name, paidAt, augClose, augOwed) => {
    const itau = (await finance.CreateAccount('Itaú', 'corriente', '1000000', '2026-08', false)).data!
    const card = (await finance.CreateCard('Itaú Mastercard', '2000000', 24, '1234')).data!
    expect((await finance.SetCardAccount(card.id, itau.id)).error).toBeUndefined()
    const buy = (await finance.CreateExpense('2026-08-10', 'Zapatillas', '', '', card.id, 'unico', '100000', 1)).data!
    if (paidAt !== null) {
      const cuota = (await finance.MonthlySummary('2026-08')).data!.movimientos.find((m) => m.expenseId === buy.id)!
      expect((await finance.SetInstallmentPaid(cuota.installmentId, true)).error).toBeUndefined()
      db.exec('UPDATE installments SET paid_at = ? WHERE id = ?', [paidAt, cuota.installmentId])
    }
    expect((await itauAt('2026-08')).balance).toBe(augClose)
    expect((await owedOf('2026-08', card.id))?.owed ?? '').toBe(augOwed)
    expect((await itauAt('2026-09')).balance).toBe('900000')
  })

  // Mirror of TestAPendingStatementFollowsTheLearnedPaymentHabit.
  const habit = { '2026-07': '2026-07-28', '2026-08': '2026-08-28', '2026-09': '2026-09-28' }
  it.each<[string, Record<string, string>, number | null, string, string]>([
    ['tres estados pagados en su mes', habit, null, '500000', ''],
    ['uno antiguo tardío queda fuera de los tres últimos', { '2026-06': '2026-07-05', ...habit }, null, '500000', ''],
    ['dos estados bastan', { '2026-08': '2026-08-28', '2026-09': '2026-09-28' }, null, '500000', ''],
    ['uno de los últimos pagado al mes siguiente: sin hábito', { '2026-08': '2026-09-05', '2026-09': '2026-09-28' }, null, '600000', '100000'],
    ['un solo estado no es hábito', { '2026-09': '2026-09-28' }, null, '600000', '100000'],
    ['nada marcado pagado', {}, null, '600000', '100000'],
    ['el día de pago configurado gana', habit, 5, '600000', '100000'],
  ])('lo pendiente sigue el hábito de pago aprendido (%s)', async (_name, paidOn, paymentDay, octClose, octOwed) => {
    const itau = (await finance.CreateAccount('Itaú', 'corriente', '1000000', '2026-06', false)).data!
    const card = (await finance.CreateCard('Itaú Mastercard', '2000000', 24, '1234')).data!
    expect((await finance.SetCardAccount(card.id, itau.id)).error).toBeUndefined()
    if (paymentDay !== null) expect((await finance.SetCardPaymentDay(card.id, paymentDay)).error).toBeUndefined()
    for (const month of ['2026-06', '2026-07', '2026-08', '2026-09', '2026-10']) {
      const buy = (await finance.CreateExpense(`${month}-10`, `Compra ${month}`, '', '', card.id, 'unico', '100000', 1)).data!
      const day = paidOn[month]
      if (day === undefined) continue
      const cuota = (await finance.MonthlySummary(month)).data!.movimientos.find((m) => m.expenseId === buy.id)!
      expect((await finance.SetInstallmentPaid(cuota.installmentId, true)).error).toBeUndefined()
      db.exec('UPDATE installments SET paid_at = ? WHERE id = ?', [`${day} 12:00:00+00:00`, cuota.installmentId])
    }
    expect((await itauAt('2026-10')).balance).toBe(octClose)
    expect((await owedOf('2026-10', card.id))?.owed ?? '').toBe(octOwed)
  })

  it('el mes de cada cuenta parte del cierre anterior (el real si se concilió)', async () => {
    const itau = (await finance.CreateAccount('Itaú', 'corriente', '100000', '2026-10', false)).data!
    const spend = (await finance.CreateExpense('2026-11-05', 'Feria', '', '', null, 'unico', '30000', 1)).data!
    expect((await finance.SetExpenseAccount(spend.id, itau.id)).error).toBeUndefined()
    expect(await itauAt('2026-10')).toMatchObject({ startBalance: '100000', balance: '100000' })
    expect(await itauAt('2026-11')).toMatchObject({ startBalance: '100000', balance: '70000' })
    expect((await finance.SetAccountReconciliation(itau.id, '2026-11', '10000')).error).toBeUndefined()
    expect(await itauAt('2026-12')).toMatchObject({ startBalance: '10000', balance: '10000' })
  })

  it('un gasto fijo con tarjeta pagado en su mes sale ese mes', async () => {
    const itau = (await finance.CreateAccount('Itaú', 'corriente', '100000', '2026-08', false)).data!
    const card = (await finance.CreateCard('Itaú Mastercard', '2000000', 24, '1234')).data!
    expect((await finance.SetCardAccount(card.id, itau.id)).error).toBeUndefined()
    const fe = (await finance.CreateFixedExpense('Netflix', '', card.id, '2026-08', '10000', 1, 'CLP')).data!
    expect((await itauAt('2026-08')).balance).toBe('100000')

    expect((await finance.SetFixedExpensePaid(fe.id, '2026-08', true)).error).toBeUndefined()
    db.exec('UPDATE fixed_expense_payments SET paid_at = ? WHERE fixed_expense_id = ? AND period = ?', ['2026-08-28 20:00:00-04:00', fe.id, '2026-08'])
    expect((await itauAt('2026-08')).balance).toBe('90000')
    expect(await owedOf('2026-08', card.id)).toBeUndefined()
    expect((await itauAt('2026-09')).balance).toBe('90000')
  })

  it('valida el día de pago', async () => {
    const card = (await finance.CreateCard('Visa', '500000', 20, '')).data!
    for (const bad of [0, 32, 1.5]) expect((await finance.SetCardPaymentDay(card.id, bad)).error?.code).toBe('VALIDATION_ERROR')
    expect((await finance.SetCardPaymentDay(999, 5)).error?.code).toBe('NOT_FOUND')
    expect((await finance.SetCardPaymentDay(card.id, 5)).error).toBeUndefined()
    expect((await finance.ListCards())[0]?.paymentDay).toBe(5)
    expect((await finance.SetCardPaymentDay(card.id, null)).error).toBeUndefined()
    expect((await finance.ListCards())[0]?.paymentDay).toBeNull()
  })
})

// Mirror of TestAccountsClosing (accountreconciliation_test.go): the accounts'
// real closing balances minus what the cards owed, savings goals' accounts apart.
describe('cierre según tus cuentas', () => {
  it('suma los saldos reales y resta lo que deben las tarjetas', async () => {
    const itau = (await finance.CreateAccount('Itaú', 'corriente', '1000000', '2026-08', false)).data!
    const mp = (await finance.CreateAccount('Mercado Pago', 'digital', '0', '2026-08', false)).data!
    const ahorro = (await finance.CreateAccount('Cuenta de ahorro', 'ahorro', '2000000', '2026-08', false)).data!
    await finance.CreateAccount('Cuenta nueva', 'vista', '0', '2026-10', false)
    const goal = (await finance.CreateSavingsGoal('Pie departamento', '9000000', '')).data!
    expect((await finance.SetSavingsGoalAccount(goal.id, ahorro.id)).error).toBeUndefined()
    const card = (await finance.CreateCard('Visa', '2000000', 24, '')).data!
    expect((await finance.SetCardAccount(card.id, itau.id)).error).toBeUndefined()
    await finance.CreateExpense('2026-08-10', 'Zapatillas', '', '', card.id, 'unico', '100000', 1)

    const closing = async () => {
      const r = await finance.AccountsClosing('2026-08')
      expect(r.error).toBeUndefined()
      return r.data!
    }
    expect(await closing()).toMatchObject({ complete: false, missing: ['Itaú', 'Mercado Pago'] })
    expect((await finance.SetAccountReconciliation(itau.id, '2026-08', '990000')).error).toBeUndefined()
    expect((await finance.SetAccountReconciliation(mp.id, '2026-08', '20000')).error).toBeUndefined()
    expect(await closing()).toMatchObject({
      complete: true,
      missing: [],
      accounts: '1010000',
      cardsOwed: '100000',
      total: '910000',
      saved: '2000000',
    })
    expect((await finance.AccountsClosing('2099-12')).error?.code).toBe('VALIDATION_ERROR')
    expect((await finance.AccountsClosing('2026-13')).error?.code).toBe('VALIDATION_ERROR')
  })
})
