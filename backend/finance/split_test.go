package finance

import (
	"fmt"
	"testing"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
)

func TestShareOut(t *testing.T) {
	parts := func(weights ...string) []ExpenseSplit {
		out := make([]ExpenseSplit, len(weights))
		for i, w := range weights {
			out[i] = ExpenseSplit{Category: string(rune('A' + i)), Amount: dec(t, w)}
		}
		return out
	}
	tests := []struct {
		name    string
		amount  string
		weights []string
		want    []string
	}{
		{"exact proportions", "10000", []string{"6000", "4000"}, []string{"6000", "4000"}},
		{"a cuota of a split total", "10000", []string{"20000", "10000"}, []string{"6667", "3333"}},
		{"the last part takes the remainder", "100", []string{"1", "1", "1"}, []string{"33", "33", "34"}},
		{"a refund (negative) shares the same way", "-100", []string{"1", "1", "1"}, []string{"-33", "-33", "-34"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shareOut(dec(t, tt.amount), parts(tt.weights...))
			total := dec(t, "0")
			for i, sh := range got {
				wantMoney(t, sh.Category, sh.Total, tt.want[i])
				total = total.Add(sh.Total)
			}
			wantMoney(t, "sum of shares", total, tt.amount)
		})
	}
}

func TestSetExpenseSplitsValidation(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	ex := s.CreateExpense(ctx, "2026-03-10", "Súper", "Comida", "", nil, KindUnico, "10000", 1)
	mustOK(t, "CreateExpense", ex.Error)
	trashed := s.CreateExpense(ctx, "2026-03-11", "Viejo", "", "", nil, KindUnico, "10000", 1)
	mustOK(t, "CreateExpense", trashed.Error)
	mustOK(t, "DeleteExpense", s.DeleteExpense(ctx, trashed.Data.ID).Error)
	two := []SplitInput{{"Comida", "6000"}, {"Farmacia", "4000"}}
	eleven := make([]SplitInput, 11)
	for i := range eleven {
		eleven[i] = SplitInput{Category: string(rune('a' + i)), Amount: "1"}
	}

	tests := []struct {
		name     string
		id       int64
		parts    []SplitInput
		wantCode string
	}{
		{"one part is not a split", ex.Data.ID, []SplitInput{{"Comida", "10000"}}, shared.ErrValidation},
		{"more than 10 parts", ex.Data.ID, eleven, shared.ErrValidation},
		{"the same category twice", ex.Data.ID, []SplitInput{{"Comida", "6000"}, {"comida", "4000"}}, shared.ErrValidation},
		{"the reserved category", ex.Data.ID, []SplitInput{{"Comida", "6000"}, {uncategorized, "4000"}}, shared.ErrValidation},
		{"a zero part", ex.Data.ID, []SplitInput{{"Comida", "10000"}, {"Farmacia", "0"}}, shared.ErrValidation},
		{"parts that do not add up", ex.Data.ID, []SplitInput{{"Comida", "6000"}, {"Farmacia", "3000"}}, shared.ErrValidation},
		{"unknown expense", 9999, two, shared.ErrNotFound},
		{"an expense in the trash is frozen", trashed.Data.ID, two, shared.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := s.SetExpenseSplits(ctx, tt.id, tt.parts); res.Error == nil || res.Error.Code != tt.wantCode {
				t.Fatalf("error = %+v, want code %s", res.Error, tt.wantCode)
			}
		})
	}

	// A valid split takes the largest part's category; an empty list undoes it.
	mustOK(t, "split", s.SetExpenseSplits(ctx, ex.Data.ID, []SplitInput{{"Farmacia", "4000"}, {"Hogar", "6000"}}).Error)
	if got := loadExpense(t, s, ex.Data.ID).Category; got != "Hogar" {
		t.Fatalf("category = %q, want the largest part's", got)
	}
	got := s.GetExpenseSplits(ctx, ex.Data.ID)
	mustOK(t, "GetExpenseSplits", got.Error)
	if want := []SplitInput{{"Farmacia", "4000"}, {"Hogar", "6000"}}; fmt.Sprint(got.Data) != fmt.Sprint(want) {
		t.Fatalf("parts = %+v, want %+v in order", got.Data, want)
	}
	mustOK(t, "unsplit", s.SetExpenseSplits(ctx, ex.Data.ID, nil).Error)
	if mv := movOf(t, s, "2026-03", ex.Data.ID); len(mv.Splits) != 0 {
		t.Fatalf("splits after undoing = %+v, want none", mv.Splits)
	}
	if got := s.GetExpenseSplits(ctx, ex.Data.ID); got.Error != nil || got.Data == nil || len(got.Data) != 0 {
		t.Fatalf("parts of an unsplit expense = %+v, want an empty list", got)
	}
	if got := s.GetExpenseSplits(ctx, trashed.Data.ID); got.Error == nil || got.Error.Code != shared.ErrNotFound {
		t.Fatalf("parts of a trashed expense = %+v, want not found", got)
	}
}

func movOf(t *testing.T, s *FinanceService, period string, expenseID int64) Movimiento {
	t.Helper()
	for _, mv := range monthly(t, s, period).Movimientos {
		if mv.Source == SourceCuota && mv.ExpenseID == expenseID {
			return mv
		}
	}
	t.Fatalf("expense %d not in %s", expenseID, period)
	return Movimiento{}
}

func catTotal(totals []CategoryTotal, category string) string {
	for _, c := range totals {
		if c.Category == category {
			return c.Total.String()
		}
	}
	return "0"
}

