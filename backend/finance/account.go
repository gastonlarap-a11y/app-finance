package finance

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/types"
)

// Accounts (checking, savings, cash) say where money leaves from and lands
// in. They are a lens on the same ledger — the app's total balance and its
// reconciliation do not change: each expense, income or card may name an
// account, and every account shows its own balance and month. An expense's
// own account wins over its card's (the account the card is paid from).
type Account struct {
	bun.BaseModel `bun:"table:accounts,alias:acc"`

	ID             int64         `bun:"id,pk,autoincrement" json:"id"`
	UserID         int64         `bun:"user_id,notnull" json:"userId"`
	Name           string        `bun:"name,notnull" json:"name"`
	Kind           string        `bun:"kind,notnull" json:"kind"` // corriente | vista | digital | efectivo | ahorro | otra
	OpeningBalance types.Decimal `bun:"opening_balance,notnull" json:"openingBalance"`
	OpeningPeriod  string        `bun:"opening_period,notnull" json:"openingPeriod"` // YYYY-MM the balance counts from
	ReceivesSalary bool          `bun:"receives_salary,notnull" json:"receivesSalary"`
	CreatedAt      time.Time     `bun:"created_at,nullzero,default:current_timestamp" json:"createdAt"`
}

// accountKinds: "digital" is a prepaid digital account or wallet (Mercado
// Pago, Tenpo, MACH): money is loaded into it before it can be spent.
var accountKinds = []string{"corriente", "vista", "digital", "efectivo", "ahorro", "otra"}

// AccountView is an account at the close of a month: its balance and what
// came in and went out that month. Transfers between own accounts are apart
// from ingresos/gastos: they move the balance, not what was earned or spent.
// Balance is always the computed one; Conciliacion compares it with the real
// balance when the month is reconciled for this account (nil otherwise).
type AccountView struct {
	Account
	// StartBalance is the balance the month starts from: the previous month's
	// close (its real one where reconciled).
	StartBalance types.Decimal         `json:"startBalance"`
	Balance      types.Decimal         `json:"balance"`
	Ingresos     types.Decimal         `json:"ingresos"`
	Gastos       types.Decimal         `json:"gastos"`
	TransferIn   types.Decimal         `json:"transferIn"`
	TransferOut  types.Decimal         `json:"transferOut"`
	Conciliacion *ReconciliationStatus `json:"conciliacion"`
}

// AccountsSummary is every account at a month plus the month's movements no
// account claims, and what each card still owed at the month's close.
type AccountsSummary struct {
	Accounts          []AccountView `json:"accounts"`
	UnassignedIngreso types.Decimal `json:"unassignedIngresos"`
	UnassignedGastos  types.Decimal `json:"unassignedGastos"`
	Cards             []CardOwed    `json:"cards"` // cards with something billed and not yet paid, by name
}

type AccountResult struct {
	Data  *Account         `json:"data,omitempty"`
	Error *shared.AppError `json:"error,omitempty"`
}

type AccountsResult struct {
	Data  *AccountsSummary `json:"data,omitempty"`
	Error *shared.AppError `json:"error,omitempty"`
}

func validAccount(name, kind, opening, openingPeriod string) (string, types.Decimal, *shared.AppError) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", types.Zero(), shared.NewError(shared.ErrValidation, "el nombre es obligatorio")
	}
	if !slices.Contains(accountKinds, kind) {
		return "", types.Zero(), shared.NewError(shared.ErrValidation, "tipo de cuenta inválido: "+kind)
	}
	if !validPeriod(openingPeriod) {
		return "", types.Zero(), invalidPeriod()
	}
	bal, err := types.New(strings.TrimSpace(opening))
	if err != nil {
		return "", types.Zero(), shared.NewError(shared.ErrValidation, "saldo inicial inválido: "+opening)
	}
	return name, bal, nil
}

// CreateAccount adds an account with its balance at the start of openingPeriod
// (it may be negative: an overdrawn checking account).
func (s *FinanceService) CreateAccount(ctx context.Context, name, kind, openingBalance, openingPeriod string, receivesSalary bool) AccountResult {
	name, bal, aerr := validAccount(name, kind, openingBalance, openingPeriod)
	if aerr != nil {
		return AccountResult{Error: aerr}
	}
	uid := s.uid()
	acc := &Account{UserID: uid, Name: name, Kind: kind, OpeningBalance: bal, OpeningPeriod: openingPeriod, ReceivesSalary: receivesSalary}
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := keepSalaryRestSource(ctx, tx, uid, acc); err != nil {
			return err
		}
		if _, err := tx.NewInsert().Model(acc).Returning("*").Exec(ctx); err != nil {
			return err
		}
		return s.keepOneSalaryAccount(ctx, tx, uid, acc)
	})
	if err != nil {
		return AccountResult{Error: appErr(err)}
	}
	return AccountResult{Data: acc}
}

