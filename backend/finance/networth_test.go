package finance

import (
	"testing"
	"time"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
)

// netWorthCase is a profile with a checking account that gets the salary, a
// card paid from it the month after each statement, a single purchase and a
// purchase in three cuotas (July), a receivable and a savings account a goal
// follows (from August).
func netWorthCase(t *testing.T) (*FinanceService, int64, int64) {
	t.Helper()
	ctx := t.Context()
	s := newTestService(t)
	checking := s.CreateAccount(ctx, "Corriente", "corriente", "1000000", "2026-07", true)
	mustOK(t, "CreateAccount", checking.Error)
	for _, p := range []string{"2026-07", "2026-08", "2026-09"} {
		mustOK(t, "SetSalary "+p, s.SetSalary(ctx, p, "2000000").Error)
	}
	card := s.CreateCard(ctx, "Visa", "3000000", 24, "1111")
	mustOK(t, "CreateCard", card.Error)
	mustOK(t, "SetCardAccount", s.SetCardAccount(ctx, card.Data.ID, &checking.Data.ID).Error)
	// July: 100.000 at once and 300.000 in 3 cuotas (Jul, Aug, Sep), both billed in July.
	mustOK(t, "unico", s.CreateExpense(ctx, "2026-07-10", "Zapatillas", "", "", &card.Data.ID, KindUnico, "100000", 1).Error)
	tv := s.CreateExpense(ctx, "2026-07-15", "Televisor", "", "", &card.Data.ID, KindCuotas, "100000", 3)
	mustOK(t, "cuotas", tv.Error)
	return s, checking.Data.ID, tv.Data.ID
}

func netWorth(t *testing.T, s *FinanceService, from, to string) map[string]NetWorthMonth {
	t.Helper()
	res := s.NetWorthHistory(t.Context(), from, to)
	mustOK(t, "NetWorthHistory", res.Error)
	out := map[string]NetWorthMonth{}
	for _, m := range res.Data {
		out[m.Period] = m
	}
	return out
}

func TestNetWorthHistory(t *testing.T) {
	s, _, _ := netWorthCase(t)
	h := netWorth(t, s, "2026-07", "2026-09")

	// July: 1.000.000 + salary; the card's July statement (100.000 + cuota 1)
	// is paid in August, and cuotas 2–3 are not billed yet.
	jul := h["2026-07"]
	wantMoney(t, "jul cuentas", jul.Cuentas, "3000000")
	wantMoney(t, "jul deuda", jul.DeudaTarjetas, "200000")
	wantMoney(t, "jul por facturar", jul.CuotasPorFacturar, "200000")
	wantMoney(t, "jul patrimonio", jul.Patrimonio, "2600000")
	// August: + salary − July's statement; cuota 2 billed (owed), cuota 3 to come.
	aug := h["2026-08"]
	wantMoney(t, "aug cuentas", aug.Cuentas, "4800000")
	wantMoney(t, "aug deuda", aug.DeudaTarjetas, "100000")
	wantMoney(t, "aug por facturar", aug.CuotasPorFacturar, "100000")
	wantMoney(t, "aug patrimonio", aug.Patrimonio, "4600000")
	// Buying on the card never changes net worth by itself: only earning and
	// spending do — September only adds the salary.
	sep := h["2026-09"]
	wantMoney(t, "sep patrimonio", sep.Patrimonio, "6600000")
	if jul.Conciliado || len(h) != 3 {
		t.Fatalf("history = %+v, want 3 unreconciled months", h)
	}
}

