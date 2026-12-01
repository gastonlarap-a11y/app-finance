package finance

import (
	"context"
	"fmt"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/types"
)

// variableWindow is how many complete months the variable-spending estimate
// averages (the ones right before the current month).
const variableWindow = 3

// CashFlowMonth is a CommitmentsForecast month (what is already committed,
// unchanged) plus what is likely on top of it: the usual one-off spending and
// the receivables expected back, and the balance that leaves.
type CashFlowMonth struct {
	ForecastMonth
	GastoVariable types.Decimal `json:"gastoVariable"` // estimated one-off spending still to come that month
	PorCobrar     types.Decimal `json:"porCobrar"`     // pending receivables expected back that month
	SaldoEstimado types.Decimal `json:"saldoEstimado"` // SaldoProyectado − variable spending + receivables, restarting at a reconciled close
}

// VariableEstimate says how GastoVariable was estimated, so the UI can show it.
type VariableEstimate struct {
	Average types.Decimal `json:"average"` // per month
	From    string        `json:"from"`    // the months averaged ("" when there is no history)
	To      string        `json:"to"`
	Months  int           `json:"months"`
}

type CashFlow struct {
	Months      []CashFlowMonth  `json:"months"`
	Variable    VariableEstimate `json:"variable"`
	PorCobrar   types.Decimal    `json:"porCobrar"`   // every pending receivable
	PorCobrarEn string           `json:"porCobrarEn"` // the month they count in ("" = outside the horizon)
}

type CashFlowResult struct {
	Data  *CashFlow        `json:"data,omitempty"`
	Error *shared.AppError `json:"error,omitempty"`
}

// CashFlowForecast is CommitmentsForecast plus an estimate of what usually
// happens on top of the committed: one-off spending (the average of the last
// variableWindow complete months, minus what is already recorded for a month)
// and the pending receivables (all expected in the current month, or `from` if
// later). Past months take no estimate: what happened is already in them.
func (s *FinanceService) CashFlowForecast(ctx context.Context, fromPeriod string, months int) CashFlowResult {
	if !validPeriod(fromPeriod) {
		return CashFlowResult{Error: invalidPeriod()}
	}
	if months < 1 || months > maxForecastMonths {
		return CashFlowResult{Error: shared.NewError(shared.ErrValidation, "la proyección debe ser de 1 a 36 meses")}
	}
	out, err := s.cashFlowForecast(ctx, s.uid(), fromPeriod, months, currentPeriod())
	if err != nil {
		return CashFlowResult{Error: internalErr(err)}
	}
	return CashFlowResult{Data: out}
}

func (s *FinanceService) cashFlowForecast(ctx context.Context, uid int64, from string, months int, cur string) (*CashFlow, error) {
	base, err := s.commitmentsForecast(ctx, uid, from, months)
	if err != nil {
		return nil, err
	}
	to := addMonths(from, months-1)
	variable, err := s.variableSpending(ctx, uid, cur)
	if err != nil {
		return nil, err
	}
	recorded, err := s.oneOffByMonth(ctx, uid, max(from, cur), to)
	if err != nil {
		return nil, err
	}
	owed, err := sumAmounts(ctx, s.db.NewSelect().TableExpr("receivables AS rcv").
		Join("JOIN expenses AS ex ON ex.id = rcv.expense_id AND ex.deleted_at IS NULL").
		Where("rcv.user_id = ? AND rcv.refund_id IS NULL", uid))
	if err != nil {
		return nil, fmt.Errorf("pending receivables: %w", err)
	}
	owedIn := max(from, cur)
	if owedIn > to {
		owedIn = ""
	}
	// A reconciled close restarts the estimate too, like SaldoProyectado.
	real, err := s.reconciliationsIn(ctx, uid, from, to)
	if err != nil {
		return nil, err
	}

	out := &CashFlow{Months: make([]CashFlowMonth, 0, len(base)), Variable: variable, PorCobrar: owed, PorCobrarEn: owedIn}
	if owed.IsZero() {
		out.PorCobrarEn = ""
	}
	adjust := types.Zero() // Σ (variable − receivables) since the last reconciled close
	for _, fm := range base {
		m := CashFlowMonth{ForecastMonth: fm, GastoVariable: types.Zero(), PorCobrar: types.Zero()}
		if fm.Period >= cur {
			if left := variable.Average.Sub(recorded[fm.Period]); left.GT(types.Zero()) {
				m.GastoVariable = left
			}
		}
		if fm.Period == out.PorCobrarEn {
			m.PorCobrar = owed
		}
		adjust = adjust.Add(m.GastoVariable).Sub(m.PorCobrar)
		if _, ok := real[fm.Period]; ok {
			adjust = types.Zero()
		}
		m.SaldoEstimado = fm.SaldoProyectado.Sub(adjust)
		out.Months = append(out.Months, m)
	}
	return out, nil
}

