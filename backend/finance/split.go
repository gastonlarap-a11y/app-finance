package finance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/uptrace/bun"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/types"
)

// A split expense spreads one charge over several categories (the supermarket
// run that was half pharmacy). The expense stays ONE charge — its cuotas, the
// card statement, the bank merge and refunds see a single expense — and only
// the per-category sums change: each cuota and each refund is shared out in the
// parts' proportions (shareOut). Parts are weights: if the bank merge or an edit
// changes the expense's total later, the shares stay proportional.

const (
	minSplitParts = 2
	maxSplitParts = 10
)

// ExpenseSplit is one part of a split expense.
type ExpenseSplit struct {
	bun.BaseModel `bun:"table:expense_splits,alias:spl"`

	ID        int64         `bun:"id,pk,autoincrement" json:"id"`
	UserID    int64         `bun:"user_id,notnull" json:"userId"`
	ExpenseID int64         `bun:"expense_id,notnull" json:"expenseId"`
	Position  int           `bun:"position,notnull" json:"position"`
	Category  string        `bun:"category,notnull" json:"category"`
	Amount    types.Decimal `bun:"amount,notnull" json:"amount"`
}

// SplitInput is one part as the expense form sends it.
type SplitInput struct {
	Category string `json:"category"`
	Amount   string `json:"amount"`
}

// SetExpenseSplits divides an expense between categories, replacing any earlier
// split; an empty list undoes it. The parts (2 to 10, distinct categories,
// positive amounts) must add up to the expense's total, and the expense takes
// the category of its largest part, so everything that reads one category
// (recurring detection, merchant rules) stays sensible.
func (s *FinanceService) SetExpenseSplits(ctx context.Context, expenseID int64, parts []SplitInput) OpResult {
	uid := s.uid()
	ex := new(Expense)
	if err := s.db.NewSelect().Model(ex).Where("id = ? AND user_id = ?", expenseID, uid).Scan(ctx); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return OpResult{Error: shared.NewError(shared.ErrNotFound, "gasto no encontrado")}
		}
		return OpResult{Error: internalErr(err)}
	}
	if len(parts) == 0 {
		if _, err := s.db.NewDelete().Model((*ExpenseSplit)(nil)).Where("expense_id = ? AND user_id = ?", expenseID, uid).Exec(ctx); err != nil {
			return OpResult{Error: internalErr(err)}
		}
		return OpResult{}
	}
	splits, aerr := validSplits(uid, ex, parts)
	if aerr != nil {
		return OpResult{Error: aerr}
	}
	largest := splits[0]
	for _, p := range splits[1:] {
		if p.Amount.GT(largest.Amount) {
			largest = p
		}
	}
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewDelete().Model((*ExpenseSplit)(nil)).Where("expense_id = ? AND user_id = ?", expenseID, uid).Exec(ctx); err != nil {
			return err
		}
		if _, err := tx.NewInsert().Model(&splits).Exec(ctx); err != nil {
			return err
		}
		_, err := tx.NewUpdate().Model((*Expense)(nil)).Set("category = ?", largest.Category).
			Where("id = ? AND user_id = ?", expenseID, uid).Exec(ctx)
		return err
	})
	if err != nil {
		return OpResult{Error: appErr(err)}
	}
	return OpResult{}
}

// GetExpenseSplits returns the parts of a live expense of the active user, in
// order (empty when it is not split): what the expense form edits.
func (s *FinanceService) GetExpenseSplits(ctx context.Context, expenseID int64) ExpenseSplitsResult {
	uid := s.uid()
	exists, err := s.db.NewSelect().Model((*Expense)(nil)).Where("id = ? AND user_id = ?", expenseID, uid).Exists(ctx)
	if err != nil {
		return ExpenseSplitsResult{Error: internalErr(err)}
	}
	if !exists {
		return ExpenseSplitsResult{Error: shared.NewError(shared.ErrNotFound, "gasto no encontrado")}
	}
	parts, err := splitPartsByExpense(ctx, s.db, uid, []int64{expenseID})
	if err != nil {
		return ExpenseSplitsResult{Error: internalErr(err)}
	}
	return ExpenseSplitsResult{Data: orEmpty(parts[expenseID])}
}