// UpdateAccount changes an account's details.
func (s *FinanceService) UpdateAccount(ctx context.Context, id int64, name, kind, openingBalance, openingPeriod string, receivesSalary bool) AccountResult {
	name, bal, aerr := validAccount(name, kind, openingBalance, openingPeriod)
	if aerr != nil {
		return AccountResult{Error: aerr}
	}
	uid := s.uid()
	acc := &Account{ID: id, UserID: uid, Name: name, Kind: kind, OpeningBalance: bal, OpeningPeriod: openingPeriod, ReceivesSalary: receivesSalary}
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := keepSalaryRestSource(ctx, tx, uid, acc); err != nil {
			return err
		}
		res, err := tx.NewUpdate().Model(acc).
			Column("name", "kind", "opening_balance", "opening_period", "receives_salary").
			WherePK().Where("user_id = ?", uid).Exec(ctx)
		if aerr := requireOne(res, err, "cuenta no encontrada"); aerr != nil {
			return aerr
		}
		return s.keepOneSalaryAccount(ctx, tx, uid, acc)
	})
	if err != nil {
		return AccountResult{Error: appErr(err)}
	}
	return AccountResult{Data: acc}
}

// keepOneSalaryAccount: the salary lands in one account only.
func (s *FinanceService) keepOneSalaryAccount(ctx context.Context, tx bun.Tx, uid int64, acc *Account) error {
	if !acc.ReceivesSalary {
		return nil
	}
	_, err := tx.NewUpdate().Model((*Account)(nil)).Set("receives_salary = ?", false).
		Where("user_id = ? AND id <> ?", uid, acc.ID).Exec(ctx)
	return err
}

// keepSalaryRestSource refuses saving acc when a live salary_rest transfer
// (open-ended, or ending this month or later) would leave from an account the
// salary no longer lands in: it would keep passing on a salary that lands
// elsewhere. The transfer has to end first. acc.ID is 0 for a new account.
func keepSalaryRestSource(ctx context.Context, idb bun.IDB, uid int64, acc *Account) error {
	salaryAcc := acc.ID
	if !acc.ReceivesSalary {
		var others []int64
		if err := idb.NewSelect().Model((*Account)(nil)).Column("id").
			Where("user_id = ? AND receives_salary = 1 AND id <> ?", uid, acc.ID).Scan(ctx, &others); err != nil {
			return fmt.Errorf("finding the salary account: %w", err)
		}
		salaryAcc = 0
		if len(others) > 0 {
			salaryAcc = others[0]
		}
	}
	var stranded []Transfer
	if err := idb.NewSelect().Model(&stranded).
		Where("user_id = ? AND mode = ? AND from_account_id <> ?", uid, TransferSalaryRest, salaryAcc).
		Where("(end_period = '' OR end_period >= ?)", currentPeriod()).
		Limit(1).Scan(ctx); err != nil {
		return fmt.Errorf("finding salary_rest transfers: %w", err)
	}
	if len(stranded) == 0 {
		return nil
	}
	label := cmp.Or(stranded[0].Description, "resto del sueldo")
	return shared.NewError(shared.ErrConflict, fmt.Sprintf(
		"la transferencia «%s» pasa el resto del sueldo desde otra cuenta: termínala antes de cambiar dónde cae el sueldo", label))
}

// DeleteAccount removes an account: what named it is left without one and its
// reconciliations go with it. An account some transfer moves money to or from
// is refused — deleting it would silently erase those transfers from every
// month; the user ends or deletes them first.
func (s *FinanceService) DeleteAccount(ctx context.Context, id int64) OpResult {
	uid := s.uid()
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		n, err := tx.NewSelect().Model((*Transfer)(nil)).
			Where("user_id = ? AND (from_account_id = ? OR to_account_id = ?)", uid, id, id).Count(ctx)
		if err != nil {
			return fmt.Errorf("counting the account's transfers: %w", err)
		}
		if n > 0 {
			return shared.NewError(shared.ErrConflict, fmt.Sprintf(
				"la cuenta tiene %d transferencia(s): termínalas o elimínalas antes de eliminar la cuenta", n))
		}
		res, err := tx.NewDelete().Model((*Account)(nil)).Where("id = ? AND user_id = ?", id, uid).Exec(ctx)
		if aerr := requireOne(res, err, "cuenta no encontrada"); aerr != nil {
			return aerr
		}
		return nil
	})
	if err != nil {
		return OpResult{Error: appErr(err)}
	}
	return OpResult{}
}

