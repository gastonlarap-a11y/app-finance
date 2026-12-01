package finance

import (
	"fmt"
	"testing"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
)

// cashFlowAt runs the forecast as if the current month were cur (the exported
// method uses today's month).
func cashFlowAt(t *testing.T, s *FinanceService, from string, months int, cur string) *CashFlow {
	t.Helper()
	out, err := s.cashFlowForecast(t.Context(), s.uid(), from, months, cur)
	if err != nil {
		t.Fatalf("cashFlowForecast: %v", err)
	}
	return out
}

// spendingHistory: one-off purchases of 90.000 (Jul), 60.000 (Aug) and
// 150.000 (Sep) — an average of 100.000 — plus 300.000 in 3 cuotas in August,
// which is committed spending, not variable.
func spendingHistory(t *testing.T) *FinanceService {
	t.Helper()
	ctx := t.Context()
	s := newTestService(t)
	for _, p := range []string{"2026-07", "2026-08", "2026-09", "2026-10", "2026-11"} {
		mustOK(t, "SetSalary "+p, s.SetSalary(ctx, p, "2000000").Error)
	}
	for _, e := range []struct{ date, amount string }{{"2026-07-05", "90000"}, {"2026-08-05", "60000"}, {"2026-09-05", "150000"}} {
		mustOK(t, "one-off "+e.date, s.CreateExpense(ctx, e.date, "Super", "Comida", "", nil, KindUnico, e.amount, 1).Error)
	}
	mustOK(t, "cuotas", s.CreateExpense(ctx, "2026-08-10", "Sillón", "Hogar", "", nil, KindCuotas, "100000", 3).Error)
	return s
}

func TestCashFlowEstimatesVariableSpending(t *testing.T) {
	ctx := t.Context()
	s := spendingHistory(t)
	// 30.000 already spent once in October (the current month).
	mustOK(t, "october", s.CreateExpense(ctx, "2026-10-03", "Farmacia", "Salud", "", nil, KindUnico, "30000", 1).Error)

	cf := cashFlowAt(t, s, "2026-09", 3, "2026-10")
	if cf.Variable.From != "2026-07" || cf.Variable.To != "2026-09" || cf.Variable.Months != 3 {
		t.Fatalf("window = %+v, want Jul–Sep (3 months)", cf.Variable)
	}
	wantMoney(t, "average", cf.Variable.Average, "100000")
	sep, oct, nov := cf.Months[0], cf.Months[1], cf.Months[2]
	wantMoney(t, "past month: no estimate", sep.GastoVariable, "0")
	wantMoney(t, "current month: average − already spent", oct.GastoVariable, "70000")
	wantMoney(t, "future month: the average", nov.GastoVariable, "100000")
	wantMoney(t, "sep estimated balance", sep.SaldoEstimado, sep.SaldoProyectado.String())
	wantMoney(t, "oct estimated balance", oct.SaldoEstimado, oct.SaldoProyectado.Sub(dec(t, "70000")).String())
	wantMoney(t, "nov estimated balance", nov.SaldoEstimado, nov.SaldoProyectado.Sub(dec(t, "170000")).String())

	// What is committed is exactly CommitmentsForecast's.
	committed := s.CommitmentsForecast(ctx, "2026-09", 3)
	mustOK(t, "CommitmentsForecast", committed.Error)
	for i, fm := range committed.Data {
		// Printed, not ==: equal decimals may differ in their internal exponent.
		if fmt.Sprintf("%+v", cf.Months[i].ForecastMonth) != fmt.Sprintf("%+v", fm) {
			t.Fatalf("month %s committed = %+v, want %+v", fm.Period, cf.Months[i].ForecastMonth, fm)
		}
	}
}

