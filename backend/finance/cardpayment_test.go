package finance

import (
	"testing"
	"time"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
)

// cardOwed returns what `card` still owed at the close of period, if anything.
func cardOwed(t *testing.T, s *FinanceService, period string, card int64) (CardOwed, bool) {
	t.Helper()
	r := s.ListAccounts(t.Context(), period)
	mustOK(t, "ListAccounts", r.Error)
	for _, c := range r.Data.Cards {
		if c.CardID == card {
			return c, true
		}
	}
	return CardOwed{}, false
}

// A card purchase is August's spending, but it leaves the account that pays the
// card when its statement is paid: in September by default, in the month of the
// card's payment day when that comes after the cutoff, and in the month of an
// imported statement's «pagar hasta» above all.
func TestCardChargesLeaveTheAccountWhenTheStatementIsPaid(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	itau := s.CreateAccount(ctx, "Itaú", "corriente", "1000000", "2026-08", false)
	mustOK(t, "CreateAccount", itau.Error)
	card := s.CreateCard(ctx, "Itaú Mastercard", "2000000", 24, "1234")
	mustOK(t, "CreateCard", card.Error)
	mustOK(t, "SetCardAccount", s.SetCardAccount(ctx, card.Data.ID, &itau.Data.ID).Error)
	mustOK(t, "card purchase", s.CreateExpense(ctx, "2026-08-10", "Zapatillas", "", "", &card.Data.ID, KindUnico, "100000", 1).Error)
	mustOK(t, "card fixed", s.CreateFixedExpense(ctx, "Netflix", "", &card.Data.ID, "2026-08", "10000", 1, CurrencyCLP).Error)
	cash := s.CreateExpense(ctx, "2026-08-15", "Feria", "", "", nil, KindUnico, "5000", 1)
	mustOK(t, "cash purchase", cash.Error)
	mustOK(t, "SetExpenseAccount", s.SetExpenseAccount(ctx, cash.Data.ID, &itau.Data.ID).Error)

	// The month's spending does not move: the card counts in August.
	wantMoney(t, "August gastos", monthly(t, s, "2026-08").Gastos, "115000")

	aug := accountByName(t, s, "2026-08", "Itaú")
	wantMoney(t, "August balance", aug.Balance, "995000")
	wantMoney(t, "August account gastos", aug.Gastos, "5000")
	owed, ok := cardOwed(t, s, "2026-08", card.Data.ID)
	if !ok || owed.Owed.String() != "110000" || owed.PaymentPeriod != "2026-09" || owed.Name != "Itaú Mastercard" {
		t.Fatalf("owed at August's close = %+v (%v), want 110.000 paid in 2026-09", owed, ok)
	}
	sep := accountByName(t, s, "2026-09", "Itaú")
	wantMoney(t, "September account gastos", sep.Gastos, "110000")
	wantMoney(t, "September balance", sep.Balance, "885000")
	if owed, _ := cardOwed(t, s, "2026-09", card.Data.ID); owed.Owed.String() != "10000" || owed.PaymentPeriod != "2026-10" {
		t.Fatalf("owed at September's close = %+v, want September's Netflix paid in 2026-10", owed)
	}

	// Paid on the 28th, after the 24th cutoff: the same month.
	day := 28
	mustOK(t, "SetCardPaymentDay", s.SetCardPaymentDay(ctx, card.Data.ID, &day).Error)
	wantMoney(t, "August balance, paid the same month", accountByName(t, s, "2026-08", "Itaú").Balance, "885000")
	if owed, ok := cardOwed(t, s, "2026-08", card.Data.ID); ok {
		t.Fatalf("owed = %+v, want nothing: paid within the month", owed)
	}

	// An imported statement's «pagar hasta» wins over the payment day.
	imp := s.ImportCardStatement(ctx, CardStatementInput{
		Issuer: "itau", Kind: StatementNational, Currency: "CLP", CardLastDigits: "1234",
		StatementDate: "2026-08-24", PeriodTo: "2026-08-24", DueDate: "2026-10-02",
	})
	mustOK(t, "ImportCardStatement", imp.Error)
	wantMoney(t, "September balance, paid in October", accountByName(t, s, "2026-09", "Itaú").Balance, "985000")
	if owed, _ := cardOwed(t, s, "2026-09", card.Data.ID); owed.Owed.String() != "110000" || owed.PaymentPeriod != "2026-10" {
		t.Fatalf("owed at September's close = %+v, want August's statement due in 2026-10", owed)
	}
}

