package finance

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/types"
	"github.com/gastonlarap-a11y/app-finance/backend/users"
)

// FinanceService is the Wails v3 service for the whole finance domain. Public
// methods are auto-bound to TypeScript by `wails3 generate bindings`. Every query
// is scoped to the active user (session.Active()) so each profile sees only its data.
//
// Each bound method reads the active user id ONCE (uid := s.uid()) and threads it
// through its helpers, so a concurrent SwitchUser can never mix two profiles'
// rows within a single call.
type FinanceService struct {
	db      *bun.DB
	session *users.Session
}

func NewFinanceService(db *bun.DB, session *users.Session) *FinanceService {
	return &FinanceService{db: db, session: session}
}

func (s *FinanceService) ServiceName() string { return "FinanceService" }

// uid is the active user id; every query filters/sets user_id with it.
func (s *FinanceService) uid() int64 { return s.session.Active() }

// ---------- helpers ----------

// uncategorized is the bucket for expenses without a category.
const uncategorized = "Sin categoría"

func categoryOrDefault(c string) string {
	if c == "" {
		return uncategorized
	}
	return c
}

func parseAmount(s string) (types.Decimal, *shared.AppError) {
	d, err := types.New(strings.TrimSpace(s))
	if err != nil {
		return types.Zero(), shared.NewError(shared.ErrValidation, "monto inválido: "+s)
	}
	if d.IsNegative() {
		return types.Zero(), shared.NewError(shared.ErrValidation, "el monto no puede ser negativo")
	}
	return d, nil
}

func parseDate(s string) (time.Time, *shared.AppError) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02", time.RFC3339, "02/01/2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			if !inYearRange(t) {
				return time.Time{}, shared.NewError(shared.ErrValidation,
					fmt.Sprintf("fecha fuera de rango: %s (use un año entre %d y %d)", s, minYear, maxYear))
			}
			return t, nil
		}
	}
	return time.Time{}, shared.NewError(shared.ErrValidation, "fecha inválida: "+s)
}

func invalidPeriod() *shared.AppError {
	return shared.NewError(shared.ErrValidation, "período inválido (use YYYY-MM)")
}

// internalErr wraps a system error for a Result's Error field.
func internalErr(err error) *shared.AppError {
	return shared.NewError(shared.ErrInternal, err.Error())
}

// appErr surfaces an *AppError raised inside a transaction as-is, and wraps any
// other error as internal.
func appErr(err error) *shared.AppError {
	if ae, ok := errors.AsType[*shared.AppError](err); ok {
		return ae
	}
	return internalErr(err)
}

// requireOne turns an Exec outcome into a Result error: a system error becomes
// ErrInternal and zero affected rows becomes ErrNotFound with notFoundMsg.
func requireOne(res sql.Result, err error, notFoundMsg string) *shared.AppError {
	if err != nil {
		return internalErr(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return internalErr(err)
	}
	if n == 0 {
		return shared.NewError(shared.ErrNotFound, notFoundMsg)
	}
	return nil
}

// softDelete soft-deletes one of the user's rows (bun turns the DELETE into
// UPDATE deleted_at); deleting a missing or already-deleted row is NotFound.
func (s *FinanceService) softDelete(ctx context.Context, model any, id int64, notFoundMsg string) OpResult {
	res, err := s.db.NewDelete().Model(model).Where("id = ? AND user_id = ?", id, s.uid()).Exec(ctx)
	return OpResult{Error: requireOne(res, err, notFoundMsg)}
}

// restore undoes a soft delete. conflictMsg, when set, maps a UNIQUE violation
// (an active row now uses the same name) to ErrConflict.
func (s *FinanceService) restore(ctx context.Context, model any, id int64, notFoundMsg, conflictMsg string) OpResult {
	res, err := s.db.NewUpdate().Model(model).WhereAllWithDeleted().
		Set("deleted_at = NULL").Where("id = ? AND user_id = ? AND deleted_at IS NOT NULL", id, s.uid()).Exec(ctx)
	if err != nil && conflictMsg != "" && isUniqueViolation(err) {
		return OpResult{Error: shared.NewError(shared.ErrConflict, conflictMsg)}
	}
	return OpResult{Error: requireOne(res, err, notFoundMsg)}
}

// ---------- salary (per month) ----------

// GetSalary returns a month's salary: the confirmed one, else the base salary
// in effect (Expected), else zero.
func (s *FinanceService) GetSalary(ctx context.Context, period string) SalaryResult {
	if !validPeriod(period) {
		return SalaryResult{Error: invalidPeriod()}
	}
	ms, err := s.salaryFor(ctx, s.uid(), period)
	if err != nil {
		return SalaryResult{Error: internalErr(err)}
	}
	return SalaryResult{Data: &PeriodSalary{Period: period, Amount: ms.amount, Expected: ms.expected}}
}

func (s *FinanceService) SetSalary(ctx context.Context, period, amount string) SalaryResult {
	if !validPeriod(period) {
		return SalaryResult{Error: invalidPeriod()}
	}
	amt, aerr := parseAmount(amount)
	if aerr != nil {
		return SalaryResult{Error: aerr}
	}
	ps := &PeriodSalary{UserID: s.uid(), Period: period, Amount: amt}
	if _, err := s.db.NewInsert().Model(ps).
		On("CONFLICT (user_id, period) DO UPDATE").
		Set("amount = EXCLUDED.amount").Exec(ctx); err != nil {
		return SalaryResult{Error: internalErr(err)}
	}
	return SalaryResult{Data: ps}
}

// ---------- cards ----------

func (s *FinanceService) ListCards(ctx context.Context) ([]Card, error) {
	return s.listCards(ctx, s.uid())
}

func (s *FinanceService) listCards(ctx context.Context, uid int64) ([]Card, error) {
	var cards []Card
	err := s.db.NewSelect().Model(&cards).Where("user_id = ?", uid).Order("name ASC").Scan(ctx)
	return cards, err
}

// validBillingDay accepts a cutoff day of the month, 1..31 (in a shorter
// month a later cutoff falls on its last day: periodOf).
func validBillingDay(day int) *shared.AppError {
	if day < 1 || day > 31 {
		return shared.NewError(shared.ErrValidation, "el día de corte debe estar entre 1 y 31")
	}
	return nil
}

// validateLastDigits accepts "" (not informed) or exactly four digits.
func validateLastDigits(s string) (string, *shared.AppError) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if len(s) != 4 || strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return "", shared.NewError(shared.ErrValidation, "los últimos dígitos deben ser 4 números")
	}
	return s, nil
}

func (s *FinanceService) CreateCard(ctx context.Context, name, creditLimit string, billingDay int, lastDigits string) CardResult {
	if strings.TrimSpace(name) == "" {
		return CardResult{Error: shared.NewError(shared.ErrValidation, "el nombre es obligatorio")}
	}
	limit, aerr := parseAmount(creditLimit)
	if aerr != nil {
		return CardResult{Error: aerr}
	}
	digits, aerr := validateLastDigits(lastDigits)
	if aerr != nil {
		return CardResult{Error: aerr}
	}
	if aerr := validBillingDay(billingDay); aerr != nil {
		return CardResult{Error: aerr}
	}
	uid := s.uid()
	card := &Card{
		UserID: uid, Name: strings.TrimSpace(name), CreditLimit: limit,
		BillingDay: billingDay, LastDigits: digits,
	}
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewInsert().Model(card).Returning("*").Exec(ctx); err != nil {
			return err
		}
		return relinkStatements(ctx, tx, uid)
	})
	if err != nil {
		return CardResult{Error: internalErr(err)}
	}
	return CardResult{Data: card}
}

func (s *FinanceService) UpdateCard(ctx context.Context, id int64, name, creditLimit string, billingDay int, lastDigits string) CardResult {
	if strings.TrimSpace(name) == "" {
		return CardResult{Error: shared.NewError(shared.ErrValidation, "el nombre es obligatorio")}
	}
	limit, aerr := parseAmount(creditLimit)
	if aerr != nil {
		return CardResult{Error: aerr}
	}
	digits, aerr := validateLastDigits(lastDigits)
	if aerr != nil {
		return CardResult{Error: aerr}
	}
	if aerr := validBillingDay(billingDay); aerr != nil {
		return CardResult{Error: aerr}
	}
	uid := s.uid()
	card := new(Card)
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewUpdate().Model((*Card)(nil)).
			Set("name = ?", strings.TrimSpace(name)).
			Set("credit_limit = ?", limit).
			Set("billing_day = ?", billingDay).
			Set("last_digits = ?", digits).
			Where("id = ? AND user_id = ?", id, uid).Exec(ctx)
		if aerr := requireOne(res, err, "tarjeta no encontrada"); aerr != nil {
			return aerr
		}
		if err := relinkStatements(ctx, tx, uid); err != nil {
			return err
		}
		return tx.NewSelect().Model(card).Where("id = ? AND user_id = ?", id, uid).Scan(ctx)
	})
	if err != nil {
		return CardResult{Error: appErr(err)}
	}
	return CardResult{Data: card}
}

// DeleteCard soft-deletes the card. Expenses keep their card_id pointing at it so
// history (e.g. the card's name on old movimientos) survives; see cardMapAll.
func (s *FinanceService) DeleteCard(ctx context.Context, id int64) OpResult {
	return s.softDelete(ctx, (*Card)(nil), id, "tarjeta no encontrada")
}

// RestoreCard undoes a soft delete.
func (s *FinanceService) RestoreCard(ctx context.Context, id int64) OpResult {
	return s.restore(ctx, (*Card)(nil), id, "tarjeta no encontrada", "")
}