// variableSpending averages uid's one-off purchases (single-cuota expenses,
// net of their refunds) by billing month over the variableWindow complete
// months before cur, from the first month the profile has any expense.
func (s *FinanceService) variableSpending(ctx context.Context, uid int64, cur string) (VariableEstimate, error) {
	est := VariableEstimate{Average: types.Zero()}
	var first string
	if err := s.db.NewRaw(`SELECT COALESCE(MIN(inst.period), '') FROM installments AS inst
		JOIN expenses AS ex ON ex.id = inst.expense_id AND ex.deleted_at IS NULL
		WHERE inst.user_id = ?`, uid).Scan(ctx, &first); err != nil {
		return est, fmt.Errorf("first expense month: %w", err)
	}
	from, to := addMonths(cur, -variableWindow), addMonths(cur, -1)
	if first == "" || first > to {
		return est, nil // no complete month of history yet
	}
	from = max(from, first)
	spent, err := s.oneOffByMonth(ctx, uid, from, to)
	if err != nil {
		return est, err
	}
	total := types.Zero()
	for _, v := range spent {
		total = total.Add(v)
	}
	refunded, err := sumAmounts(ctx, s.db.NewSelect().TableExpr("refunds AS rf").
		Join("JOIN expenses AS ex ON ex.id = rf.expense_id AND ex.deleted_at IS NULL AND ex.installments_total = 1").
		Where("rf.user_id = ? AND rf.period >= ? AND rf.period <= ?", uid, from, to))
	if err != nil {
		return est, fmt.Errorf("one-off refunds: %w", err)
	}
	total = total.Sub(refunded)
	est.From, est.To, est.Months = from, to, monthsBetween(from, to)+1
	if total.GT(types.Zero()) {
		est.Average = total.DivRound(int64(est.Months))
	}
	return est, nil
}

// oneOffByMonth sums uid's single-cuota purchases of live expenses by billing
// month in [from, to] — rows summed as decimals in Go, never SQLite's SUM().
func (s *FinanceService) oneOffByMonth(ctx context.Context, uid int64, from, to string) (map[string]types.Decimal, error) {
	var rows []struct {
		Period string        `bun:"period"`
		Amount types.Decimal `bun:"amount"`
	}
	if err := s.db.NewRaw(`SELECT inst.period AS period, inst.amount AS amount FROM installments AS inst
		JOIN expenses AS ex ON ex.id = inst.expense_id AND ex.deleted_at IS NULL AND ex.installments_total = 1
		WHERE inst.user_id = ? AND inst.period >= ? AND inst.period <= ?`, uid, from, to).
		Scan(ctx, &rows); err != nil {
		return nil, fmt.Errorf("one-off spending: %w", err)
	}
	out := make(map[string]types.Decimal, len(rows))
	for _, r := range rows {
		out[r.Period] = out[r.Period].Add(r.Amount)
	}
	return out, nil
}
