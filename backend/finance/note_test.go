package finance

import (
	"strings"
	"testing"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
)

func movNote(t *testing.T, s *FinanceService, period string, expenseID int64) string {
	t.Helper()
	for _, mv := range monthly(t, s, period).Movimientos {
		if mv.Source == SourceCuota && mv.ExpenseID == expenseID {
			return mv.Note
		}
	}
	t.Fatalf("expense %d not in %s", expenseID, period)
	return ""
}

func TestSetExpenseNote(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	gift := s.CreateExpense(ctx, "2026-02-10", "Perfume", "Regalos", "", nil, KindUnico, "45000", 1)
	mustOK(t, "CreateExpense", gift.Error)
	trashed := s.CreateExpense(ctx, "2026-02-11", "Viejo", "", "", nil, KindUnico, "1000", 1)
	mustOK(t, "CreateExpense", trashed.Error)
	mustOK(t, "DeleteExpense", s.DeleteExpense(ctx, trashed.Data.ID).Error)

	tests := []struct {
		name     string
		id       int64
		note     string
		wantCode string // "" = success
		wantNote string
	}{
		{name: "saves a trimmed note", id: gift.Data.ID, note: "  Cumpleaños de la Cami  ", wantNote: "Cumpleaños de la Cami"},
		{name: "500 characters fit", id: gift.Data.ID, note: strings.Repeat("ñ", maxNoteLen), wantNote: strings.Repeat("ñ", maxNoteLen)},
		{name: "longer is a validation error", id: gift.Data.ID, note: strings.Repeat("a", maxNoteLen+1), wantCode: shared.ErrValidation},
		{name: "an empty note clears it", id: gift.Data.ID, note: "   ", wantNote: ""},
		{name: "unknown expense", id: 9999, note: "x", wantCode: shared.ErrNotFound},
		{name: "an expense in the trash is frozen", id: trashed.Data.ID, note: "x", wantCode: shared.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := s.SetExpenseNote(ctx, tt.id, tt.note)
			if tt.wantCode != "" {
				if res.Error == nil || res.Error.Code != tt.wantCode {
					t.Fatalf("error = %+v, want code %s", res.Error, tt.wantCode)
				}
				return
			}
			mustOK(t, "SetExpenseNote", res.Error)
			if got := movNote(t, s, "2026-02", tt.id); got != tt.wantNote {
				t.Fatalf("Movimiento.Note = %q, want %q", got, tt.wantNote)
			}
		})
	}
}

func TestNoteSurvivesEditsAndTheBankMerge(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	card := s.CreateCard(ctx, "Itaú", "1000000", 24, "4321")
	mustOK(t, "CreateCard", card.Error)
	manual := s.CreateExpense(ctx, "2026-08-12", "Taxi", "", "", &card.Data.ID, KindUnico, "2340", 1)
	mustOK(t, "CreateExpense", manual.Error)
	mustOK(t, "SetExpenseNote", s.SetExpenseNote(ctx, manual.Data.ID, "reembolsable por la empresa").Error)

	edit := s.UpdateExpense(ctx, manual.Data.ID, "2026-08-12", "Taxi al aeropuerto", "Transporte", "", &card.Data.ID, KindUnico, "2340", 1)
	mustOK(t, "UpdateExpense", edit.Error)
	if got := loadExpense(t, s, manual.Data.ID).Note; got != "reembolsable por la empresa" {
		t.Fatalf("after UpdateExpense note = %q", got)
	}

	// The bank wins on date, amount and month; the user's words stay.
	if got := importStatement(t, s, taxiStatement()); got.Merged != 1 {
		t.Fatalf("import = %+v, want the hand-entered taxi merged", got)
	}
	merged := loadExpense(t, s, manual.Data.ID)
	if merged.Note != "reembolsable por la empresa" || merged.BankDescription == "" {
		t.Fatalf("after merge = %+v, want the note kept and the bank's descriptor added", merged)
	}
}

func TestSearchFindsTheNoteIgnoringAccents(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	ex := s.CreateExpense(ctx, "2026-03-05", "Starbucks", "Comida", "", nil, KindUnico, "4500", 1)
	mustOK(t, "CreateExpense", ex.Error)
	mustOK(t, "other", s.CreateExpense(ctx, "2026-03-06", "Jumbo", "Comida", "", nil, KindUnico, "30000", 1).Error)
	mustOK(t, "SetExpenseNote", s.SetExpenseNote(ctx, ex.Data.ID, "Café con el equipo").Error)

	res := s.SearchExpenses(ctx, ExpenseFilter{Text: "cafe"})
	mustOK(t, "SearchExpenses", res.Error)
	if res.Data.Count != 1 || res.Data.Items[0].Expense.ID != ex.Data.ID || res.Data.Items[0].Expense.Note != "Café con el equipo" {
		t.Fatalf("search = %+v, want only the expense whose note says «Café»", res.Data)
	}
}