// cardMapAll returns every card (including soft-deleted ones) keyed by id, for
// resolving a card's name on historical movimientos even after it was deleted.
func (s *FinanceService) cardMapAll(ctx context.Context, uid int64) (map[int64]Card, error) {
	var cards []Card
	if err := s.db.NewSelect().Model(&cards).WhereAllWithDeleted().Where("user_id = ?", uid).Scan(ctx); err != nil {
		return nil, err
	}
	out := make(map[int64]Card, len(cards))
	for _, c := range cards {
		out[c.ID] = c
	}
	return out, nil
}

// ---------- categories ----------

func (s *FinanceService) ListCategories(ctx context.Context) ([]Category, error) {
	var cats []Category
	err := s.db.NewSelect().Model(&cats).Where("user_id = ?", s.uid()).Order("name ASC").Scan(ctx)
	return cats, err
}

// validCategoryName trims a category name and refuses an empty one or the
// name of the bucket that groups expenses without a category: a real category
// called that would be summed together with them.
func validCategoryName(name string) (string, *shared.AppError) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", shared.NewError(shared.ErrValidation, "el nombre es obligatorio")
	}
	if strings.EqualFold(name, uncategorized) {
		return "", shared.NewError(shared.ErrValidation, "«"+uncategorized+"» está reservado para los gastos sin categoría")
	}
	return name, nil
}

func (s *FinanceService) CreateCategory(ctx context.Context, name string) CategoryResult {
	name, aerr := validCategoryName(name)
	if aerr != nil {
		return CategoryResult{Error: aerr}
	}
	cat := &Category{UserID: s.uid(), Name: name}
	if _, err := s.db.NewInsert().Model(cat).Returning("*").Exec(ctx); err != nil {
		if isUniqueViolation(err) {
			return CategoryResult{Error: shared.NewError(shared.ErrValidation, "la categoría ya existe")}
		}
		return CategoryResult{Error: internalErr(err)}
	}
	return CategoryResult{Data: cat}
}

// UpdateCategory renames a category and cascades the new name to every expense
// and fixed expense that used the old name (both store the category as text).
func (s *FinanceService) UpdateCategory(ctx context.Context, id int64, name string) CategoryResult {
	name, aerr := validCategoryName(name)
	if aerr != nil {
		return CategoryResult{Error: aerr}
	}
	uid := s.uid()
	cat := new(Category)
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		old := new(Category)
		if err := tx.NewSelect().Model(old).Where("id = ? AND user_id = ?", id, uid).Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return shared.NewError(shared.ErrNotFound, "categoría no encontrada")
			}
			return err
		}
		if _, err := tx.NewUpdate().Model((*Category)(nil)).
			Set("name = ?", name).Where("id = ? AND user_id = ?", id, uid).Exec(ctx); err != nil {
			return err
		}
		if old.Name != name {
			// Rows in the trash too (bun skips them by default): restoring one must
			// bring it back under the category's current name and budget.
			if _, err := tx.NewUpdate().Model((*Expense)(nil)).WhereAllWithDeleted().
				Set("category = ?", name).Where("category = ? AND user_id = ?", old.Name, uid).Exec(ctx); err != nil {
				return err
			}
			if _, err := tx.NewUpdate().Model((*FixedExpense)(nil)).WhereAllWithDeleted().
				Set("category = ?", name).Where("category = ? AND user_id = ?", old.Name, uid).Exec(ctx); err != nil {
				return err
			}
			// Merchants' usual category and the import rules name it too.
			if _, err := tx.NewUpdate().Model((*Merchant)(nil)).WhereAllWithDeleted().
				Set("category = ?", name).Where("category = ? AND user_id = ?", old.Name, uid).Exec(ctx); err != nil {
				return err
			}
			if _, err := tx.NewUpdate().Model((*MerchantRule)(nil)).
				Set("category = ?", name).Where("category = ? AND user_id = ?", old.Name, uid).Exec(ctx); err != nil {
				return err
			}
			// The parts of split expenses (trashed expenses' too: the table has no soft delete).
			if _, err := tx.NewUpdate().Model((*ExpenseSplit)(nil)).
				Set("category = ?", name).Where("category = ? AND user_id = ?", old.Name, uid).Exec(ctx); err != nil {
				return err
			}
			// The AI's pick kept on purchase emails still in the inbox.
			if _, err := tx.NewUpdate().Model((*ImportItem)(nil)).
				Set("ai_category = ?", name).Where("ai_category = ? AND user_id = ?", old.Name, uid).Exec(ctx); err != nil {
				return err
			}
		}
		return tx.NewSelect().Model(cat).Where("id = ? AND user_id = ?", id, uid).Scan(ctx)
	})
	if err != nil {
		if isUniqueViolation(err) {
			return CategoryResult{Error: shared.NewError(shared.ErrValidation, "la categoría ya existe")}
		}
		return CategoryResult{Error: appErr(err)}
	}
	return CategoryResult{Data: cat}
}

// DeleteCategory removes the category from the managed list. Expenses keep their
// category text (history is preserved); the name simply stops being offered.
func (s *FinanceService) DeleteCategory(ctx context.Context, id int64) OpResult {
	return s.softDelete(ctx, (*Category)(nil), id, "categoría no encontrada")
}

// RestoreCategory undoes a soft delete. Fails with ErrConflict if an active
// category now uses the same name (the unique index only allows one active row).
func (s *FinanceService) RestoreCategory(ctx context.Context, id int64) OpResult {
	return s.restore(ctx, (*Category)(nil), id, "categoría no encontrada", "ya existe una categoría activa con ese nombre")
}

// ---------- merchants (comercios) ----------

func (s *FinanceService) ListMerchants(ctx context.Context) ([]Merchant, error) {
	var mers []Merchant
	err := s.db.NewSelect().Model(&mers).Where("user_id = ?", s.uid()).Order("name ASC").Scan(ctx)
	return mers, err
}

func (s *FinanceService) CreateMerchant(ctx context.Context, name string) MerchantResult {
	name = strings.TrimSpace(name)
	if name == "" {
		return MerchantResult{Error: shared.NewError(shared.ErrValidation, "el nombre es obligatorio")}
	}
	mer := &Merchant{UserID: s.uid(), Name: name}
	if _, err := s.db.NewInsert().Model(mer).Returning("*").Exec(ctx); err != nil {
		if isUniqueViolation(err) {
			return MerchantResult{Error: shared.NewError(shared.ErrValidation, "el comercio ya existe")}
		}
		return MerchantResult{Error: internalErr(err)}
	}
	return MerchantResult{Data: mer}
}

// UpdateMerchant renames a merchant and cascades the new name to every expense
// and import rule that used the old name (both store the merchant as plain text).
func (s *FinanceService) UpdateMerchant(ctx context.Context, id int64, name string) MerchantResult {
	name = strings.TrimSpace(name)
	if name == "" {
		return MerchantResult{Error: shared.NewError(shared.ErrValidation, "el nombre es obligatorio")}
	}
	uid := s.uid()
	mer := new(Merchant)
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		old := new(Merchant)
		if err := tx.NewSelect().Model(old).Where("id = ? AND user_id = ?", id, uid).Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return shared.NewError(shared.ErrNotFound, "comercio no encontrado")
			}
			return err
		}
		if _, err := tx.NewUpdate().Model((*Merchant)(nil)).
			Set("name = ?", name).Where("id = ? AND user_id = ?", id, uid).Exec(ctx); err != nil {
			return err
		}
		if old.Name != name {
			// Expenses in the trash too, so a restored one keeps the merchant's current name.
			if _, err := tx.NewUpdate().Model((*Expense)(nil)).WhereAllWithDeleted().
				Set("merchant = ?", name).Where("merchant = ? AND user_id = ?", old.Name, uid).Exec(ctx); err != nil {
				return err
			}
			if _, err := tx.NewUpdate().Model((*MerchantRule)(nil)).
				Set("merchant = ?", name).Where("merchant = ? AND user_id = ?", old.Name, uid).Exec(ctx); err != nil {
				return err
			}
		}
		return tx.NewSelect().Model(mer).Where("id = ? AND user_id = ?", id, uid).Scan(ctx)
	})
	if err != nil {
		if isUniqueViolation(err) {
			return MerchantResult{Error: shared.NewError(shared.ErrValidation, "el comercio ya existe")}
		}
		return MerchantResult{Error: appErr(err)}
	}
	return MerchantResult{Data: mer}
}

// DeleteMerchant removes the merchant from the managed list. Expenses keep their
// merchant text (history is preserved); the name simply stops being offered.
func (s *FinanceService) DeleteMerchant(ctx context.Context, id int64) OpResult {
	return s.softDelete(ctx, (*Merchant)(nil), id, "comercio no encontrado")
}

// RestoreMerchant undoes a soft delete. Fails with ErrConflict if an active
// merchant now uses the same name (the unique index only allows one active row).
func (s *FinanceService) RestoreMerchant(ctx context.Context, id int64) OpResult {
	return s.restore(ctx, (*Merchant)(nil), id, "comercio no encontrado", "ya existe un comercio activo con ese nombre")
}

// SetMerchantCategory sets a live merchant's usual category ("" = none): the
// expense form proposes it when the merchant is picked, and imports use it
// when their rule names the merchant but no category. The name must be one of
// the profile's live categories (matched in any case, stored as written there).
func (s *FinanceService) SetMerchantCategory(ctx context.Context, merchantID int64, category string) OpResult {
	uid := s.uid()
	name := strings.TrimSpace(category)
	if name != "" {
		// Compared in Go, not with SQL lower(): SQLite folds only ASCII («Í» ≠ «í»).
		var cats []Category
		if err := s.db.NewSelect().Model(&cats).Where("user_id = ?", uid).Scan(ctx); err != nil {
			return OpResult{Error: internalErr(err)}
		}
		i := slices.IndexFunc(cats, func(c Category) bool { return strings.EqualFold(c.Name, name) })
		if i < 0 {
			return OpResult{Error: shared.NewError(shared.ErrValidation, "la categoría «"+name+"» no existe")}
		}
		name = cats[i].Name
	}
	res, err := s.db.NewUpdate().Model((*Merchant)(nil)).Set("category = ?", name).
		Where("id = ? AND user_id = ?", merchantID, uid).Exec(ctx)
	return OpResult{Error: requireOne(res, err, "comercio no encontrado")}
}