// ownAccount checks that accountID (nil = none) is one of uid's accounts.
func ownAccount(ctx context.Context, idb bun.IDB, uid int64, accountID *int64) *shared.AppError {
	if accountID == nil {
		return nil
	}
	ok, err := idb.NewSelect().Model((*Account)(nil)).Where("id = ? AND user_id = ?", *accountID, uid).Exists(ctx)
	if err != nil {
		return internalErr(err)
	}
	if !ok {
		return shared.NewError(shared.ErrNotFound, "cuenta no encontrada")
	}
	return nil
}

// setAccountOf names the account (nil = none) of one row of model.
func (s *FinanceService) setAccountOf(ctx context.Context, model any, id int64, accountID *int64, notFound string) OpResult {
	uid := s.uid()
	if aerr := ownAccount(ctx, s.db, uid, accountID); aerr != nil {
		return OpResult{Error: aerr}
	}
	res, err := s.db.NewUpdate().Model(model).Set("account_id = ?", accountID).
		Where("id = ? AND user_id = ?", id, uid).Exec(ctx)
	return OpResult{Error: requireOne(res, err, notFound)}
}

// SetExpenseAccount names the account an expense is paid from (nil = none, or
// its card's).
func (s *FinanceService) SetExpenseAccount(ctx context.Context, expenseID int64, accountID *int64) OpResult {
	return s.setAccountOf(ctx, (*Expense)(nil), expenseID, accountID, "gasto no encontrado")
}

// SetIncomeAccount names the account an extra income lands in.
func (s *FinanceService) SetIncomeAccount(ctx context.Context, incomeID int64, accountID *int64) OpResult {
	return s.setAccountOf(ctx, (*Income)(nil), incomeID, accountID, "ingreso no encontrado")
}

// SetCardAccount names the account a card is paid from: its expenses without
// an account of their own, and its fixed expenses, count there.
func (s *FinanceService) SetCardAccount(ctx context.Context, cardID int64, accountID *int64) OpResult {
	return s.setAccountOf(ctx, (*Card)(nil), cardID, accountID, "tarjeta no encontrada")
}

// SetFixedExpenseAccount names the account a fixed expense is paid from (a
// mortgage by automatic debit); it wins over its card's (nil = its card's, or none).
func (s *FinanceService) SetFixedExpenseAccount(ctx context.Context, fixedExpenseID int64, accountID *int64) OpResult {
	return s.setAccountOf(ctx, (*FixedExpense)(nil), fixedExpenseID, accountID, "gasto fijo no encontrado")
}

// accountFlow is what one account (0 = none) received and spent in a month,
// and what it passed to or got from another own account.
type accountFlow struct{ in, out, tin, tout types.Decimal }

// ListAccounts returns every account at the close of `period` and the month's
// movements no account claims.
func (s *FinanceService) ListAccounts(ctx context.Context, period string) AccountsResult {
	if !validPeriod(period) {
		return AccountsResult{Error: invalidPeriod()}
	}
	out, err := s.accountsSummary(ctx, s.uid(), period)
	if err != nil {
		return AccountsResult{Error: internalErr(err)}
	}
	return AccountsResult{Data: out}
}