// splitPartsByExpense loads the parts of the given expenses, keyed by expense,
// as the form and the search show them.
func splitPartsByExpense(ctx context.Context, idb bun.IDB, uid int64, ids []int64) (map[int64][]SplitInput, error) {
	out := map[int64][]SplitInput{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []ExpenseSplit
	if err := idb.NewSelect().Model(&rows).Where("user_id = ? AND expense_id IN (?)", uid, bun.List(ids)).
		Order("expense_id ASC", "position ASC").Scan(ctx); err != nil {
		return nil, fmt.Errorf("expense splits: %w", err)
	}
	for _, r := range rows {
		out[r.ExpenseID] = append(out[r.ExpenseID], SplitInput{Category: r.Category, Amount: r.Amount.String()})
	}
	return out, nil
}

func orEmpty(parts []SplitInput) []SplitInput {
	if parts == nil {
		return []SplitInput{}
	}
	return parts
}

func validSplits(uid int64, ex *Expense, parts []SplitInput) ([]ExpenseSplit, *shared.AppError) {
	if len(parts) < minSplitParts || len(parts) > maxSplitParts {
		return nil, shared.NewError(shared.ErrValidation, fmt.Sprintf("divide el gasto en %d a %d partes", minSplitParts, maxSplitParts))
	}
	seen := map[string]bool{}
	sum := types.Zero()
	out := make([]ExpenseSplit, 0, len(parts))
	for i, p := range parts {
		cat, aerr := validCategoryName(p.Category)
		if aerr != nil {
			return nil, aerr
		}
		key := strings.ToLower(cat)
		if seen[key] {
			return nil, shared.NewError(shared.ErrValidation, "«"+cat+"» está dos veces: usa una parte por categoría")
		}
		seen[key] = true
		amt, aerr := positiveAmount(p.Amount, "el monto de cada parte")
		if aerr != nil {
			return nil, aerr
		}
		sum = sum.Add(amt)
		out = append(out, ExpenseSplit{UserID: uid, ExpenseID: ex.ID, Position: i, Category: cat, Amount: amt})
	}
	if total := expenseTotal(ex); sum.Cmp(total) != 0 {
		return nil, shared.NewError(shared.ErrValidation,
			fmt.Sprintf("las partes suman %s y el gasto es de %s", sum.String(), total.String()))
	}
	return out, nil
}

// expenseTotal is what an expense costs in all: its cuota times the number of
// cuotas (the total the search and the forms show).
func expenseTotal(ex *Expense) types.Decimal {
	return ex.InstallmentAmount.MulInt(int64(max(ex.InstallmentsTotal, 1)))
}

// splitter knows every split expense of a user, to share amounts out by category.
type splitter map[int64][]ExpenseSplit

func (s *FinanceService) loadSplitter(ctx context.Context, idb bun.IDB, uid int64) (splitter, error) {
	var rows []ExpenseSplit
	if err := idb.NewSelect().Model(&rows).Where("user_id = ?", uid).Order("expense_id ASC", "position ASC").Scan(ctx); err != nil {
		return nil, fmt.Errorf("expense splits: %w", err)
	}
	out := splitter{}
	for _, r := range rows {
		out[r.ExpenseID] = append(out[r.ExpenseID], r)
	}
	return out, nil
}

// each calls add with every category share of `amount` (a cuota, a refund…)
// of expense expenseID, whose own category is `category` when it is not split.
func (sp splitter) each(expenseID int64, category string, amount types.Decimal, add func(category string, share types.Decimal)) {
	parts := sp[expenseID]
	if len(parts) == 0 {
		add(category, amount)
		return
	}
	for _, sh := range shareOut(amount, parts) {
		add(sh.Category, sh.Total)
	}
}

// shares lists the category shares of `amount` for expenseID (nil when it is
// not split): what the month view shows under a split expense's row.
func (sp splitter) shares(expenseID int64, amount types.Decimal) []CategoryTotal {
	if len(sp[expenseID]) == 0 {
		return nil
	}
	return shareOut(amount, sp[expenseID])
}

// shareOut divides amount in the parts' proportions, rounded to whole pesos;
// the last part takes the remainder, so the shares always add up exactly.
func shareOut(amount types.Decimal, parts []ExpenseSplit) []CategoryTotal {
	weight := types.Zero()
	for _, p := range parts {
		weight = weight.Add(p.Amount)
	}
	out := make([]CategoryTotal, len(parts))
	left := amount
	for i, p := range parts {
		share := left
		if i < len(parts)-1 && !weight.IsZero() {
			share = amount.MulDivRound(p.Amount, weight)
		}
		left = left.Sub(share)
		out[i] = CategoryTotal{Category: p.Category, Total: share}
	}
	return out
}
