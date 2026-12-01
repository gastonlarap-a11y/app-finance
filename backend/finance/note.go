package finance

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
)

// maxNoteLen bounds an expense note, in characters (runes, like maxTagLen).
const maxNoteLen = 500

// SetExpenseNote saves the user's free-text note on an expense ("" clears it).
// A separate call, like SetExpenseTags/Currency/Account: the expense's own
// fields (and the bank merge, which only writes the bank's) never touch it.
// An expense in the trash is frozen: bun's soft-delete filter leaves it out.
func (s *FinanceService) SetExpenseNote(ctx context.Context, expenseID int64, note string) OpResult {
	note = strings.TrimSpace(note)
	if n := utf8.RuneCountInString(note); n > maxNoteLen {
		return OpResult{Error: shared.NewError(shared.ErrValidation, fmt.Sprintf("la nota supera los %d caracteres (tiene %d)", maxNoteLen, n))}
	}
	res, err := s.db.NewUpdate().Model((*Expense)(nil)).
		Set("note = ?", note).
		Where("id = ? AND user_id = ?", expenseID, s.uid()).Exec(ctx)
	return OpResult{Error: requireOne(res, err, "gasto no encontrado")}
}
