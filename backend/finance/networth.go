package finance

import (
	"context"
	"fmt"
	"slices"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/types"
)

// netWorthMaxMonths bounds one NetWorthHistory call (a chart of three years).
const netWorthMaxMonths = 36

// NetWorthMonth is what the user has, net, at the close of one month:
//
//	Patrimonio = Cuentas − DeudaTarjetas − CuotasPorFacturar + PorCobrar
//
// Cuentas is every account's balance the way the Resumen shows it (the real
// balance where the month is reconciled, else the computed one), accounts a
// savings goal follows included — their part is EnMetas. A goal without an
// account is not added: its contributions never left any account (accountFlows
// books none), so that money is already inside Cuentas.
type NetWorthMonth struct {
	Period            string        `json:"period"`
	Cuentas           types.Decimal `json:"cuentas"`
	EnMetas           types.Decimal `json:"enMetas"`           // part of Cuentas in accounts a goal follows
	DeudaTarjetas     types.Decimal `json:"deudaTarjetas"`     // card charges billed by the close, paid after it (CardOwed)
	CuotasPorFacturar types.Decimal `json:"cuotasPorFacturar"` // cuotas of purchases made by the close, billed after it
	PorCobrar         types.Decimal `json:"porCobrar"`         // what others still owed the user at the close
	Patrimonio        types.Decimal `json:"patrimonio"`
	Conciliado        bool          `json:"conciliado"` // every open account has its real balance for the month
}

type NetWorthResult struct {
	Data  []NetWorthMonth  `json:"data"`
	Error *shared.AppError `json:"error,omitempty"`
}

// NetWorthHistory returns the user's net worth at the close of each month of
// [fromPeriod, toPeriod] (at most netWorthMaxMonths; the current month is its
// close so far, a future one is refused). A profile without accounts has no
// history: the result is empty.
func (s *FinanceService) NetWorthHistory(ctx context.Context, fromPeriod, toPeriod string) NetWorthResult {
	if !validPeriod(fromPeriod) || !validPeriod(toPeriod) {
		return NetWorthResult{Error: invalidPeriod()}
	}
	switch {
	case fromPeriod > toPeriod:
		return NetWorthResult{Error: shared.NewError(shared.ErrValidation, "el período inicial es posterior al final")}
	case toPeriod > currentPeriod():
		return NetWorthResult{Error: shared.NewError(shared.ErrValidation, "un mes que aún no empieza no tiene cierre")}
	case monthsBetween(fromPeriod, toPeriod)+1 > netWorthMaxMonths:
		return NetWorthResult{Error: shared.NewError(shared.ErrValidation, fmt.Sprintf("el rango supera los %d meses", netWorthMaxMonths))}
	}
	out, err := s.netWorthHistory(ctx, s.uid(), fromPeriod, toPeriod)
	if err != nil {
		return NetWorthResult{Error: internalErr(err)}
	}
	return NetWorthResult{Data: out}
}

func (s *FinanceService) netWorthHistory(ctx context.Context, uid int64, from, to string) ([]NetWorthMonth, error) {
	var backing []int64
	if err := s.db.NewSelect().Model((*SavingsGoal)(nil)).Column("account_id").
		Where("user_id = ? AND account_id IS NOT NULL", uid).Scan(ctx, &backing); err != nil {
		return nil, fmt.Errorf("goal accounts: %w", err)
	}
	pending, err := s.netWorthPending(ctx, uid, to)
	if err != nil {
		return nil, err
	}
	out := []NetWorthMonth{}
	for m := from; m <= to; m = addMonths(m, 1) {
		// The same summary ListAccounts and AccountsClosing use, so the three
		// always agree.
		sum, err := s.accountsSummary(ctx, uid, m)
		if err != nil {
			return nil, err
		}
		month := NetWorthMonth{Period: m, Cuentas: types.Zero(), EnMetas: types.Zero(), DeudaTarjetas: types.Zero(),
			CuotasPorFacturar: types.Zero(), PorCobrar: types.Zero(), Conciliado: true}
		open := 0
		for _, a := range sum.Accounts {
			if a.OpeningPeriod > m {
				continue
			}
			open++
			balance := a.Balance
			if a.Conciliacion != nil {
				balance = a.Conciliacion.SaldoReal
			} else {
				month.Conciliado = false
			}
			month.Cuentas = month.Cuentas.Add(balance)
			if slices.Contains(backing, a.ID) {
				month.EnMetas = month.EnMetas.Add(balance)
			}
		}
		if open == 0 {
			continue // no account open yet: nothing to measure this month
		}
		for _, c := range sum.Cards {
			month.DeudaTarjetas = month.DeudaTarjetas.Add(c.Owed)
		}
		month.CuotasPorFacturar, month.PorCobrar = pending.at(m)
		month.Patrimonio = month.Cuentas.Sub(month.DeudaTarjetas).Sub(month.CuotasPorFacturar).Add(month.PorCobrar)
		out = append(out, month)
	}
	return out, nil
}

// netWorthPending holds what was still to come at each close: cuotas billed
// later than it, and receivables not settled by it.
type netWorthPending struct {
	cuotas      []pendingAmount // bought: the purchase month; due: the cuota's month
	receivables []pendingAmount // bought: the purchase month; due: the month it was settled ("" = still owed)
}

type pendingAmount struct {
	Bought string        `bun:"bought"`
	Due    string        `bun:"due"`
	Amount types.Decimal `bun:"amount"`
}

// at returns the cuotas still to be billed and the receivables still owed at
// the close of m.
func (p netWorthPending) at(m string) (cuotas, receivables types.Decimal) {
	cuotas, receivables = types.Zero(), types.Zero()
	for _, c := range p.cuotas {
		if c.Bought <= m && c.Due > m {
			cuotas = cuotas.Add(c.Amount)
		}
	}
	for _, r := range p.receivables {
		if r.Bought <= m && (r.Due == "" || r.Due > m) {
			receivables = receivables.Add(r.Amount)
		}
	}
	return cuotas, receivables
}

// netWorthPending loads uid's cuotas and receivables of live expenses bought up
// to `to`. The purchase month is the date's YYYY-MM prefix (the desktop and the
// web engine store dates that both start that way).
func (s *FinanceService) netWorthPending(ctx context.Context, uid int64, to string) (netWorthPending, error) {
	var p netWorthPending
	if err := s.db.NewRaw(`SELECT substr(ex.date, 1, 7) AS bought, inst.period AS due, inst.amount AS amount
		FROM installments AS inst JOIN expenses AS ex ON ex.id = inst.expense_id AND ex.deleted_at IS NULL
		WHERE inst.user_id = ? AND substr(ex.date, 1, 7) <= ? AND inst.period > substr(ex.date, 1, 7)`, uid, to).
		Scan(ctx, &p.cuotas); err != nil {
		return p, fmt.Errorf("pending cuotas: %w", err)
	}
	if err := s.db.NewRaw(`SELECT substr(ex.date, 1, 7) AS bought, COALESCE(rf.period, '') AS due, rcv.amount AS amount
		FROM receivables AS rcv JOIN expenses AS ex ON ex.id = rcv.expense_id AND ex.deleted_at IS NULL
		LEFT JOIN refunds AS rf ON rf.id = rcv.refund_id
		WHERE rcv.user_id = ? AND substr(ex.date, 1, 7) <= ?`, uid, to).
		Scan(ctx, &p.receivables); err != nil {
		return p, fmt.Errorf("pending receivables: %w", err)
	}
	return p, nil
}