// ---------- incomes (extras / bonos) ----------

func (s *FinanceService) ListIncomes(ctx context.Context, period string) ([]Income, error) {
	return s.listIncomes(ctx, s.uid(), period)
}

func (s *FinanceService) listIncomes(ctx context.Context, uid int64, period string) ([]Income, error) {
	var incomes []Income
	err := s.db.NewSelect().Model(&incomes).Where("user_id = ? AND period = ?", uid, period).Order("created_at ASC").Scan(ctx)
	return incomes, err
}

func (s *FinanceService) CreateIncome(ctx context.Context, period, description, amount string) IncomeResult {
	if !validPeriod(period) {
		return IncomeResult{Error: invalidPeriod()}
	}
	if strings.TrimSpace(description) == "" {
		return IncomeResult{Error: shared.NewError(shared.ErrValidation, "la descripción es obligatoria")}
	}
	amt, aerr := parseAmount(amount)
	if aerr != nil {
		return IncomeResult{Error: aerr}
	}
	inc := &Income{UserID: s.uid(), Period: period, Description: strings.TrimSpace(description), Amount: amt}
	if _, err := s.db.NewInsert().Model(inc).Returning("*").Exec(ctx); err != nil {
		return IncomeResult{Error: internalErr(err)}
	}
	return IncomeResult{Data: inc}
}

func (s *FinanceService) DeleteIncome(ctx context.Context, id int64) OpResult {
	return s.softDelete(ctx, (*Income)(nil), id, "ingreso no encontrado")
}

// RestoreIncome undoes a soft delete.
func (s *FinanceService) RestoreIncome(ctx context.Context, id int64) OpResult {
	return s.restore(ctx, (*Income)(nil), id, "ingreso no encontrado", "")
}

// ---------- expenses + installments ----------

func (s *FinanceService) ListExpenses(ctx context.Context, period string) ([]Expense, error) {
	// Expenses that have at least one installment in the given period.
	uid := s.uid()
	var expenses []Expense
	err := s.db.NewSelect().Model(&expenses).
		Where("user_id = ?", uid).
		Where("id IN (SELECT expense_id FROM installments WHERE period = ? AND user_id = ?)", period, uid).
		Order("date DESC").Scan(ctx)
	return expenses, err
}

// cutoffFor returns the cutoff to use for an expense: its card's (statement
// windows, then billing day) when on a card, or none (no roll) for cash/debit
// expenses. A card in the trash is accepted only when allowTrashed: an edit may
// keep the card a row already had (history keeps pointing at archived cards),
// but nothing new may be charged to it.
func (s *FinanceService) cutoffFor(ctx context.Context, uid int64, cardID *int64, allowTrashed bool) (cardCutoff, *shared.AppError) {
	if cardID == nil {
		return cardCutoff{}, nil
	}
	card := new(Card)
	q := s.db.NewSelect().Model(card).Where("id = ? AND user_id = ?", *cardID, uid)
	if allowTrashed {
		q = q.WhereAllWithDeleted()
	}
	err := q.Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return cardCutoff{}, shared.NewError(shared.ErrValidation, "la tarjeta indicada no existe")
	}
	if err != nil {
		return cardCutoff{}, internalErr(err)
	}
	cuts, err := cutoffsFor(ctx, s.db, uid, card.ID)
	if err != nil {
		return cardCutoff{}, internalErr(err)
	}
	return cuts[card.ID], nil
}

func (s *FinanceService) CreateExpense(
	ctx context.Context, dateStr, description, category, merchant string,
	cardID *int64, kind, installmentAmount string, installmentsTotal int,
) ExpenseResult {
	uid := s.uid()
	ex, aerr := validateExpense(uid, dateStr, description, category, merchant, cardID, kind, installmentAmount, installmentsTotal)
	if aerr != nil {
		return ExpenseResult{Error: aerr}
	}
	cutoff, aerr := s.cutoffFor(ctx, uid, cardID, false)
	if aerr != nil {
		return ExpenseResult{Error: aerr}
	}
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewInsert().Model(ex).Returning("*").Exec(ctx); err != nil {
			return err
		}
		return generateInstallments(ctx, tx, ex, cutoff)
	})
	if err != nil {
		return ExpenseResult{Error: internalErr(err)}
	}
	return ExpenseResult{Data: ex}
}

func (s *FinanceService) UpdateExpense(
	ctx context.Context, id int64, dateStr, description, category, merchant string,
	cardID *int64, kind, installmentAmount string, installmentsTotal int,
) ExpenseResult {
	uid := s.uid()
	ex, aerr := validateExpense(uid, dateStr, description, category, merchant, cardID, kind, installmentAmount, installmentsTotal)
	if aerr != nil {
		return ExpenseResult{Error: aerr}
	}
	ex.ID = id
	old := new(Expense)
	err := s.db.NewSelect().Model(old).Where("id = ? AND user_id = ?", id, uid).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return ExpenseResult{Error: shared.NewError(shared.ErrNotFound, "gasto no encontrado")}
	}
	if err != nil {
		return ExpenseResult{Error: internalErr(err)}
	}
	cutoff, aerr := s.cutoffFor(ctx, uid, cardID, sameCard(old.CardID, cardID))
	if aerr != nil {
		return ExpenseResult{Error: aerr}
	}
	oldCutoff, aerr := s.cutoffFor(ctx, uid, old.CardID, true)
	if aerr != nil {
		oldCutoff = cardCutoff{} // the old card row is gone: its expense was never on a known cutoff
	}
	// The cuota-1 month the old and new inputs lead to. When they agree, the edit
	// did not move the purchase, and the month it already has is kept — which may
	// come from a card statement rather than from the date.
	placement := placementChange{
		before: oldCutoff.periodOf(old.Date.UTC()),
		after:  cutoff.periodOf(ex.Date),
	}
	amountChanged := old.InstallmentAmount.Cmp(ex.InstallmentAmount) != 0
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewUpdate().Model(ex).
			Column("date", "description", "category", "merchant", "card_id", "kind", "installment_amount", "installments_total").
			WherePK().Where("user_id = ?", uid).Exec(ctx)
		if aerr := requireOne(res, err, "gasto no encontrado"); aerr != nil {
			return aerr
		}
		if err := replanInstallments(ctx, tx, ex, placement, amountChanged); err != nil {
			return err
		}
		return tx.NewSelect().Model(ex).Where("id = ? AND user_id = ?", id, uid).Scan(ctx)
	})
	if err != nil {
		return ExpenseResult{Error: appErr(err)}
	}
	return ExpenseResult{Data: ex}
}

