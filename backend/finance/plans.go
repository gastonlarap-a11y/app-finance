package finance

import (
	"context"
	"sort"

	"github.com/uptrace/bun"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/types"
)

// InstallmentPlan is a purchase in cuotas that still bills after a month:
// how much of it is left, and when it ends (the month after LastPeriod the
// card stops carrying it). By month, not by paid status, like a Movimiento's
// soFar/remaining.
type InstallmentPlan struct {
	ExpenseID      int64         `json:"expenseId"`
	Description    string        `json:"description"`
	Merchant       string        `json:"merchant"`
	Category       string        `json:"category"`
	CardID         *int64        `json:"cardId"`
	CardName       string        `json:"cardName"`
	Total          int           `json:"total"`          // cuotas of the plan
	RemainingCount int           `json:"remainingCount"` // cuotas billed after the month
	Remaining      types.Decimal `json:"remaining"`      // what those add up to
	Monthly        types.Decimal `json:"monthly"`        // the next of them
	LastPeriod     string        `json:"lastPeriod"`     // the month of its last cuota
}

// PlanMonth is what the plans bill in one month after the asked one.
type PlanMonth struct {
	Period string        `json:"period"`
	Amount types.Decimal `json:"amount"`
}

type InstallmentPlans struct {
	Plans     []InstallmentPlan `json:"plans"`  // the one ending first first
	Months    []PlanMonth       `json:"months"` // every month from the next one to the last cuota, oldest first
	Remaining types.Decimal     `json:"remaining"`
}

type InstallmentPlansResult struct {
	Data  *InstallmentPlans `json:"data,omitempty"`
	Error *shared.AppError  `json:"error,omitempty"`
}

// ActiveInstallmentPlans lists the active user's purchases in cuotas (of live
// expenses) with cuotas billed after `period`, and what they bill month by
// month from then on: "¿cuándo se me libera la tarjeta?".
func (s *FinanceService) ActiveInstallmentPlans(ctx context.Context, period string) InstallmentPlansResult {
	if !validPeriod(period) {
		return InstallmentPlansResult{Error: invalidPeriod()}
	}
	out, err := s.activeInstallmentPlans(ctx, s.uid(), period)
	if err != nil {
		return InstallmentPlansResult{Error: internalErr(err)}
	}
	return InstallmentPlansResult{Data: out}
}

func (s *FinanceService) activeInstallmentPlans(ctx context.Context, uid int64, period string) (*InstallmentPlans, error) {
	var insts []Installment
	if err := s.db.NewSelect().Model(&insts).
		Join("JOIN expenses AS ex ON ex.id = inst.expense_id AND ex.deleted_at IS NULL").
		Where("inst.user_id = ? AND inst.total > 1 AND inst.period > ?", uid, period).
		Order("inst.period ASC", "inst.number ASC").Scan(ctx); err != nil {
		return nil, err
	}
	out := &InstallmentPlans{Plans: []InstallmentPlan{}, Months: []PlanMonth{}, Remaining: types.Zero()}
	if len(insts) == 0 {
		return out, nil
	}

	byExpense := map[int64]*InstallmentPlan{}
	byMonth := map[string]types.Decimal{}
	ids := []int64{}
	last := period
	for _, inst := range insts {
		p, ok := byExpense[inst.ExpenseID]
		if !ok {
			// Ordered by month: the first one seen is the next cuota.
			p = &InstallmentPlan{ExpenseID: inst.ExpenseID, Total: inst.Total, Remaining: types.Zero(), Monthly: inst.Amount}
			byExpense[inst.ExpenseID] = p
			ids = append(ids, inst.ExpenseID)
		}
		p.RemainingCount++
		p.Remaining = p.Remaining.Add(inst.Amount)
		p.LastPeriod = max(p.LastPeriod, inst.Period)
		m, ok := byMonth[inst.Period]
		if !ok {
			m = types.Zero()
		}
		byMonth[inst.Period] = m.Add(inst.Amount)
		out.Remaining = out.Remaining.Add(inst.Amount)
		last = max(last, inst.Period)
	}

	var expenses []Expense
	if err := s.db.NewSelect().Model(&expenses).
		Where("ex.user_id = ? AND ex.id IN (?)", uid, bun.List(ids)).Scan(ctx); err != nil {
		return nil, err
	}
	cardByID, err := s.cardMapAll(ctx, uid)
	if err != nil {
		return nil, err
	}
	for _, ex := range expenses {
		p := byExpense[ex.ID]
		p.Description, p.Merchant, p.Category, p.CardID = ex.Description, ex.Merchant, ex.Category, ex.CardID
		if ex.CardID != nil {
			p.CardName = cardByID[*ex.CardID].Name
		}
	}
	for _, id := range ids {
		out.Plans = append(out.Plans, *byExpense[id])
	}
	sort.SliceStable(out.Plans, func(i, j int) bool {
		a, b := out.Plans[i], out.Plans[j]
		if a.LastPeriod != b.LastPeriod {
			return a.LastPeriod < b.LastPeriod
		}
		return a.ExpenseID < b.ExpenseID
	})
	// Every month up to the last cuota, a month with nothing billed at $0.
	for m := addMonths(period, 1); m <= last; m = addMonths(m, 1) {
		amount, ok := byMonth[m]
		if !ok {
			amount = types.Zero()
		}
		out.Months = append(out.Months, PlanMonth{Period: m, Amount: amount})
	}
	return out, nil
}