// accountsSummary is ListAccounts for uid at the close of period.
func (s *FinanceService) accountsSummary(ctx context.Context, uid int64, period string) (*AccountsSummary, error) {
	var accs []Account
	if err := s.db.NewSelect().Model(&accs).Where("user_id = ?", uid).Order("name ASC").Scan(ctx); err != nil {
		return nil, fmt.Errorf("listing accounts: %w", err)
	}
	from := period
	for _, a := range accs {
		from = min(from, a.OpeningPeriod)
	}
	flows, owed, err := s.accountFlows(ctx, uid, accs, from, period)
	if err != nil {
		return nil, err
	}
	recs, err := s.accountReconciliationsUpTo(ctx, uid, period)
	if err != nil {
		return nil, err
	}
	out := &AccountsSummary{Accounts: make([]AccountView, 0, len(accs)), Cards: make([]CardOwed, 0, len(owed))}
	for _, o := range owed {
		if !o.Owed.IsZero() {
			out.Cards = append(out.Cards, *o)
		}
	}
	slices.SortFunc(out.Cards, func(a, b CardOwed) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), cmp.Compare(a.CardID, b.CardID))
	})
	for _, a := range accs {
		v := AccountView{Account: a, StartBalance: types.Zero(), Balance: types.Zero(), Ingresos: types.Zero(),
			Gastos: types.Zero(), TransferIn: types.Zero(), TransferOut: types.Zero()}
		if a.OpeningPeriod <= period {
			start, balance, here := accountStart(a, recs[a.ID], period)
			for m := start; m <= period; m = addMonths(m, 1) {
				if m == period {
					v.StartBalance = balance
				}
				f := flows[a.ID][m]
				balance = balance.Add(f.in).Sub(f.out).Add(f.tin).Sub(f.tout)
			}
			v.Balance = balance
			if here != nil {
				v.Conciliacion = &ReconciliationStatus{SaldoReal: here.Balance, Calculado: balance, Diferencia: here.Balance.Sub(balance)}
			}
		}
		f := flows[a.ID][period]
		v.Ingresos, v.Gastos = v.Ingresos.Add(f.in), v.Gastos.Add(f.out)
		v.TransferIn, v.TransferOut = v.TransferIn.Add(f.tin), v.TransferOut.Add(f.tout)
		out.Accounts = append(out.Accounts, v)
	}
	none := flows[0][period]
	out.UnassignedIngreso, out.UnassignedGastos = types.Zero().Add(none.in), types.Zero().Add(none.out)
	return out, nil
}