func TestSplitExpenseCountsInEachCategory(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "SetSalary", s.SetSalary(ctx, "2026-03", "1000000").Error)
	pharmacy := s.CreateCategory(ctx, "Farmacia")
	mustOK(t, "CreateCategory", pharmacy.Error)
	mustOK(t, "SetCategoryBudget", s.SetCategoryBudget(ctx, pharmacy.Data.ID, "2026-03", "3000").Error)
	run := s.CreateExpense(ctx, "2026-03-10", "Súper", "Comida", "", nil, KindUnico, "10000", 1)
	mustOK(t, "CreateExpense", run.Error)
	mustOK(t, "SetExpenseSplits", s.SetExpenseSplits(ctx, run.Data.ID, []SplitInput{{"Comida", "6000"}, {"Farmacia", "4000"}}).Error)
	// 30.000 in 3 cuotas split 20.000 / 10.000: each 10.000 cuota is 6.667 / 3.333.
	sofa := s.CreateExpense(ctx, "2026-03-12", "Sillón", "Hogar", "", nil, KindCuotas, "10000", 3)
	mustOK(t, "CreateExpense", sofa.Error)
	mustOK(t, "SetExpenseSplits", s.SetExpenseSplits(ctx, sofa.Data.ID, []SplitInput{{"Hogar", "20000"}, {"Regalos", "10000"}}).Error)

	sum := monthly(t, s, "2026-03")
	wantMoney(t, "gastos (the split changes nothing else)", sum.Gastos, "20000")
	for cat, want := range map[string]string{"Comida": "6000", "Farmacia": "4000", "Hogar": "6667", "Regalos": "3333"} {
		if got := catTotal(sum.PorCategoria, cat); got != want {
			t.Errorf("month %s = %s, want %s", cat, got, want)
		}
	}
	if mv := movOf(t, s, "2026-03", run.Data.ID); len(mv.Splits) != 2 || mv.Splits[1].Category != "Farmacia" {
		t.Fatalf("row splits = %+v, want its two shares", mv.Splits)
	}
	// The Farmacia budget sees its 4.000 share.
	if len(sum.Presupuestos) != 1 || !sum.Presupuestos[0].Over {
		t.Fatalf("budgets = %+v, want Farmacia over its 3.000 cap", sum.Presupuestos)
	}
	wantMoney(t, "budget spent", sum.Presupuestos[0].Spent, "4000")

	// A refund of the split run comes back in the same proportions.
	mustOK(t, "CreateRefund", s.CreateRefund(ctx, run.Data.ID, "2026-03", "1000", "devolución").Error)
	sum = monthly(t, s, "2026-03")
	if got := catTotal(sum.PorCategoria, "Farmacia"); got != "3600" {
		t.Fatalf("Farmacia after the refund = %s, want 3600", got)
	}

	// The year and the trend split it too.
	year := s.YearSummary(ctx, 2026)
	mustOK(t, "YearSummary", year.Error)
	for _, row := range year.Data.CategoriaMeses {
		if row.Category == "Farmacia" {
			wantMoney(t, "year Farmacia in March", row.Months[2], "3600")
		}
	}
	trend := s.SpendingTrend(ctx, "2026-03", 3)
	mustOK(t, "SpendingTrend", trend.Error)
	for _, c := range trend.Data.Categories {
		if c.Category == "Regalos" {
			wantMoney(t, "trend Regalos", c.Current, "3333")
		}
	}

	// Search finds it under any part's category, and a rename reaches the parts.
	found := s.SearchExpenses(ctx, ExpenseFilter{Category: "Farmacia"})
	mustOK(t, "SearchExpenses", found.Error)
	if found.Data.Count != 1 || found.Data.Items[0].Expense.ID != run.Data.ID || len(found.Data.Items[0].Splits) != 2 {
		t.Fatalf("search by a part's category = %+v, want the run with its two parts", found.Data)
	}
	mustOK(t, "UpdateCategory", s.UpdateCategory(ctx, pharmacy.Data.ID, "Salud").Error)
	if got := catTotal(monthly(t, s, "2026-03").PorCategoria, "Salud"); got != "3600" {
		t.Fatalf("after renaming Farmacia to Salud = %s, want 3600", got)
	}

	// A trashed split expense counts nowhere; restoring it brings its shares back.
	mustOK(t, "DeleteExpense", s.DeleteExpense(ctx, run.Data.ID).Error)
	if got := catTotal(monthly(t, s, "2026-03").PorCategoria, "Salud"); got != "0" {
		t.Fatalf("trashed split = %s, want 0", got)
	}
	mustOK(t, "RestoreExpense", s.RestoreExpense(ctx, run.Data.ID).Error)
	if got := catTotal(monthly(t, s, "2026-03").PorCategoria, "Salud"); got != "3600" {
		t.Fatalf("restored split = %s, want 3600", got)
	}
}

func TestSplitSurvivesTheBankMerge(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	card := s.CreateCard(ctx, "Itaú", "1000000", 24, "4321")
	mustOK(t, "CreateCard", card.Error)
	manual := s.CreateExpense(ctx, "2026-08-12", "Taxi", "Transporte", "", &card.Data.ID, KindUnico, "2340", 1)
	mustOK(t, "CreateExpense", manual.Error)
	mustOK(t, "SetExpenseSplits", s.SetExpenseSplits(ctx, manual.Data.ID, []SplitInput{{"Transporte", "1340"}, {"Trabajo", "1000"}}).Error)

	// The statement still sees ONE charge and merges into the expense.
	if got := importStatement(t, s, taxiStatement()); got.Merged != 1 || got.Added != 0 {
		t.Fatalf("import = %+v, want the split expense merged as one charge", got)
	}
	if mv := movOf(t, s, "2026-08", manual.Data.ID); len(mv.Splits) != 2 {
		t.Fatalf("splits after the merge = %+v, want them kept", mv.Splits)
	}
}