// sameCard reports whether two optional card ids name the same card (or none).
func sameCard(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// placementChange is the cuota-1 month derived from an expense's date and card
// cutoff before and after an edit.
type placementChange struct{ before, after string }

func (p placementChange) moved() bool { return p.before != p.after }

// replanInstallments adapts an edited expense's cuotas in place, matched by
// number, instead of regenerating them. Ids stay stable (card statement lines
// link to them). A paid cuota records money already paid, so an edit never
// rewrites it, and an edit that would drop a paid cuota or move the plan to
// other months is refused until the user unmarks it.
//
// A pending cuota changes only as far as the edit does. It takes the new cuota
// amount only when amountChanged (else it keeps its own: the bank's rounded
// last cuota, one set by hand), and it is re-placed only when the plan moved
// (else it keeps its month: a prepayment, a statement's months). Cuotas added
// to a plan that did not move follow its last one.
func replanInstallments(ctx context.Context, tx bun.Tx, ex *Expense, placement placementChange, amountChanged bool) error {
	var insts []Installment
	if err := tx.NewSelect().Model(&insts).
		Where("expense_id = ? AND user_id = ?", ex.ID, ex.UserID).Order("number ASC").Scan(ctx); err != nil {
		return fmt.Errorf("loading installments: %w", err)
	}
	byNumber := make(map[int]*Installment, len(insts))
	lastPaid := 0
	for i := range insts {
		byNumber[insts[i].Number] = &insts[i]
		if insts[i].Status == StatusPagado {
			lastPaid = max(lastPaid, insts[i].Number)
		}
	}

	total := ex.InstallmentsTotal
	if lastPaid > total {
		return shared.NewError(shared.ErrValidation, fmt.Sprintf(
			"la cuota %d ya está pagada: desmárcala antes de dejar el gasto en %d cuota(s)", lastPaid, total))
	}
	first := placement.after
	if current, ok := byNumber[1]; ok && !placement.moved() {
		first = current.Period
	}
	if lastPaid > 0 && byNumber[1] != nil && first != byNumber[1].Period {
		return shared.NewError(shared.ErrValidation,
			"el cambio mueve las cuotas a otros meses y hay cuotas pagadas: desmárcalas para moverlo")
	}

	previous := "" // the month of cuota n-1 once placed
	for n := 1; n <= total; n++ {
		period := addMonths(first, n-1)
		inst, ok := byNumber[n]
		switch {
		case ok && !placement.moved():
			period = inst.Period
		case !ok && !placement.moved() && previous != "":
			period = addMonths(previous, 1)
		}
		previous = period
		switch {
		case !ok:
			row := &Installment{
				UserID: ex.UserID, ExpenseID: ex.ID, Number: n, Total: total,
				Period: period, Amount: ex.InstallmentAmount, Status: StatusPendiente,
			}
			if _, err := tx.NewInsert().Model(row).Exec(ctx); err != nil {
				return fmt.Errorf("adding cuota %d: %w", n, err)
			}
		case inst.Status == StatusPagado:
			if _, err := tx.NewUpdate().Model(inst).Set("total = ?", total).WherePK().Exec(ctx); err != nil {
				return fmt.Errorf("updating paid cuota %d: %w", n, err)
			}
		default:
			amount := inst.Amount
			if amountChanged {
				amount = ex.InstallmentAmount
			}
			if _, err := tx.NewUpdate().Model(inst).
				Set("total = ?", total).Set("period = ?", period).Set("amount = ?", amount).
				WherePK().Exec(ctx); err != nil {
				return fmt.Errorf("updating cuota %d: %w", n, err)
			}
		}
	}
	// Only pending cuotas can be past the new total (checked above).
	if _, err := tx.NewDelete().Model((*Installment)(nil)).
		Where("expense_id = ? AND user_id = ? AND number > ?", ex.ID, ex.UserID, total).Exec(ctx); err != nil {
		return fmt.Errorf("dropping cuotas past %d: %w", total, err)
	}
	return nil
}

// DeleteExpense soft-deletes the expense. Its installments stay physically
// intact (they have no deleted_at of their own) so restoring brings them all
// back unchanged; queries that sum installments must filter out ones whose
// parent expense is deleted (see the explicit subqueries below).
func (s *FinanceService) DeleteExpense(ctx context.Context, id int64) OpResult {
	return s.softDelete(ctx, (*Expense)(nil), id, "gasto no encontrado")
}

// RestoreExpense undoes a soft delete.
func (s *FinanceService) RestoreExpense(ctx context.Context, id int64) OpResult {
	return s.restore(ctx, (*Expense)(nil), id, "gasto no encontrado", "")
}

func validateExpense(
	uid int64, dateStr, description, category, merchant string,
	cardID *int64, kind, installmentAmount string, installmentsTotal int,
) (*Expense, *shared.AppError) {
	if strings.TrimSpace(description) == "" {
		return nil, shared.NewError(shared.ErrValidation, "la descripción es obligatoria")
	}
	date, derr := parseDate(dateStr)
	if derr != nil {
		return nil, derr
	}
	amt, aerr := parseAmount(installmentAmount)
	if aerr != nil {
		return nil, aerr
	}
	if amt.IsZero() {
		return nil, shared.NewError(shared.ErrValidation, "el monto debe ser mayor a 0")
	}
	switch kind {
	case KindUnico:
		installmentsTotal = 1
	case KindCuotas:
		if installmentsTotal < 1 {
			return nil, shared.NewError(shared.ErrValidation, "las cuotas totales deben ser al menos 1")
		}
		if installmentsTotal > maxInstallments {
			return nil, shared.NewError(shared.ErrValidation,
				fmt.Sprintf("las cuotas totales no pueden ser más de %d", maxInstallments))
		}
	default:
		return nil, shared.NewError(shared.ErrValidation, "tipo inválido (use 'unico' o 'cuotas')")
	}
	return &Expense{
		UserID:            uid,
		Date:              date,
		Description:       strings.TrimSpace(description),
		Category:          strings.TrimSpace(category),
		Merchant:          strings.TrimSpace(merchant),
		CardID:            cardID,
		Kind:              kind,
		InstallmentAmount: amt,
		InstallmentsTotal: installmentsTotal,
		Currency:          CurrencyCLP,
	}, nil
}

// maxInstallments is a sanity ceiling, not a bank rule: Chilean issuers cap
// purchases at about 48 cuotas commercially (no legal cap), and consumer loans
// entered as cuotas run longer, so this only stops typos such as 1200.
const maxInstallments = 120

// generateInstallments creates one pending row per cuota for a new expense.
func generateInstallments(ctx context.Context, tx bun.Tx, ex *Expense, cutoff cardCutoff) error {
	return generateInstallmentsFrom(ctx, tx, ex, cutoff, "", 0)
}

// generateInstallmentsFrom is generateInstallments with the first cuota's
// period fixed by the caller (a card statement knows it; "" derives it from the
// purchase date and the card's cutoff) and the first paidCount cuotas marked
// pagado (a statement's cuota n means cuotas 1..n-1 were already billed).
func generateInstallmentsFrom(ctx context.Context, tx bun.Tx, ex *Expense, cutoff cardCutoff, firstPeriod string, paidCount int) error {
	total := ex.InstallmentsTotal
	if ex.Kind == KindUnico {
		total = 1
	}
	first := firstPeriod
	if first == "" {
		first = cutoff.periodOf(ex.Date)
	}
	now := time.Now()
	insts := make([]Installment, 0, total)
	for i := range total {
		inst := Installment{
			UserID:    ex.UserID,
			ExpenseID: ex.ID,
			Number:    i + 1,
			Total:     total,
			Period:    addMonths(first, i),
			Amount:    ex.InstallmentAmount,
			Status:    StatusPendiente,
		}
		if i < paidCount {
			inst.Status = StatusPagado
			paidAt := now
			inst.PaidAt = &paidAt
		}
		insts = append(insts, inst)
	}
	_, err := tx.NewInsert().Model(&insts).Exec(ctx)
	return err
}

// SetInstallmentPaid marks (or unmarks) one cuota. Cuotas of an expense in the
// trash are frozen with it, so restoring brings them back exactly as they were.
func (s *FinanceService) SetInstallmentPaid(ctx context.Context, id int64, paid bool) OpResult {
	uid := s.uid()
	q := s.db.NewUpdate().Model((*Installment)(nil)).
		Where("id = ? AND user_id = ?", id, uid).
		Where("expense_id IN (SELECT id FROM expenses WHERE user_id = ? AND deleted_at IS NULL)", uid)
	if paid {
		q = q.Set("status = ?", StatusPagado).Set("paid_at = ?", time.Now())
	} else {
		q = q.Set("status = ?", StatusPendiente).Set("paid_at = NULL")
	}
	res, err := q.Exec(ctx)
	return OpResult{Error: requireOne(res, err, "cuota no encontrada")}
}

// ---------- fixed expenses (recurring) ----------

// loadFixed returns every fixed expense plus its amount history grouped by id.
// deletedOnly selects only soft-deleted fixed expenses (used by ListTrash); the
// amount/payment history tables have no deleted_at of their own and ride along
// with the parent automatically.
func (s *FinanceService) loadFixed(ctx context.Context, uid int64, deletedOnly bool) ([]FixedExpense, map[int64][]FixedExpenseAmount, error) {
	var fixed []FixedExpense
	q := s.db.NewSelect().Model(&fixed).Where("user_id = ?", uid)
	if deletedOnly {
		q = q.WhereDeleted()
	}
	if err := q.Scan(ctx); err != nil {
		return nil, nil, err
	}
	byID := map[int64][]FixedExpenseAmount{}
	if len(fixed) > 0 {
		ids := make([]int64, len(fixed))
		for i, fe := range fixed {
			ids[i] = fe.ID
		}
		var amounts []FixedExpenseAmount
		if err := s.db.NewSelect().Model(&amounts).
			Where("fixed_expense_id IN (?)", bun.List(ids)).Scan(ctx); err != nil {
			return nil, nil, err
		}
		for _, a := range amounts {
			byID[a.FixedExpenseID] = append(byID[a.FixedExpenseID], a)
		}
	}
	return fixed, byID, nil
}

// fixedChargesFor builds the movimientos for every fixed expense billed in `period`,
// resolving the amount in effect and the paid/pending status for that month.
func (s *FinanceService) fixedChargesFor(ctx context.Context, uid int64, period string) ([]Movimiento, error) {
	fixed, amountsByID, err := s.loadFixed(ctx, uid, false)
	if err != nil {
		return nil, err
	}
	var pays []FixedExpensePayment
	if err := s.db.NewSelect().Model(&pays).
		Where("period = ?", period).
		Where("fixed_expense_id IN (SELECT id FROM fixed_expenses WHERE user_id = ?)", uid).
		Scan(ctx); err != nil {
		return nil, err
	}
	paid := make(map[int64]bool, len(pays))
	for _, p := range pays {
		paid[p.FixedExpenseID] = true
	}
	uf, err := s.loadUF(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]Movimiento, 0, len(fixed))
	for _, fe := range fixed {
		if !fe.billsIn(period) {
			continue
		}
		status := StatusPendiente
		if paid[fe.ID] {
			status = StatusPagado
		}
		clp, original, estimated := fixedCharge(fe, amountsByID[fe.ID], uf, period)
		id := fe.ID
		mv := Movimiento{
			Source:      SourceFijo,
			FixedID:     &id,
			Description: fe.Description,
			Category:    fe.Category,
			CardID:      fe.CardID,
			Kind:        SourceFijo,
			Number:      1,
			Total:       1,
			Amount:      clp,
			Status:      status,
			Estimado:    estimated,
		}
		if fe.Currency == CurrencyUF {
			mv.UFAmount = &original
		}
		out = append(out, mv)
	}
	return out, nil
}

// sumFixedBetween totals every fixed-expense charge of the months strictly
// between `after` ("" = from the start) and `before`, used to carry the running
// balance forward (fixedTotal keeps the monthly CLP case independent of the
// months elapsed).
func (s *FinanceService) sumFixedBetween(ctx context.Context, uid int64, after, before string) (types.Decimal, error) {
	fixed, amountsByID, err := s.loadFixed(ctx, uid, false)
	if err != nil {
		return types.Zero(), err
	}
	uf, err := s.loadUF(ctx)
	if err != nil {
		return types.Zero(), err
	}
	total := types.Zero()
	first := ""
	if after != "" {
		first = addMonths(after, 1)
	}
	last := addMonths(before, -1) // último mes a considerar (inclusive)
	for _, fe := range fixed {
		if !validPeriod(fe.StartPeriod) {
			continue
		}
		total = total.Add(fixedTotal(fe, amountsByID[fe.ID], uf, first, last))
	}
	return total, nil
}

// fixedDisplayPeriod is the month whose amount represents a fixed expense "now":
// today, or its start when it is future-dated (so the configured amount shows).
func fixedDisplayPeriod(fe FixedExpense, now string) string {
	return max(now, fe.StartPeriod)
}