// markedPaidOn marks expense's only cuota paid as if on `day` (local time):
// SetInstallmentPaid stamps the current time, which a test cannot choose.
func markedPaidOn(t *testing.T, s *FinanceService, expenseID int64, day string) {
	t.Helper()
	inst := cuotas(t, s, expenseID)[0]
	mustOK(t, "SetInstallmentPaid", s.SetInstallmentPaid(t.Context(), inst.ID, true).Error)
	at, err := time.ParseInLocation(time.DateOnly, day, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.NewUpdate().Model((*Installment)(nil)).Set("paid_at = ?", at.Add(20*time.Hour)).
		Where("id = ?", inst.ID).Exec(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// A card charge the user marked paid left the account when they marked it —
// the salary at the end of the month pays the statement right after the cutoff
// — but never before it was billed nor after its statement's due month.
func TestACardChargeLeavesTheAccountWhenMarkedPaid(t *testing.T) {
	tests := []struct {
		name     string
		paidOn   string // "" = still pending
		augClose string // Itaú at August's close
		augOwed  string // what the card owed then ("" = nothing)
	}{
		{"paid on the 28th, after the 24th cutoff: in August", "2026-08-28", "900000", ""},
		{"pending: when the statement is due, in September", "", "1000000", "100000"},
		{"marked paid in November: still September, its due month", "2026-11-15", "1000000", "100000"},
		{"marked paid before it was billed: August, its billing month", "2026-07-30", "900000", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			s := newTestService(t)
			itau := s.CreateAccount(ctx, "Itaú", "corriente", "1000000", "2026-08", false)
			mustOK(t, "CreateAccount", itau.Error)
			card := s.CreateCard(ctx, "Itaú Mastercard", "2000000", 24, "1234")
			mustOK(t, "CreateCard", card.Error)
			mustOK(t, "SetCardAccount", s.SetCardAccount(ctx, card.Data.ID, &itau.Data.ID).Error)
			buy := s.CreateExpense(ctx, "2026-08-10", "Zapatillas", "", "", &card.Data.ID, KindUnico, "100000", 1)
			mustOK(t, "CreateExpense", buy.Error)
			if tt.paidOn != "" {
				markedPaidOn(t, s, buy.Data.ID, tt.paidOn)
			}

			wantMoney(t, "August close", accountByName(t, s, "2026-08", "Itaú").Balance, tt.augClose)
			owed, ok := cardOwed(t, s, "2026-08", card.Data.ID)
			if got := map[bool]string{true: owed.Owed.String(), false: ""}[ok]; got != tt.augOwed {
				t.Fatalf("owed at August's close = %q, want %q", got, tt.augOwed)
			}
			// Paid either way by September's close: the balance agrees from then on.
			wantMoney(t, "September close", accountByName(t, s, "2026-09", "Itaú").Balance, "900000")
		})
	}
}

// A card whose latest statements the user all marked paid within their own
// month is paid that way: October's pending statement is expected to leave the
// account in October, not when the bank says it is due. A payment day set by
// hand wins over what is learned.
func TestAPendingStatementFollowsTheLearnedPaymentHabit(t *testing.T) {
	const pendingInNovember, paidInOctober = "600000", "500000"
	tests := []struct {
		name       string
		paidOn     map[string]string // statement month → day its cuota was marked paid
		paymentDay *int
		octClose   string // Itaú at October's close
		octOwed    string // what the card owed then ("" = nothing)
	}{
		{"three statements paid in their own month", map[string]string{"2026-07": "2026-07-28", "2026-08": "2026-08-28", "2026-09": "2026-09-28"}, nil, paidInOctober, ""},
		{"an older late one falls outside the latest three", map[string]string{"2026-06": "2026-07-05", "2026-07": "2026-07-28", "2026-08": "2026-08-28", "2026-09": "2026-09-28"}, nil, paidInOctober, ""},
		{"two statements are enough", map[string]string{"2026-08": "2026-08-28", "2026-09": "2026-09-28"}, nil, paidInOctober, ""},
		{"one of the latest paid the month after: no habit", map[string]string{"2026-08": "2026-09-05", "2026-09": "2026-09-28"}, nil, pendingInNovember, "100000"},
		{"a single statement is not a habit", map[string]string{"2026-09": "2026-09-28"}, nil, pendingInNovember, "100000"},
		{"nothing marked paid", nil, nil, pendingInNovember, "100000"},
		{"a payment day set by hand wins", map[string]string{"2026-07": "2026-07-28", "2026-08": "2026-08-28", "2026-09": "2026-09-28"}, new(5), pendingInNovember, "100000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			s := newTestService(t)
			itau := s.CreateAccount(ctx, "Itaú", "corriente", "1000000", "2026-06", false)
			mustOK(t, "CreateAccount", itau.Error)
			card := s.CreateCard(ctx, "Itaú Mastercard", "2000000", 24, "1234")
			mustOK(t, "CreateCard", card.Error)
			mustOK(t, "SetCardAccount", s.SetCardAccount(ctx, card.Data.ID, &itau.Data.ID).Error)
			if tt.paymentDay != nil {
				mustOK(t, "SetCardPaymentDay", s.SetCardPaymentDay(ctx, card.Data.ID, tt.paymentDay).Error)
			}
			for _, month := range []string{"2026-06", "2026-07", "2026-08", "2026-09", "2026-10"} {
				buy := s.CreateExpense(ctx, month+"-10", "Compra "+month, "", "", &card.Data.ID, KindUnico, "100000", 1)
				mustOK(t, "CreateExpense", buy.Error)
				if day, ok := tt.paidOn[month]; ok {
					markedPaidOn(t, s, buy.Data.ID, day)
				}
			}

			wantMoney(t, "October close", accountByName(t, s, "2026-10", "Itaú").Balance, tt.octClose)
			owed, ok := cardOwed(t, s, "2026-10", card.Data.ID)
			if got := map[bool]string{true: owed.Owed.String(), false: ""}[ok]; got != tt.octOwed {
				t.Fatalf("owed at October's close = %q, want %q", got, tt.octOwed)
			}
		})
	}
}

// An account's month starts from the previous month's close: the real one
// where it was reconciled.
func TestAccountStartBalanceIsThePreviousClose(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	itau := s.CreateAccount(ctx, "Itaú", "corriente", "100000", "2026-10", false)
	mustOK(t, "CreateAccount", itau.Error)
	spend := s.CreateExpense(ctx, "2026-11-05", "Feria", "", "", nil, KindUnico, "30000", 1)
	mustOK(t, "CreateExpense", spend.Error)
	mustOK(t, "SetExpenseAccount", s.SetExpenseAccount(ctx, spend.Data.ID, &itau.Data.ID).Error)

	oct := accountByName(t, s, "2026-10", "Itaú")
	wantMoney(t, "October start (opening balance)", oct.StartBalance, "100000")
	nov := accountByName(t, s, "2026-11", "Itaú")
	wantMoney(t, "November start", nov.StartBalance, "100000")
	wantMoney(t, "November close", nov.Balance, "70000")

	mustOK(t, "SetAccountReconciliation", s.SetAccountReconciliation(ctx, itau.Data.ID, "2026-11", "10000").Error)
	dec := accountByName(t, s, "2026-12", "Itaú")
	wantMoney(t, "December start (reconciled November)", dec.StartBalance, "10000")
	wantMoney(t, "December close", dec.Balance, "10000")
}

// A fixed charge on a card marked paid in its own month leaves the account then.
func TestAFixedCardChargeLeavesTheAccountWhenMarkedPaid(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	itau := s.CreateAccount(ctx, "Itaú", "corriente", "100000", "2026-08", false)
	mustOK(t, "CreateAccount", itau.Error)
	card := s.CreateCard(ctx, "Itaú Mastercard", "2000000", 24, "1234")
	mustOK(t, "CreateCard", card.Error)
	mustOK(t, "SetCardAccount", s.SetCardAccount(ctx, card.Data.ID, &itau.Data.ID).Error)
	fe := s.CreateFixedExpense(ctx, "Netflix", "", &card.Data.ID, "2026-08", "10000", 1, CurrencyCLP)
	mustOK(t, "CreateFixedExpense", fe.Error)
	wantMoney(t, "August close, unpaid", accountByName(t, s, "2026-08", "Itaú").Balance, "100000")

	mustOK(t, "SetFixedExpensePaid", s.SetFixedExpensePaid(ctx, fe.Data.ID, "2026-08", true).Error)
	at := time.Date(2026, 8, 28, 20, 0, 0, 0, time.Local)
	if _, err := s.db.NewUpdate().Model((*FixedExpensePayment)(nil)).Set("paid_at = ?", at).
		Where("fixed_expense_id = ? AND period = ?", fe.Data.ID, "2026-08").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	wantMoney(t, "August close, paid on the 28th", accountByName(t, s, "2026-08", "Itaú").Balance, "90000")
	if owed, ok := cardOwed(t, s, "2026-08", card.Data.ID); ok {
		t.Fatalf("owed = %+v, want nothing: paid within the month", owed)
	}
	// September's Netflix is still pending: paid in October.
	wantMoney(t, "September close", accountByName(t, s, "2026-09", "Itaú").Balance, "90000")
}

func TestSetCardPaymentDayValidation(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	card := s.CreateCard(ctx, "Visa", "500000", 20, "")
	mustOK(t, "CreateCard", card.Error)
	for _, bad := range []int{0, 32} {
		wantCode(t, "SetCardPaymentDay", s.SetCardPaymentDay(ctx, card.Data.ID, &bad).Error, shared.ErrValidation)
	}
	day := 5
	wantCode(t, "unknown card", s.SetCardPaymentDay(ctx, 999, &day).Error, shared.ErrNotFound)
	mustOK(t, "SetCardPaymentDay", s.SetCardPaymentDay(ctx, card.Data.ID, &day).Error)
	cards, err := s.ListCards(ctx)
	if err != nil || len(cards) != 1 || cards[0].PaymentDay == nil || *cards[0].PaymentDay != 5 {
		t.Fatalf("ListCards = %+v (err %v), want payment day 5", cards, err)
	}
	mustOK(t, "clear", s.SetCardPaymentDay(ctx, card.Data.ID, nil).Error)
	if cards, _ := s.ListCards(ctx); cards[0].PaymentDay != nil {
		t.Fatalf("payment day = %v, want cleared", *cards[0].PaymentDay)
	}
}

// A cutoff of 29–31 is kept (shorter months close on their last day,
// TestPeriodOf); a day outside the month is refused, never swapped for another.
func TestCardBillingDayValidation(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	card := s.CreateCard(ctx, "CMR", "500000", 31, "")
	mustOK(t, "CreateCard day 31", card.Error)
	if card.Data.BillingDay != 31 {
		t.Fatalf("billing day = %d, want 31", card.Data.BillingDay)
	}
	for _, bad := range []int{0, 32, 99} {
		wantCode(t, "CreateCard", s.CreateCard(ctx, "Visa", "0", bad, "").Error, shared.ErrValidation)
		wantCode(t, "UpdateCard", s.UpdateCard(ctx, card.Data.ID, "CMR", "500000", bad, "").Error, shared.ErrValidation)
	}
	mustOK(t, "UpdateCard day 29", s.UpdateCard(ctx, card.Data.ID, "CMR", "500000", 29, "").Error)
}