func TestCashFlowRefundsAndShortHistory(t *testing.T) {
	ctx := t.Context()
	t.Run("refunds of one-off purchases lower the average", func(t *testing.T) {
		s := spendingHistory(t)
		var july int64
		res := s.SearchExpenses(ctx, ExpenseFilter{FromPeriod: "2026-07", ToPeriod: "2026-07"})
		mustOK(t, "SearchExpenses", res.Error)
		july = res.Data.Items[0].Expense.ID
		mustOK(t, "CreateRefund", s.CreateRefund(ctx, july, "2026-08", "30000", "devolución").Error)
		wantMoney(t, "average net of refunds", cashFlowAt(t, s, "2026-10", 1, "2026-10").Variable.Average, "90000")
	})
	t.Run("a profile younger than the window averages what it has", func(t *testing.T) {
		s := newTestService(t)
		mustOK(t, "one-off", s.CreateExpense(ctx, "2026-09-05", "Super", "", "", nil, KindUnico, "80000", 1).Error)
		cf := cashFlowAt(t, s, "2026-10", 1, "2026-10")
		if cf.Variable.From != "2026-09" || cf.Variable.Months != 1 {
			t.Fatalf("window = %+v, want only September", cf.Variable)
		}
		wantMoney(t, "average of one month", cf.Variable.Average, "80000")
	})
	t.Run("without history there is no estimate", func(t *testing.T) {
		s := newTestService(t)
		mustOK(t, "SetSalary", s.SetSalary(ctx, "2026-10", "2000000").Error)
		cf := cashFlowAt(t, s, "2026-10", 2, "2026-10")
		if cf.Variable.Months != 0 || cf.Variable.From != "" || !cf.Variable.Average.IsZero() {
			t.Fatalf("variable = %+v, want none", cf.Variable)
		}
		for _, m := range cf.Months {
			wantMoney(t, m.Period+" estimate", m.SaldoEstimado, m.SaldoProyectado.String())
		}
	})
}

func TestCashFlowReceivablesAndReconciliation(t *testing.T) {
	ctx := t.Context()
	s := spendingHistory(t)
	res := s.SearchExpenses(ctx, ExpenseFilter{FromPeriod: "2026-09", ToPeriod: "2026-09"})
	mustOK(t, "SearchExpenses", res.Error)
	mustOK(t, "CreateReceivable", s.CreateReceivable(ctx, res.Data.Items[0].Expense.ID, "Camila", "50000").Error)

	// Pending receivables come back in the current month…
	cf := cashFlowAt(t, s, "2026-09", 3, "2026-10")
	wantMoney(t, "pending", cf.PorCobrar, "50000")
	if cf.PorCobrarEn != "2026-10" {
		t.Fatalf("PorCobrarEn = %q, want the current month", cf.PorCobrarEn)
	}
	oct, nov := cf.Months[1], cf.Months[2]
	wantMoney(t, "oct receivables", oct.PorCobrar, "50000")
	wantMoney(t, "oct estimate", oct.SaldoEstimado, oct.SaldoProyectado.Sub(dec(t, "100000")).Add(dec(t, "50000")).String())
	// …or in `from` when the horizon starts later.
	if later := cashFlowAt(t, s, "2026-11", 2, "2026-10"); later.PorCobrarEn != "2026-11" {
		t.Fatalf("later PorCobrarEn = %q, want 2026-11", later.PorCobrarEn)
	}

	// A reconciled close restarts the estimate at the real balance.
	mustOK(t, "SetReconciliation", s.SetReconciliation(ctx, "2026-10", "1234567").Error)
	cf = cashFlowAt(t, s, "2026-09", 3, "2026-10")
	oct, nov = cf.Months[1], cf.Months[2]
	wantMoney(t, "reconciled oct", oct.SaldoEstimado, "1234567")
	wantMoney(t, "nov after the restart", nov.SaldoEstimado, nov.SaldoProyectado.Sub(dec(t, "100000")).String())
}

func TestCashFlowForecastValidation(t *testing.T) {
	s := newTestService(t)
	for _, tt := range []struct {
		name, from string
		months     int
	}{{"invalid period", "2026-13", 6}, {"no months", "2026-10", 0}, {"more than 36 months", "2026-10", 37}} {
		t.Run(tt.name, func(t *testing.T) {
			if res := s.CashFlowForecast(t.Context(), tt.from, tt.months); res.Error == nil || res.Error.Code != shared.ErrValidation {
				t.Fatalf("error = %+v, want a validation error", res.Error)
			}
		})
	}
}