func (s *FinanceService) ListFixedExpenses(ctx context.Context) ([]FixedExpenseView, error) {
	uid := s.uid()
	fixed, amountsByID, err := s.loadFixed(ctx, uid, false)
	if err != nil {
		return nil, err
	}
	// cardMapAll (not ListCards) so a fixed expense still shows the name of a
	// card that was since soft-deleted.
	cardByID, err := s.cardMapAll(ctx, uid)
	if err != nil {
		return nil, err
	}
	uf, err := s.loadUF(ctx)
	if err != nil {
		return nil, err
	}
	now := currentPeriod()
	out := make([]FixedExpenseView, 0, len(fixed))
	for _, fe := range fixed {
		clp, original, _ := fixedCharge(fe, amountsByID[fe.ID], uf, fixedDisplayPeriod(fe, now))
		v := FixedExpenseView{
			FixedExpense:     fe,
			CurrentAmount:    original,
			CurrentAmountCLP: clp,
			NextPeriod:       fe.nextBilling(now),
			Active:           fe.activeIn(now),
		}
		if fe.CardID != nil {
			if c, ok := cardByID[*fe.CardID]; ok {
				v.CardName = c.Name
			}
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b FixedExpenseView) int { return strings.Compare(a.Description, b.Description) })
	return out, nil
}

// CreateFixedExpense adds a recurring charge billed every intervalMonths months
// (1, 2, 3, 4, 6 or 12) from startPeriod, priced in currency (CLP or UF).
func (s *FinanceService) CreateFixedExpense(
	ctx context.Context, description, category string, cardID *int64, startPeriod, amount string,
	intervalMonths int, currency string,
) FixedExpenseResult {
	desc := strings.TrimSpace(description)
	if desc == "" {
		return FixedExpenseResult{Error: shared.NewError(shared.ErrValidation, "la descripción es obligatoria")}
	}
	if !validPeriod(startPeriod) {
		return FixedExpenseResult{Error: shared.NewError(shared.ErrValidation, "período inicial inválido (use YYYY-MM)")}
	}
	if !slices.Contains(validIntervals, intervalMonths) {
		return FixedExpenseResult{Error: shared.NewError(shared.ErrValidation, "frecuencia inválida (cada 1, 2, 3, 4, 6 o 12 meses)")}
	}
	if currency != CurrencyCLP && currency != CurrencyUF {
		return FixedExpenseResult{Error: shared.NewError(shared.ErrValidation, "moneda inválida (CLP o UF)")}
	}
	amt, aerr := parseAmount(amount)
	if aerr != nil {
		return FixedExpenseResult{Error: aerr}
	}
	if amt.IsZero() {
		return FixedExpenseResult{Error: shared.NewError(shared.ErrValidation, "el monto debe ser mayor a 0")}
	}
	uid := s.uid()
	if _, aerr := s.cutoffFor(ctx, uid, cardID, false); aerr != nil {
		return FixedExpenseResult{Error: aerr}
	}
	fe := &FixedExpense{
		UserID:         uid,
		Description:    desc,
		Category:       strings.TrimSpace(category),
		CardID:         cardID,
		StartPeriod:    startPeriod,
		IntervalMonths: intervalMonths,
		Currency:       currency,
	}
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewInsert().Model(fe).Returning("*").Exec(ctx); err != nil {
			return err
		}
		row := &FixedExpenseAmount{FixedExpenseID: fe.ID, EffectiveFrom: startPeriod, Amount: amt}
		_, err := tx.NewInsert().Model(row).Exec(ctx)
		return err
	})
	if err != nil {
		return FixedExpenseResult{Error: internalErr(err)}
	}
	return FixedExpenseResult{Data: fe}
}

func (s *FinanceService) UpdateFixedExpense(
	ctx context.Context, id int64, description, category string, cardID *int64,
) FixedExpenseResult {
	desc := strings.TrimSpace(description)
	if desc == "" {
		return FixedExpenseResult{Error: shared.NewError(shared.ErrValidation, "la descripción es obligatoria")}
	}
	uid := s.uid()
	old, err := ownFixedExpense(ctx, s.db, uid, id)
	if err != nil {
		return FixedExpenseResult{Error: appErr(err)}
	}
	if _, aerr := s.cutoffFor(ctx, uid, cardID, sameCard(old.CardID, cardID)); aerr != nil {
		return FixedExpenseResult{Error: aerr}
	}
	fe := &FixedExpense{ID: id, Description: desc, Category: strings.TrimSpace(category), CardID: cardID}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewUpdate().Model(fe).
			Column("description", "category", "card_id").WherePK().Where("user_id = ?", uid).Exec(ctx)
		if aerr := requireOne(res, err, "gasto fijo no encontrado"); aerr != nil {
			return aerr
		}
		return tx.NewSelect().Model(fe).Where("id = ? AND user_id = ?", id, uid).Scan(ctx)
	})
	if err != nil {
		return FixedExpenseResult{Error: appErr(err)}
	}
	return FixedExpenseResult{Data: fe}
}

// ownFixedExpense returns the (non-deleted) fixed expense id if it belongs to uid,
// or fails with NotFound. The amount/payment tables carry no user_id of their
// own, so every write to them must pass through this check first.
func ownFixedExpense(ctx context.Context, db bun.IDB, uid, id int64) (*FixedExpense, error) {
	fe := new(FixedExpense)
	err := db.NewSelect().Model(fe).Where("id = ? AND user_id = ?", id, uid).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, shared.NewError(shared.ErrNotFound, "gasto fijo no encontrado")
	}
	if err != nil {
		return nil, fmt.Errorf("loading fixed expense: %w", err)
	}
	return fe, nil
}

// requireActiveIn fails unless period falls within the fixed expense's life: an
// amount change outside [start, end] would never show up anywhere.
func requireActiveIn(fe *FixedExpense, period, action string) error {
	if period < fe.StartPeriod {
		return shared.NewError(shared.ErrValidation,
			fmt.Sprintf("no se puede %s en %s: el gasto fijo empieza en %s", action, period, fe.StartPeriod))
	}
	if fe.EndPeriod != "" && period > fe.EndPeriod {
		return shared.NewError(shared.ErrValidation,
			fmt.Sprintf("no se puede %s en %s: el gasto fijo terminó en %s", action, period, fe.EndPeriod))
	}
	return nil
}

// requireBillsIn fails unless the fixed expense charges in period: a payment
// (or a bank charge linked to it) in a month off its schedule would never show.
func requireBillsIn(fe *FixedExpense, period, action string) error {
	if err := requireActiveIn(fe, period, action); err != nil {
		return err
	}
	if !fe.billsIn(period) {
		return shared.NewError(shared.ErrValidation,
			fmt.Sprintf("no se puede %s en %s: el gasto fijo cobra cada %d meses (próximo: %s)",
				action, period, fe.interval(), fe.nextBilling(period)))
	}
	return nil
}

// SetFixedExpenseAmount sets the amount effective from `fromPeriod` onward without
// touching earlier months (the "edit this month onward" semantics). fromPeriod
// must fall while the fixed expense bills.
func (s *FinanceService) SetFixedExpenseAmount(ctx context.Context, id int64, fromPeriod, amount string) OpResult {
	if !validPeriod(fromPeriod) {
		return OpResult{Error: invalidPeriod()}
	}
	amt, aerr := parseAmount(amount)
	if aerr != nil {
		return OpResult{Error: aerr}
	}
	if amt.IsZero() {
		return OpResult{Error: shared.NewError(shared.ErrValidation, "el monto debe ser mayor a 0")}
	}
	uid := s.uid()
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		fe, err := ownFixedExpense(ctx, tx, uid, id)
		if err != nil {
			return err
		}
		if err := requireActiveIn(fe, fromPeriod, "cambiar el monto"); err != nil {
			return err
		}
		row := &FixedExpenseAmount{FixedExpenseID: id, EffectiveFrom: fromPeriod, Amount: amt}
		_, err = tx.NewInsert().Model(row).
			On("CONFLICT (fixed_expense_id, effective_from) DO UPDATE").
			Set("amount = EXCLUDED.amount").Exec(ctx)
		return err
	})
	if err != nil {
		return OpResult{Error: appErr(err)}
	}
	return OpResult{}
}

// EndFixedExpense cancels a fixed expense starting at `fromPeriod`: the last billed
// month becomes the month right before it. Earlier months stay intact. It must
// have billed at least once: ending it at its first month would leave a row
// that never bills (deleting it is the way to do that).
func (s *FinanceService) EndFixedExpense(ctx context.Context, id int64, fromPeriod string) OpResult {
	if !validPeriod(fromPeriod) {
		return OpResult{Error: invalidPeriod()}
	}
	uid := s.uid()
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		fe, err := ownFixedExpense(ctx, tx, uid, id)
		if err != nil {
			return err
		}
		if fromPeriod <= fe.StartPeriod {
			return shared.NewError(shared.ErrValidation, fmt.Sprintf(
				"el gasto fijo empieza en %s: cancélalo desde un mes posterior, o elimínalo", fe.StartPeriod))
		}
		_, err = tx.NewUpdate().Model(fe).Set("end_period = ?", addMonths(fromPeriod, -1)).WherePK().Exec(ctx)
		return err
	})
	if err != nil {
		return OpResult{Error: appErr(err)}
	}
	return OpResult{}
}

// DeleteFixedExpense soft-deletes the fixed expense. Its amount/payment history
// rows are never touched, so restoring brings the full history back untouched.
func (s *FinanceService) DeleteFixedExpense(ctx context.Context, id int64) OpResult {
	return s.softDelete(ctx, (*FixedExpense)(nil), id, "gasto fijo no encontrado")
}