// July's statement marked paid on the 28th left the account in July: no card
// debt at July's close, the same net worth (paying a debt moves no worth).
func TestNetWorthCountsAStatementPaidWithinItsMonth(t *testing.T) {
	ctx := t.Context()
	s, _, _ := netWorthCase(t)
	var july []Installment
	if err := s.db.NewSelect().Model(&july).Where("period = ?", "2026-07").Scan(ctx); err != nil {
		t.Fatal(err)
	}
	paidOn := time.Date(2026, 7, 28, 20, 0, 0, 0, time.Local)
	for _, inst := range july {
		mustOK(t, "SetInstallmentPaid", s.SetInstallmentPaid(ctx, inst.ID, true).Error)
		if _, err := s.db.NewUpdate().Model((*Installment)(nil)).Set("paid_at = ?", paidOn).Where("id = ?", inst.ID).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	jul := netWorth(t, s, "2026-07", "2026-07")["2026-07"]
	wantMoney(t, "jul cuentas", jul.Cuentas, "2800000")
	wantMoney(t, "jul deuda", jul.DeudaTarjetas, "0")
	wantMoney(t, "jul patrimonio", jul.Patrimonio, "2600000")
}

func TestNetWorthReceivablesReconciliationAndGoals(t *testing.T) {
	ctx := t.Context()
	s, checking, tv := netWorthCase(t)

	// The friend owes 50.000 of the TV from July; it is settled in September.
	owed := s.CreateReceivable(ctx, tv, "Camila", "50000")
	mustOK(t, "CreateReceivable", owed.Error)
	mustOK(t, "SettleReceivable", s.SettleReceivable(ctx, owed.Data.ID, "2026-09").Error)
	// A savings account opened in August that a goal follows.
	savings := s.CreateAccount(ctx, "Ahorro", "ahorro", "500000", "2026-08", false)
	mustOK(t, "CreateAccount", savings.Error)
	goal := s.CreateSavingsGoal(ctx, "Vacaciones", "2000000", "")
	mustOK(t, "CreateSavingsGoal", goal.Error)
	mustOK(t, "SetSavingsGoalAccount", s.SetSavingsGoalAccount(ctx, goal.Data.ID, &savings.Data.ID).Error)
	// August is reconciled: the bank says 4.750.000 (the app computed 4.800.000).
	mustOK(t, "SetAccountReconciliation", s.SetAccountReconciliation(ctx, checking, "2026-08", "4750000").Error)
	mustOK(t, "SetAccountReconciliation", s.SetAccountReconciliation(ctx, savings.Data.ID, "2026-08", "500000").Error)

	h := netWorth(t, s, "2026-07", "2026-09")
	wantMoney(t, "jul por cobrar", h["2026-07"].PorCobrar, "50000")
	wantMoney(t, "aug por cobrar", h["2026-08"].PorCobrar, "50000")
	wantMoney(t, "sep por cobrar (settled)", h["2026-09"].PorCobrar, "0")
	// The settled receivable comes back as a refund to the checking account (September).

	aug := h["2026-08"]
	wantMoney(t, "aug en metas", aug.EnMetas, "500000")
	wantMoney(t, "aug cuentas (real balances)", aug.Cuentas, "5250000")
	if !aug.Conciliado || h["2026-07"].Conciliado {
		t.Fatalf("conciliado jul/aug = %v/%v, want false/true", h["2026-07"].Conciliado, aug.Conciliado)
	}
	// The goal-backed account is counted once (in Cuentas, shown as EnMetas).
	wantMoney(t, "aug patrimonio", aug.Patrimonio, "5100000") // 5.250.000 − 100.000 − 100.000 + 50.000

	// Agreement with Conciliar: for a fully reconciled month,
	// Cuentas − DeudaTarjetas == AccountsClosing.Total + Saved.
	closing := s.AccountsClosing(ctx, "2026-08")
	mustOK(t, "AccountsClosing", closing.Error)
	wantMoney(t, "agreement", aug.Cuentas.Sub(aug.DeudaTarjetas), closing.Data.Total.Add(closing.Data.Saved).String())
}

func TestNetWorthLeavesOutTheTrashAndEmptyProfiles(t *testing.T) {
	ctx := t.Context()
	empty := newTestService(t)
	res := empty.NetWorthHistory(ctx, "2026-07", "2026-09")
	mustOK(t, "NetWorthHistory", res.Error)
	if res.Data == nil || len(res.Data) != 0 {
		t.Fatalf("no accounts = %+v, want an empty list", res.Data)
	}

	s, _, tv := netWorthCase(t)
	mustOK(t, "DeleteExpense", s.DeleteExpense(ctx, tv).Error)
	jul := netWorth(t, s, "2026-07", "2026-07")["2026-07"]
	wantMoney(t, "jul deuda without the trashed TV", jul.DeudaTarjetas, "100000")
	wantMoney(t, "jul por facturar without the trashed TV", jul.CuotasPorFacturar, "0")
}

func TestNetWorthHistoryValidation(t *testing.T) {
	s := newTestService(t)
	future := addMonths(currentPeriod(), 1)
	tests := []struct{ name, from, to string }{
		{"invalid period", "2026-13", "2026-12"},
		{"from after to", "2026-09", "2026-07"},
		{"a month not closed yet", currentPeriod(), future},
		{"more than 36 months", "2020-01", "2026-01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := s.NetWorthHistory(t.Context(), tt.from, tt.to)
			if res.Error == nil || res.Error.Code != shared.ErrValidation {
				t.Fatalf("error = %+v, want a validation error", res.Error)
			}
		})
	}
}