// accountFlows sums, per account (0 = none) and month in [from, to], the same
// flows as a month's balance: salary (to the salary account), extra incomes,
// cuotas and fixed charges (the expense's own account, else its card's) and
// refunds (back to where the expense was paid from); plus the transfers
// between own accounts, which only move money from one account to another.
// What went on a card leaves its account in the month the card's statement is
// paid (cardPayments), so it also returns what each card still owed at the
// close of `to`.
func (s *FinanceService) accountFlows(ctx context.Context, uid int64, accs []Account, from, to string) (map[int64]map[string]accountFlow, map[int64]*CardOwed, error) {
	out := map[int64]map[string]accountFlow{}
	flow := func(acc int64, period string) accountFlow {
		if out[acc] == nil {
			out[acc] = map[string]accountFlow{}
		}
		return out[acc][period]
	}
	add := func(acc int64, period string, in, outAmt types.Decimal) {
		f := flow(acc, period)
		f.in, f.out = f.in.Add(in), f.out.Add(outAmt)
		out[acc][period] = f
	}
	move := func(fromAcc, toAcc int64, period string, amt types.Decimal) {
		f := flow(fromAcc, period)
		f.tout = f.tout.Add(amt)
		out[fromAcc][period] = f
		g := flow(toAcc, period)
		g.tin = g.tin.Add(amt)
		out[toAcc][period] = g
	}
	var salaryAcc int64
	for _, a := range accs {
		if a.ReceivesSalary {
			salaryAcc = a.ID
		}
	}
	payments, err := loadCardPayments(ctx, s.db, uid)
	if err != nil {
		return nil, nil, err
	}
	owed := map[int64]*CardOwed{}
	// charge books money going out of acc (negative: coming back) for a
	// movement of `period`: in that month, or — on a card — in the month it
	// was paid (paymentPeriod: when the user marked it paid, else when its
	// statement is due); a card's charge not paid by the close of `to` is owed.
	charge := func(acc int64, card *int64, period string, amt types.Decimal, paidAt *time.Time) {
		paid := period
		if card != nil {
			paid = payments.paymentPeriod(*card, period, paidAt)
			if period <= to && paid > to {
				o := owed[*card]
				if o == nil {
					o = &CardOwed{CardID: *card, Name: payments.cards[*card].Name, Owed: types.Zero(), PaymentPeriod: paid}
					owed[*card] = o
				}
				o.Owed, o.PaymentPeriod = o.Owed.Add(amt), min(o.PaymentPeriod, paid)
			}
		}
		if from <= paid && paid <= to {
			add(acc, paid, types.Zero(), amt)
		}
	}
	// Card charges billed a little before `from` are paid inside it.
	billedFrom := addMonths(from, -cardPaymentLookback)

	type row struct {
		Period  string        `bun:"period"`
		Amount  types.Decimal `bun:"amount"`
		Account *int64        `bun:"account"`
		Card    *int64        `bun:"card"`
		PaidAt  *time.Time    `bun:"paid_at"` // a cuota marked paid
	}
	scan := func(what, query string, args ...any) ([]row, error) {
		var rows []row
		if err := s.db.NewRaw(query, args...).Scan(ctx, &rows); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		return rows, nil
	}
	acct := func(r row) int64 {
		if r.Account == nil {
			return 0
		}
		return *r.Account
	}

	// Each month's salary (the confirmed one, else the base salary) lands in the
	// salary account; a salary_rest transfer follows it.
	salaries, err := s.salaryByMonth(ctx, uid, from, to)
	if err != nil {
		return nil, nil, err
	}
	salaryOf := make(map[string]types.Decimal, len(salaries))
	for m, ms := range salaries {
		add(salaryAcc, m, ms.amount, types.Zero())
		salaryOf[m] = ms.amount
	}
	incomes, err := scan("incomes", `SELECT period, amount, account_id AS account, NULL AS card FROM incomes
		WHERE user_id = ? AND deleted_at IS NULL AND period >= ? AND period <= ?`, uid, from, to)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range incomes {
		add(acct(r), r.Period, r.Amount, types.Zero())
	}
	cuotas, err := scan("cuotas", `SELECT inst.period AS period, inst.amount AS amount,
		COALESCE(ex.account_id, c.account_id) AS account, ex.card_id AS card,
		CASE WHEN inst.status = ? THEN inst.paid_at END AS paid_at
		FROM installments AS inst JOIN expenses AS ex ON ex.id = inst.expense_id AND ex.deleted_at IS NULL
		LEFT JOIN cards AS c ON c.id = ex.card_id
		WHERE inst.user_id = ? AND inst.period >= ? AND inst.period <= ?`, StatusPagado, uid, billedFrom, to)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range cuotas {
		charge(acct(r), r.Card, r.Period, r.Amount, r.PaidAt)
	}
	refunds, err := scan("refunds", `SELECT rf.period AS period, rf.amount AS amount,
		COALESCE(ex.account_id, c.account_id) AS account, ex.card_id AS card
		FROM refunds AS rf JOIN expenses AS ex ON ex.id = rf.expense_id AND ex.deleted_at IS NULL
		LEFT JOIN cards AS c ON c.id = ex.card_id
		WHERE rf.user_id = ? AND rf.period >= ? AND rf.period <= ?`, uid, billedFrom, to)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range refunds {
		// A refund has no paid state: it comes back with its statement.
		charge(acct(r), r.Card, r.Period, types.Zero().Sub(r.Amount), nil)
	}

	fixed, amountsByID, err := s.loadFixed(ctx, uid, false)
	if err != nil {
		return nil, nil, err
	}
	uf, err := s.loadUF(ctx)
	if err != nil {
		return nil, nil, err
	}
	// When each fixed charge on a card was marked paid (by fixed expense and month).
	var fixedPaid []FixedExpensePayment
	if err := s.db.NewSelect().Model(&fixedPaid).
		Where("fixed_expense_id IN (SELECT id FROM fixed_expenses WHERE user_id = ? AND card_id IS NOT NULL)", uid).
		Where("period >= ? AND period <= ? AND paid_at IS NOT NULL", billedFrom, to).Scan(ctx); err != nil {
		return nil, nil, fmt.Errorf("fixed expense payments: %w", err)
	}
	type fixedMonth struct {
		id     int64
		period string
	}
	fixedPaidAt := make(map[fixedMonth]*time.Time, len(fixedPaid))
	for _, p := range fixedPaid {
		fixedPaidAt[fixedMonth{p.FixedExpenseID, p.Period}] = p.PaidAt
	}
	for m := billedFrom; m <= to; m = addMonths(m, 1) {
		for _, fe := range fixed {
			if !fe.billsIn(m) {
				continue
			}
			amt, _, _ := fixedCharge(fe, amountsByID[fe.ID], uf, m)
			var acc int64
			switch {
			case fe.AccountID != nil:
				acc = *fe.AccountID
			case fe.CardID != nil && payments.cards[*fe.CardID].AccountID != nil:
				acc = *payments.cards[*fe.CardID].AccountID
			}
			charge(acc, fe.CardID, m, amt, fixedPaidAt[fixedMonth{fe.ID, m}])
		}
	}
	var transfers []Transfer
	if err := s.db.NewSelect().Model(&transfers).Where("user_id = ?", uid).Scan(ctx); err != nil {
		return nil, nil, fmt.Errorf("transfers: %w", err)
	}
	for m := from; m <= to; m = addMonths(m, 1) {
		for _, t := range transfers {
			if t.activeIn(m) {
				move(t.FromAccountID, t.ToAccountID, m, t.moved(salaryOf[m]))
			}
		}
	}
	return out, owed, nil
}