// RestoreFixedExpense undoes a soft delete.
func (s *FinanceService) RestoreFixedExpense(ctx context.Context, id int64) OpResult {
	return s.restore(ctx, (*FixedExpense)(nil), id, "gasto fijo no encontrado", "")
}

// SetFixedExpensePaid marks (or unmarks) a fixed expense as paid for a single
// month. Marking needs a month it bills in; unmarking is always allowed, so a
// stray payment can be cleared.
func (s *FinanceService) SetFixedExpensePaid(ctx context.Context, id int64, period string, paid bool) OpResult {
	if !validPeriod(period) {
		return OpResult{Error: invalidPeriod()}
	}
	uid := s.uid()
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		fe, err := ownFixedExpense(ctx, tx, uid, id)
		if err != nil {
			return err
		}
		if paid {
			if err := requireBillsIn(fe, period, "marcarlo pagado"); err != nil {
				return err
			}
			now := time.Now()
			row := &FixedExpensePayment{FixedExpenseID: id, Period: period, PaidAt: &now}
			_, err = tx.NewInsert().Model(row).
				On("CONFLICT (fixed_expense_id, period) DO UPDATE").
				Set("paid_at = EXCLUDED.paid_at").Exec(ctx)
			return err
		}
		_, err = tx.NewDelete().Model((*FixedExpensePayment)(nil)).
			Where("fixed_expense_id = ? AND period = ?", id, period).Exec(ctx)
		return err
	})
	if err != nil {
		return OpResult{Error: appErr(err)}
	}
	return OpResult{}
}

// ---------- summaries ----------

// cumulativeBalanceBefore returns the running account balance carried into
// `period` (positive or negative), and the reconciled month it starts from ("",
// when none). With no reconciliation it is Σ salaries + Σ extras − Σ gastos −
// Σ ahorro of every period before `period`; with one, it is that month's real
// closing balance plus the same flows of the months after it. Sums are done in
// Go with types.Decimal — never SQLite SUM() over TEXT columns.
func (s *FinanceService) cumulativeBalanceBefore(ctx context.Context, uid int64, period string) (types.Decimal, string, error) {
	anchor, err := s.reconciliationBefore(ctx, uid, period)
	if err != nil {
		return types.Zero(), "", err
	}
	// Periods are YYYY-MM, so every one sorts after "": with no anchor the
	// same `period > after` bound reads the whole history.
	base, after := types.Zero(), ""
	if anchor != nil {
		base, after = anchor.Amount, anchor.Period
	}
	flows, err := s.flowsBetween(ctx, uid, after, period)
	if err != nil {
		return types.Zero(), "", err
	}
	return base.Add(flows), after, nil
}

// flowsBetween is the net of every month strictly between `after` and
// `before`: salaries + extras − cuotas − fixed expenses − savings contributions.
func (s *FinanceService) flowsBetween(ctx context.Context, uid int64, after, before string) (types.Decimal, error) {
	// Only the amount column is read: this runs on every summary and walks the
	// whole history, and full rows (timestamps parsed, structs allocated) made
	// it the bulk of MonthlySummary's cost. Salaries (no timestamps) come
	// month by month, the base salary filling the months without one.
	first := ""
	if after != "" {
		first = addMonths(after, 1)
	}
	byMonth, err := s.salaryByMonth(ctx, uid, first, addMonths(before, -1))
	if err != nil {
		return types.Zero(), fmt.Errorf("salaries before %s: %w", before, err)
	}
	salaries := types.Zero()
	for _, ms := range byMonth {
		salaries = salaries.Add(ms.amount)
	}
	incomes, err := sumAmounts(ctx, s.db.NewSelect().Model((*Income)(nil)).
		Where("user_id = ? AND period > ? AND period < ?", uid, after, before))
	if err != nil {
		return types.Zero(), fmt.Errorf("incomes before %s: %w", before, err)
	}
	cuotas, err := sumAmounts(ctx, s.db.NewSelect().Model((*Installment)(nil)).
		Where("user_id = ? AND period > ? AND period < ?", uid, after, before).
		Where("expense_id IN (SELECT id FROM expenses WHERE user_id = ? AND deleted_at IS NULL)", uid))
	if err != nil {
		return types.Zero(), fmt.Errorf("cuotas before %s: %w", before, err)
	}
	// Recurring fixed expenses charged in those months.
	fixedTotal, err := s.sumFixedBetween(ctx, uid, after, before)
	if err != nil {
		return types.Zero(), err
	}
	// Savings contributions left the account too; refunds came back into it.
	saved, err := s.savingsBetween(ctx, uid, after, before)
	if err != nil {
		return types.Zero(), err
	}
	refunded, err := s.refundsBetween(ctx, uid, after, before)
	if err != nil {
		return types.Zero(), err
	}
	return salaries.Add(incomes).Sub(cuotas).Sub(fixedTotal).Sub(saved).Add(refunded), nil
}

func (s *FinanceService) MonthlySummary(ctx context.Context, period string) MonthlySummaryResult {
	if !validPeriod(period) {
		return MonthlySummaryResult{Error: invalidPeriod()}
	}
	sum, err := s.monthlySummary(ctx, s.uid(), period)
	if err != nil {
		return MonthlySummaryResult{Error: internalErr(err)}
	}
	return MonthlySummaryResult{Data: sum}
}

func (s *FinanceService) monthlySummary(ctx context.Context, uid int64, period string) (*MonthlySummary, error) {
	salary, err := s.salaryFor(ctx, uid, period)
	if err != nil {
		return nil, err
	}
	acumulado, acumuladoDesde, err := s.cumulativeBalanceBefore(ctx, uid, period)
	if err != nil {
		return nil, err
	}
	incomes, err := s.listIncomes(ctx, uid, period)
	if err != nil {
		return nil, err
	}
	cards, err := s.listCards(ctx, uid)
	if err != nil {
		return nil, err
	}
	// cardMapAll (not listCards) so a movimiento still shows the name of a card
	// that was since soft-deleted.
	cardByID, err := s.cardMapAll(ctx, uid)
	if err != nil {
		return nil, err
	}

	// Installments billed this period (with their expense joined in). A
	// soft-deleted expense's installments are excluded explicitly: the
	// Relation("Expense") join leaves Expense nil for them rather than
	// dropping the row, which would otherwise leak into the totals below.
	var insts []Installment
	if err := s.db.NewSelect().Model(&insts).Relation("Expense").
		Where("inst.user_id = ? AND inst.period = ?", uid, period).
		Where("inst.expense_id IN (SELECT id FROM expenses WHERE deleted_at IS NULL)").
		Order("inst.id ASC").Scan(ctx); err != nil {
		return nil, err
	}

	sum := &MonthlySummary{
		Period:         period,
		Salary:         salary.amount,
		SalaryExpected: salary.expected,
		Acumulado:      acumulado,
		Extras:         types.Zero(),
		Gastos:         types.Zero(),
		Pendiente:      types.Zero(),
		Pagado:         types.Zero(),
		Movimientos:    []Movimiento{},
		PorCategoria:   []CategoryTotal{},
		PorTarjeta:     []CardDebt{},
		Incomes:        incomes,
		Presupuestos:   []BudgetStatus{},

		AcumuladoDesde: acumuladoDesde,
	}
	for _, inc := range incomes {
		sum.Extras = sum.Extras.Add(inc.Amount)
	}
	sum.Ingresos = sum.Salary.Add(sum.Extras)
	sum.Disponible = sum.Acumulado.Add(sum.Ingresos)

	expenseIDs := make([]int64, 0, len(insts))
	for _, inst := range insts {
		expenseIDs = append(expenseIDs, inst.ExpenseID)
	}
	tagsOf, err := s.tagsByExpense(ctx, uid, expenseIDs)
	if err != nil {
		return nil, err
	}
	refsOf, err := s.referencesByExpense(ctx, uid, expenseIDs)
	if err != nil {
		return nil, err
	}
	emailOf, err := s.fromEmail(ctx, uid, expenseIDs)
	if err != nil {
		return nil, err
	}
	progressOf, err := s.cuotaProgressAt(ctx, uid, period, insts)
	if err != nil {
		return nil, err
	}
	split, err := s.loadSplitter(ctx, s.db, uid)
	if err != nil {
		return nil, err
	}

	catTotals := map[string]types.Decimal{}
	gastoMesByCard := map[int64]types.Decimal{}
	add := func(mv Movimiento) {
		mv.Category = categoryOrDefault(mv.Category)
		// A split expense's cuota (or refund) counts in each of its categories.
		if mv.Splits = split.shares(mv.ExpenseID, mv.Amount); mv.Splits == nil || mv.Source == SourceFijo {
			mv.Splits = []CategoryTotal{}
		}
		if mv.Tags = tagsOf[mv.ExpenseID]; mv.Tags == nil || mv.Source != SourceCuota {
			mv.Tags = []string{}
		}
		if mv.References = refsOf[mv.ExpenseID]; mv.References == nil || mv.Source != SourceCuota {
			mv.References = []string{}
		}
		mv.FromEmail = mv.Source == SourceCuota && emailOf[mv.ExpenseID]
		if mv.CardID != nil {
			if c, ok := cardByID[*mv.CardID]; ok {
				mv.CardName = c.Name
			}
			gastoMesByCard[*mv.CardID] = gastoMesByCard[*mv.CardID].Add(mv.Amount)
		}
		sum.Movimientos = append(sum.Movimientos, mv)
		sum.Gastos = sum.Gastos.Add(mv.Amount)
		if mv.Status == StatusPagado {
			sum.Pagado = sum.Pagado.Add(mv.Amount)
		} else {
			sum.Pendiente = sum.Pendiente.Add(mv.Amount)
		}
		split.each(mv.ExpenseID, mv.Category, mv.Amount, func(c string, share types.Decimal) {
			catTotals[c] = catTotals[c].Add(share)
		})
	}

	for _, inst := range insts {
		mv := Movimiento{
			Source:        SourceCuota,
			InstallmentID: inst.ID,
			Number:        inst.Number,
			Total:         inst.Total,
			Amount:        inst.Amount,
			Status:        inst.Status,
		}
		if p, ok := progressOf[inst.ExpenseID]; ok {
			mv.SoFar, mv.Remaining, mv.RemainingCount = &p.soFar, &p.remaining, p.remainingCount
		}
		if ex := inst.Expense; ex != nil {
			mv.ExpenseID = ex.ID
			mv.Description = ex.Description
			mv.BankDescription = ex.BankDescription
			mv.Note = ex.Note
			if ex.Currency != "" && ex.Currency != CurrencyCLP {
				mv.Currency, mv.OriginalAmount = ex.Currency, ex.OriginalAmount
			}
			mv.Category = ex.Category
			mv.Merchant = ex.Merchant
			mv.CardID = ex.CardID
			mv.Kind = ex.Kind
			mv.Date = &ex.Date
		}
		add(mv)
	}

	// Recurring fixed expenses billed this month (subscriptions, services). They
	// fold into the same totals/movimientos as installments.
	fixedMovs, err := s.fixedChargesFor(ctx, uid, period)
	if err != nil {
		return nil, err
	}
	for _, mv := range fixedMovs {
		add(mv)
	}
	// Refunds arrived this month: negative movimientos, net of their category and card.
	refunds, err := s.refundsIn(ctx, uid, period, period)
	if err != nil {
		return nil, err
	}
	for _, r := range refunds {
		add(refundMovimiento(r))
	}

	ahorro, err := s.savingsIn(ctx, uid, period)
	if err != nil {
		return nil, err
	}
	sum.Ahorro = ahorro
	sum.Balance = sum.Disponible.Sub(sum.Gastos).Sub(ahorro)
	sum.Alcanza = sum.Disponible.GTE(sum.Gastos.Add(ahorro))
	sum.PorCategoria = sortedCategoryTotals(catTotals)

	recs, err := s.reconciliationsIn(ctx, uid, period, period)
	if err != nil {
		return nil, err
	}
	if closing, ok := recs[period]; ok {
		sum.Conciliacion = &ReconciliationStatus{SaldoReal: closing, Calculado: sum.Balance, Diferencia: closing.Sub(sum.Balance)}
	}

	budgets, err := s.budgetStatuses(ctx, uid, period, catTotals)
	if err != nil {
		return nil, err
	}
	sum.Presupuestos = budgets

	// Cupo usado per card = all PENDING installments across every period.
	cupoUsado, err := s.pendingByCard(ctx, uid)
	if err != nil {
		return nil, err
	}
	for _, c := range cards {
		used := cupoUsado[c.ID]
		sum.PorTarjeta = append(sum.PorTarjeta, CardDebt{
			Card:           c,
			GastoMes:       gastoMesByCard[c.ID],
			CupoUsado:      used,
			CupoDisponible: c.CreditLimit.Sub(used),
		})
	}
	return sum, nil
}

// sumAmounts adds up the `amount` column of the rows q selects. Money is TEXT
// and summed as decimals in Go — never with SQLite's SUM(), which goes through
// floats. q must select a model with an amount column (soft-delete filters of
// the model still apply).
func sumAmounts(ctx context.Context, q *bun.SelectQuery) (types.Decimal, error) {
	// A struct row, not []types.Decimal: bun would take a slice of structs
	// (Decimal is one) for a model and look for its fields as columns.
	var rows []struct {
		Amount types.Decimal `bun:"amount"`
	}
	if err := q.Column("amount").Scan(ctx, &rows); err != nil {
		return types.Zero(), err
	}
	total := types.Zero()
	for _, r := range rows {
		total = total.Add(r.Amount)
	}
	return total, nil
}

// cardChargesIn is what the app bills to each card in `period`: the cuotas of
// live expenses and the fixed expenses charged to it — the same total as
// MonthlySummary's PorTarjeta[].GastoMes, without the rest of the summary (the
// carried balance alone rescans the whole history). The statement list needs
// it once per billed month.
func (s *FinanceService) cardChargesIn(ctx context.Context, uid int64, period string) (map[int64]types.Decimal, error) {
	var rows []struct {
		CardID int64         `bun:"card_id"`
		Amount types.Decimal `bun:"amount"`
	}
	if err := s.db.NewRaw(`
		SELECT e.card_id, i.amount FROM installments AS i
		JOIN expenses AS e ON e.id = i.expense_id
		WHERE i.user_id = ? AND i.period = ? AND e.deleted_at IS NULL AND e.card_id IS NOT NULL`,
		uid, period).Scan(ctx, &rows); err != nil {
		return nil, fmt.Errorf("card installments: %w", err)
	}
	out := map[int64]types.Decimal{}
	for _, r := range rows {
		out[r.CardID] = out[r.CardID].Add(r.Amount)
	}
	fixed, err := s.fixedChargesFor(ctx, uid, period)
	if err != nil {
		return nil, err
	}
	for _, mv := range fixed {
		if mv.CardID != nil {
			out[*mv.CardID] = out[*mv.CardID].Add(mv.Amount)
		}
	}
	// A refund to a card is a credit on its statement.
	refunds, err := s.refundsIn(ctx, uid, period, period)
	if err != nil {
		return nil, err
	}
	for _, r := range refunds {
		if r.CardID != nil {
			out[*r.CardID] = out[*r.CardID].Sub(r.Amount)
		}
	}
	return out, nil
}

// pendingByCard sums all pending installments of non-deleted expenses grouped by
// their expense's card. Only card and amount are read: it runs on every
// summary over every pending cuota, and loading full installments with their
// expenses made it most of MonthlySummary's cost.
func (s *FinanceService) pendingByCard(ctx context.Context, uid int64) (map[int64]types.Decimal, error) {
	var rows []struct {
		CardID int64         `bun:"card_id"`
		Amount types.Decimal `bun:"amount"`
	}
	if err := s.db.NewRaw(`
		SELECT e.card_id, i.amount FROM installments AS i
		JOIN expenses AS e ON e.id = i.expense_id
		WHERE i.user_id = ? AND i.status = ? AND e.deleted_at IS NULL AND e.card_id IS NOT NULL`,
		uid, StatusPendiente).Scan(ctx, &rows); err != nil {
		return nil, fmt.Errorf("pending cuotas by card: %w", err)
	}
	out := map[int64]types.Decimal{}
	for _, r := range rows {
		out[r.CardID] = out[r.CardID].Add(r.Amount)
	}
	return out, nil
}

func (s *FinanceService) YearSummary(ctx context.Context, year int) YearSummaryResult {
	if year < 2000 || year > 3000 {
		return YearSummaryResult{Error: shared.NewError(shared.ErrValidation, "año inválido")}
	}
	out, err := s.yearSummary(ctx, s.uid(), year)
	if err != nil {
		return YearSummaryResult{Error: internalErr(err)}
	}
	return YearSummaryResult{Data: out}
}

func (s *FinanceService) yearSummary(ctx context.Context, uid int64, year int) (*YearSummary, error) {
	prefix := itoa4(year) + "-"

	// Carry-in from every period before this year.
	saldo, _, err := s.cumulativeBalanceBefore(ctx, uid, prefix+"01")
	if err != nil {
		return nil, err
	}
	// A month reconciled inside the year resets the running balance to the real one.
	realByMonth, err := s.reconciliationsIn(ctx, uid, prefix+"01", prefix+"12")
	if err != nil {
		return nil, err
	}

	salaryByMonth, err := s.salaryByMonth(ctx, uid, prefix+"01", prefix+"12")
	if err != nil {
		return nil, err
	}

	var incomes []Income
	if err := s.db.NewSelect().Model(&incomes).Where("user_id = ? AND period LIKE ?", uid, prefix+"%").Scan(ctx); err != nil {
		return nil, err
	}
	var insts []Installment
	if err := s.db.NewSelect().Model(&insts).Relation("Expense").
		Where("inst.user_id = ? AND inst.period LIKE ?", uid, prefix+"%").
		Where("inst.expense_id IN (SELECT id FROM expenses WHERE deleted_at IS NULL)").
		Scan(ctx); err != nil {
		return nil, err
	}

	extrasByMonth := map[string]types.Decimal{}
	for _, inc := range incomes {
		extrasByMonth[inc.Period] = extrasByMonth[inc.Period].Add(inc.Amount)
	}

	split, err := s.loadSplitter(ctx, s.db, uid)
	if err != nil {
		return nil, err
	}
	gastosByMonth := map[string]types.Decimal{}
	byCat := newCategoryMonths()
	for _, inst := range insts {
		gastosByMonth[inst.Period] = gastosByMonth[inst.Period].Add(inst.Amount)
		cat := ""
		if inst.Expense != nil {
			cat = inst.Expense.Category
		}
		split.each(inst.ExpenseID, cat, inst.Amount, func(c string, share types.Decimal) { byCat.add(c, inst.Period, share) })
	}

	// Fold recurring fixed expenses into each month's gastos and the category totals.
	fixed, amountsByID, err := s.loadFixed(ctx, uid, false)
	if err != nil {
		return nil, err
	}
	uf, err := s.loadUF(ctx)
	if err != nil {
		return nil, err
	}
	for m := 1; m <= 12; m++ {
		period := prefix + pad2(m)
		for _, fe := range fixed {
			if !fe.billsIn(period) {
				continue
			}
			amt, _, _ := fixedCharge(fe, amountsByID[fe.ID], uf, period)
			gastosByMonth[period] = gastosByMonth[period].Add(amt)
			byCat.add(fe.Category, period, amt)
		}
	}
	// Refunds lower their month's gastos and their expense's category.
	refunds, err := s.refundsIn(ctx, uid, prefix+"01", prefix+"12")
	if err != nil {
		return nil, err
	}
	for _, r := range refunds {
		neg := types.Zero().Sub(r.Amount)
		gastosByMonth[r.Period] = gastosByMonth[r.Period].Add(neg)
		split.each(r.ExpenseID, r.Category, neg, func(c string, share types.Decimal) { byCat.add(c, r.Period, share) })
	}

	ahorroByMonth, err := s.savingsByMonth(ctx, uid, prefix+"01", prefix+"12")
	if err != nil {
		return nil, err
	}

	out := &YearSummary{
		Year:          year,
		Months:        make([]YearMonth, 0, 12),
		TotalIngresos: types.Zero(),
		TotalGastos:   types.Zero(),
		TotalAhorro:   types.Zero(),
		TotalBalance:  types.Zero(),
	}
	for m := 1; m <= 12; m++ {
		period := prefix + pad2(m)
		ingresos := salaryByMonth[period].amount.Add(extrasByMonth[period])
		gastos := gastosByMonth[period]
		ahorro := ahorroByMonth[period]
		balance := ingresos.Sub(gastos).Sub(ahorro)
		saldo = saldo.Add(balance) // running account balance at month close
		closing, conciliado := realByMonth[period]
		if conciliado {
			saldo = closing
		}
		out.Months = append(out.Months, YearMonth{
			Period:     period,
			Ingresos:   ingresos,
			Gastos:     gastos,
			Ahorro:     ahorro,
			Balance:    balance,
			Saldo:      saldo,
			Alcanza:    saldo.GTE(types.Zero()),
			Conciliado: conciliado,
		})
		out.TotalIngresos = out.TotalIngresos.Add(ingresos)
		out.TotalGastos = out.TotalGastos.Add(gastos)
		out.TotalAhorro = out.TotalAhorro.Add(ahorro)
	}
	out.TotalBalance = out.TotalIngresos.Sub(out.TotalGastos).Sub(out.TotalAhorro)
	out.PorCategoria, out.CategoriaMeses = byCat.rows()
	return out, nil
}

// categoryMonths accumulates a year's spending per category and month (1..12).
type categoryMonths map[string]*[12]types.Decimal

func newCategoryMonths() categoryMonths { return categoryMonths{} }

func (c categoryMonths) add(category, period string, amount types.Decimal) {
	category = categoryOrDefault(category)
	month := monthOf(period)
	if month < 1 {
		return
	}
	row, ok := c[category]
	if !ok {
		row = new([12]types.Decimal)
		c[category] = row
	}
	row[month-1] = row[month-1].Add(amount)
}

// rows returns the per-category year totals and the per-month breakdown, both
// ordered by total descending (ties by name, for a stable order).
func (c categoryMonths) rows() ([]CategoryTotal, []CategoryYearRow) {
	rows := make([]CategoryYearRow, 0, len(c))
	for cat, months := range c {
		total := types.Zero()
		for _, v := range months {
			total = total.Add(v)
		}
		rows = append(rows, CategoryYearRow{Category: cat, Months: months[:], Total: total})
	}
	slices.SortFunc(rows, func(a, b CategoryYearRow) int {
		return cmp.Or(b.Total.Cmp(a.Total), strings.Compare(a.Category, b.Category))
	})
	totals := make([]CategoryTotal, len(rows))
	for i, r := range rows {
		totals[i] = CategoryTotal{Category: r.Category, Total: r.Total}
	}
	return totals, rows
}

// monthOf returns the month number (1..12) of a YYYY-MM period, or 0 if invalid.
func monthOf(period string) int {
	t, err := time.Parse(periodLayout, period)
	if err != nil {
		return 0
	}
	return int(t.Month())
}

// ---------- trash (papelera) ----------

// trashModels maps a TrashItem type to its model. Deleting a row for good
// takes its children along by ON DELETE CASCADE (an expense's cuotas, a
// goal's contributions, a fixed expense's amounts and payments, a category's
// budgets) and unlinks what points at it by ON DELETE SET NULL (an inbox item
// becomes reopenable, an expense loses a purged card).
var trashModels = map[string]any{
	"card":         (*Card)(nil),
	"category":     (*Category)(nil),
	"merchant":     (*Merchant)(nil),
	"income":       (*Income)(nil),
	"expense":      (*Expense)(nil),
	"savingsgoal":  (*SavingsGoal)(nil),
	"fixedexpense": (*FixedExpense)(nil),
}

// PurgeTrashItem deletes one record of the trash for good (only a record in
// the trash: the trash is the confirm step).
func (s *FinanceService) PurgeTrashItem(ctx context.Context, itemType string, id int64) OpResult {
	model, ok := trashModels[itemType]
	if !ok {
		return OpResult{Error: shared.NewError(shared.ErrValidation, "tipo de elemento inválido: "+itemType)}
	}
	res, err := s.db.NewDelete().Model(model).WhereDeleted().
		Where("id = ? AND user_id = ?", id, s.uid()).ForceDelete().Exec(ctx)
	return OpResult{Error: requireOne(res, err, "el elemento no está en la papelera")}
}

// EmptyTrash deletes every record in the active profile's trash for good.
func (s *FinanceService) EmptyTrash(ctx context.Context) OpResult {
	uid := s.uid()
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for _, model := range trashModels {
			if _, err := tx.NewDelete().Model(model).WhereDeleted().Where("user_id = ?", uid).ForceDelete().Exec(ctx); err != nil {
				return fmt.Errorf("emptying trash: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return OpResult{Error: appErr(err)}
	}
	return OpResult{}
}

// ListTrash returns every soft-deleted record for the active user across all
// entity types, newest deletion first.
func (s *FinanceService) ListTrash(ctx context.Context) TrashResult {
	uid := s.uid()
	var out []TrashItem

	var cards []Card
	if err := s.db.NewSelect().Model(&cards).WhereDeleted().Where("user_id = ?", uid).Scan(ctx); err != nil {
		return TrashResult{Error: internalErr(err)}
	}
	for _, c := range cards {
		out = append(out, TrashItem{Type: "card", ID: c.ID, Description: c.Name, DeletedAt: *c.DeletedAt})
	}

	var cats []Category
	if err := s.db.NewSelect().Model(&cats).WhereDeleted().Where("user_id = ?", uid).Scan(ctx); err != nil {
		return TrashResult{Error: internalErr(err)}
	}
	for _, c := range cats {
		out = append(out, TrashItem{Type: "category", ID: c.ID, Description: c.Name, DeletedAt: *c.DeletedAt})
	}

	var mers []Merchant
	if err := s.db.NewSelect().Model(&mers).WhereDeleted().Where("user_id = ?", uid).Scan(ctx); err != nil {
		return TrashResult{Error: internalErr(err)}
	}
	for _, m := range mers {
		out = append(out, TrashItem{Type: "merchant", ID: m.ID, Description: m.Name, DeletedAt: *m.DeletedAt})
	}

	var incomes []Income
	if err := s.db.NewSelect().Model(&incomes).WhereDeleted().Where("user_id = ?", uid).Scan(ctx); err != nil {
		return TrashResult{Error: internalErr(err)}
	}
	for _, inc := range incomes {
		amt := inc.Amount
		out = append(out, TrashItem{Type: "income", ID: inc.ID, Description: inc.Description, Amount: &amt, Period: inc.Period, DeletedAt: *inc.DeletedAt})
	}

	var expenses []Expense
	if err := s.db.NewSelect().Model(&expenses).WhereDeleted().Where("user_id = ?", uid).Scan(ctx); err != nil {
		return TrashResult{Error: internalErr(err)}
	}
	for _, ex := range expenses {
		amt := ex.InstallmentAmount
		out = append(out, TrashItem{Type: "expense", ID: ex.ID, Description: ex.Description, Amount: &amt, DeletedAt: *ex.DeletedAt})
	}

	var goals []SavingsGoal
	if err := s.db.NewSelect().Model(&goals).WhereDeleted().Where("user_id = ?", uid).Scan(ctx); err != nil {
		return TrashResult{Error: internalErr(err)}
	}
	for _, g := range goals {
		amt := g.TargetAmount
		out = append(out, TrashItem{Type: "savingsgoal", ID: g.ID, Description: g.Name, Amount: &amt, DeletedAt: *g.DeletedAt})
	}

	fixed, amountsByID, err := s.loadFixed(ctx, uid, true)
	if err != nil {
		return TrashResult{Error: internalErr(err)}
	}
	uf, err := s.loadUF(ctx)
	if err != nil {
		return TrashResult{Error: internalErr(err)}
	}
	now := currentPeriod()
	for _, fe := range fixed {
		amt, _, _ := fixedCharge(fe, amountsByID[fe.ID], uf, fixedDisplayPeriod(fe, now)) // in pesos, like every trash amount
		out = append(out, TrashItem{Type: "fixedexpense", ID: fe.ID, Description: fe.Description, Amount: &amt, DeletedAt: *fe.DeletedAt})
	}

	slices.SortFunc(out, func(a, b TrashItem) int { return b.DeletedAt.Compare(a.DeletedAt) })
	return TrashResult{Data: out}
}

// ---------- small helpers ----------

// The zero value of types.Decimal already behaves as 0 (shopspring initialises a
// nil big.Int to zero on use), so map lookups for a missing key are safe to add.

func sortedCategoryTotals(m map[string]types.Decimal) []CategoryTotal {
	out := make([]CategoryTotal, 0, len(m))
	for cat, total := range m {
		out = append(out, CategoryTotal{Category: cat, Total: total})
	}
	slices.SortFunc(out, func(a, b CategoryTotal) int {
		return cmp.Or(b.Total.Cmp(a.Total), strings.Compare(a.Category, b.Category))
	})
	return out
}

func pad2(n int) string  { return fmt.Sprintf("%02d", n) }
func itoa4(n int) string { return fmt.Sprintf("%04d", n) }

// isUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
// Matched by SQLite's own message on purpose: it does not depend on a driver's
// error type (the file is also opened by the web engine's sqlite-wasm).
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
