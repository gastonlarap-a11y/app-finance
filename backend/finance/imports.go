package finance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/types"
)

const (
	dateLayout = "2006-01-02"

	// reconcileWindowDays: an alert email and its statement line may be dated a
	// day apart (purchase date vs posting date).
	reconcileWindowDays = 1
	// duplicateWindowDays: how far a manually entered expense may be from the
	// detected movement and still be offered as "probably the same purchase"
	// (the merge window: a date typed wrong by days is still found).
	duplicateWindowDays = mergeWindowDays
)

// sourceFamily groups sources that describe the same movement independently:
// an email alert and a statement line (PDF or CSV) are two sightings of one
// purchase, two lines of the same statement never are. Email items are legacy
// (the mail sync was removed in v0.10.0), but pending ones still reconcile
// with a statement imported now.
func sourceFamily(source string) string {
	if source == ImportSourceEmail {
		return "email"
	}
	return "pdf"
}

// ---------- staging ----------

// StageCandidates records a parser's batch in uid's import inbox, atomically:
// candidates already staged (same external key) are skipped, and a candidate
// matching a movement from the other source family (same amount, currency and
// compatible card within reconcileWindowDays) is stored as conciliado so the
// purchase is never reviewed twice. The bound StageImport (statements parsed
// in the frontend) calls it; it takes a bun.IDB so a caller can run it inside
// its own transaction.
func StageCandidates(ctx context.Context, db bun.IDB, uid int64, batch ImportBatch) (StageSummary, error) {
	items, aerr := validateBatch(uid, batch)
	if aerr != nil {
		return StageSummary{}, aerr
	}
	var sum StageSummary
	err := db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var err error
		_, sum, err = stageItems(ctx, tx, uid, items)
		return err
	})
	if err != nil {
		return StageSummary{}, err
	}
	return sum, nil
}

// stageItems inserts validated items inside the caller's transaction and
// returns, per item, the id of the inbox row that now represents it (the new
// row, or the existing one for a duplicate) — card statements link their lines
// to those rows.
func stageItems(ctx context.Context, tx bun.Tx, uid int64, items []ImportItem) ([]int64, StageSummary, error) {
	ids, _, sum, err := stageItemsFresh(ctx, tx, uid, items)
	return ids, sum, err
}

// stageItemsFresh is stageItems that also reports which items were inserted
// now (false for a duplicate of an earlier row).
func stageItemsFresh(ctx context.Context, tx bun.Tx, uid int64, items []ImportItem) ([]int64, []bool, StageSummary, error) {
	var sum StageSummary
	ids := make([]int64, len(items))
	fresh := make([]bool, len(items))
	for i := range items {
		item := &items[i]
		existing := new(ImportItem)
		err := tx.NewSelect().Model(existing).Column("id").
			Where("user_id = ? AND external_key = ?", uid, item.ExternalKey).Scan(ctx)
		if err == nil {
			ids[i] = existing.ID
			sum.Duplicates++
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, nil, sum, fmt.Errorf("checking import key: %w", err)
		}
		reconciled, err := reconcile(ctx, tx, uid, item)
		if err != nil {
			return nil, nil, sum, err
		}
		if _, err := tx.NewInsert().Model(item).Returning("*").Exec(ctx); err != nil {
			return nil, nil, sum, fmt.Errorf("inserting import item: %w", err)
		}
		ids[i], fresh[i] = item.ID, true
		if reconciled {
			sum.Reconciled++
		} else {
			sum.Added++
		}
	}
	return ids, fresh, sum, nil
}

// reconcile marks item conciliado when the inbox or a card statement already
// accounts for it: a card-bill payment in the cartola that a statement lists
// as a payment, or the other-family sighting of the same purchase.
func reconcile(ctx context.Context, tx bun.Tx, uid int64, item *ImportItem) (bool, error) {
	if item.Hint == HintCardPayment {
		line, err := matchPaymentLine(ctx, tx, uid, item)
		if err != nil || line == nil {
			return false, err
		}
		item.Status = ImportConciliado
		item.StatementLineID = &line.ID
		return true, nil
	}
	match, err := findReconcileMatch(ctx, tx, uid, item)
	if err != nil || match == nil {
		return false, err
	}
	item.Status = ImportConciliado
	item.MatchedItemID = &match.ID
	// A statement knows the installment count an alert may not carry.
	if item.InstallmentsTotal > 1 && match.InstallmentsTotal == 1 {
		if _, err := tx.NewUpdate().Model((*ImportItem)(nil)).
			Set("installments_total = ?", item.InstallmentsTotal).
			Where("id = ? AND user_id = ?", match.ID, uid).Exec(ctx); err != nil {
			return false, fmt.Errorf("updating matched installments: %w", err)
		}
	}
	if match.Status == ImportConfirmado && match.ExpenseID != nil && sourceFamily(item.Source) != "email" {
		if err := completeWithStatement(ctx, tx, uid, item, *match.ExpenseID); err != nil {
			return false, err
		}
	}
	return true, nil
}

// completeWithStatement gives the expense an email already became the facts of
// the statement or cartola line that reconciles with that email: the bank wins
// on date, amount, cuotas and billing month (applyBankFacts, paid cuotas never
// move), its descriptor goes to bank_description, and an expense without a card
// takes the statement's card. The user's words stay. An expense in the trash is
// left alone.
func completeWithStatement(ctx context.Context, tx bun.Tx, uid int64, item *ImportItem, expenseID int64) error {
	if item.Kind != ImportKindExpense {
		return nil
	}
	ex := new(Expense)
	err := tx.NewSelect().Model(ex).Where("id = ? AND user_id = ?", expenseID, uid).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("loading the email's expense: %w", err)
	}
	if ex.CardID == nil && item.CardLastDigits != "" {
		var cards []Card
		if err := tx.NewSelect().Model(&cards).Where("user_id = ? AND last_digits = ?", uid, item.CardLastDigits).Scan(ctx); err != nil {
			return fmt.Errorf("finding the statement's card: %w", err)
		}
		if len(cards) == 1 {
			ex.CardID = &cards[0].ID
		}
	}
	var cutoff cardCutoff
	if ex.CardID != nil {
		cuts, err := cutoffsFor(ctx, tx, uid, *ex.CardID)
		if err != nil {
			return err
		}
		cutoff = cuts[*ex.CardID]
	}
	return applyBankFacts(ctx, tx, uid, item, ex, cutoff)
}

// findReconcileMatch looks for the other-family sighting of item that nothing
// has been matched with yet; the closest date wins, then the oldest row.
func findReconcileMatch(ctx context.Context, db bun.IDB, uid int64, item *ImportItem) (*ImportItem, error) {
	match := new(ImportItem)
	q := db.NewSelect().Model(match).
		Where("user_id = ? AND status <> ? AND amount = ? AND currency = ?",
			uid, ImportConciliado, item.Amount.String(), item.Currency).
		Where("ABS(julianday(date) - julianday(?)) <= ?", item.Date, reconcileWindowDays).
		Where("(card_last_digits = ? OR card_last_digits = '' OR ? = '')", item.CardLastDigits, item.CardLastDigits).
		Where("id NOT IN (SELECT matched_item_id FROM import_items WHERE user_id = ? AND matched_item_id IS NOT NULL)", uid).
		OrderExpr("ABS(julianday(date) - julianday(?)) ASC, id ASC", item.Date).
		Limit(1)
	if sourceFamily(item.Source) == "email" {
		q = q.Where("source <> ?", ImportSourceEmail)
	} else {
		q = q.Where("source = ?", ImportSourceEmail)
	}
	err := q.Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("finding reconcile match: %w", err)
	}
	return match, nil
}

// validateBatch turns a batch into insertable items, rejecting it whole when
// any candidate is invalid (a parser bug must not half-import a statement).
// The external key is built from the candidate's stable fields plus its
// ordinal among identical candidates of the batch, so two equal purchases on
// the same day stay two items while re-importing the same file adds nothing.
func validateBatch(uid int64, batch ImportBatch) ([]ImportItem, *shared.AppError) {
	switch batch.Source {
	case ImportSourceEmail, ImportSourcePDFAccount, ImportSourcePDFCard, ImportSourceCSV:
	default:
		return nil, shared.NewError(shared.ErrValidation, "origen de importación inválido: "+batch.Source)
	}
	issuer := strings.ToLower(strings.TrimSpace(batch.Issuer))
	if issuer == "" {
		return nil, shared.NewError(shared.ErrValidation, "el emisor es obligatorio")
	}
	ordinals := map[string]int{}
	items := make([]ImportItem, 0, len(batch.Items))
	for i, c := range batch.Items {
		item, aerr := validateCandidate(c)
		if aerr != nil {
			return nil, shared.NewError(aerr.Code, fmt.Sprintf("movimiento %d: %s", i+1, aerr.Message))
		}
		item.UserID = uid
		item.Source = batch.Source
		item.Issuer = issuer
		item.Status = ImportPendiente
		base := strings.Join([]string{
			issuer, batch.Source, strings.TrimSpace(c.Account), item.Date, item.Amount.String(), item.Currency,
			item.CardLastDigits, normalizeKey(item.Description), strings.TrimSpace(c.Reference),
		}, "|")
		item.ExternalKey = base + "|" + strconv.Itoa(ordinals[base])
		ordinals[base]++
		items = append(items, item)
	}
	return items, nil
}

func validateCandidate(c ImportCandidate) (ImportItem, *shared.AppError) {
	desc := strings.TrimSpace(c.Description)
	if desc == "" {
		return ImportItem{}, shared.NewError(shared.ErrValidation, "la descripción es obligatoria")
	}
	date, err := time.Parse(dateLayout, strings.TrimSpace(c.Date))
	if err != nil {
		return ImportItem{}, shared.NewError(shared.ErrValidation, "fecha inválida (use YYYY-MM-DD): "+c.Date)
	}
	amt, aerr := parseAmount(c.Amount)
	if aerr != nil {
		return ImportItem{}, aerr
	}
	if amt.IsZero() {
		return ImportItem{}, shared.NewError(shared.ErrValidation, "el monto debe ser mayor a 0")
	}
	digits, aerr := validateLastDigits(c.CardLastDigits)
	if aerr != nil {
		return ImportItem{}, aerr
	}
	switch c.Hint {
	case HintNone, HintCardPayment, HintTransfer:
	default:
		return ImportItem{}, shared.NewError(shared.ErrValidation, "pista inválida: "+c.Hint)
	}
	currency := strings.ToUpper(strings.TrimSpace(c.Currency))
	if currency == "" {
		currency = "CLP"
	}
	kind := c.Kind
	switch kind {
	case "":
		kind = ImportKindExpense
	case ImportKindExpense, ImportKindCredit:
	default:
		return ImportItem{}, shared.NewError(shared.ErrValidation, "tipo de movimiento inválido: "+c.Kind)
	}
	total := max(c.InstallmentsTotal, 1)
	number := max(c.InstallmentNumber, 1)
	if number > total {
		return ImportItem{}, shared.NewError(shared.ErrValidation, fmt.Sprintf("cuota %d de %d inválida", number, total))
	}
	cuota := ""
	if strings.TrimSpace(c.InstallmentAmount) != "" {
		v, aerr := parseAmount(c.InstallmentAmount)
		if aerr != nil {
			return ImportItem{}, aerr
		}
		cuota = v.String()
	}
	if c.FirstPeriod != "" && !validPeriod(c.FirstPeriod) {
		return ImportItem{}, shared.NewError(shared.ErrValidation, "período de la primera cuota inválido: "+c.FirstPeriod)
	}
	return ImportItem{
		Date:              date.Format(dateLayout),
		Description:       desc,
		Amount:            amt,
		Currency:          currency,
		CardLastDigits:    digits,
		InstallmentsTotal: total,
		Hint:              c.Hint,
		Reference:         strings.TrimSpace(c.Reference),
		Kind:              kind,
		InstallmentNumber: number,
		InstallmentAmount: cuota,
		FirstPeriod:       c.FirstPeriod,
	}, nil
}

// StageImport stages a batch the frontend parsed from a bank statement.
func (s *FinanceService) StageImport(ctx context.Context, batch ImportBatch) StageResult {
	sum, err := StageCandidates(ctx, s.db, s.uid(), batch)
	if err != nil {
		return StageResult{Error: appErr(err)}
	}
	return StageResult{Data: &sum}
}

// ---------- review ----------

func validImportStatus(status string) bool {
	switch status {
	case ImportPendiente, ImportConfirmado, ImportDescartado, ImportConciliado:
		return true
	}
	return false
}

// ListImportItems returns the inbox items in `status`, newest first, each with
// the suggestions the review screen needs (see ImportItemView).
func (s *FinanceService) ListImportItems(ctx context.Context, status string) ImportItemsResult {
	if !validImportStatus(status) {
		return ImportItemsResult{Error: shared.NewError(shared.ErrValidation, "estado inválido: "+status)}
	}
	out, err := s.listImportItems(ctx, s.uid(), status)
	if err != nil {
		return ImportItemsResult{Error: internalErr(err)}
	}
	return ImportItemsResult{Data: out}
}

func (s *FinanceService) listImportItems(ctx context.Context, uid int64, status string) ([]ImportItemView, error) {
	var items []ImportItem
	if err := s.db.NewSelect().Model(&items).Where("user_id = ? AND status = ?", uid, status).
		Order("date DESC", "id DESC").Scan(ctx); err != nil {
		return nil, fmt.Errorf("listing import items: %w", err)
	}
	cards, err := s.listCards(ctx, uid)
	if err != nil {
		return nil, fmt.Errorf("listing cards: %w", err)
	}
	cardByDigits := cardsByLastDigits(cards)
	cutoffs, err := cutoffsFor(ctx, s.db, uid)
	if err != nil {
		return nil, err
	}
	rules, err := s.listMerchantRules(ctx, uid)
	if err != nil {
		return nil, err
	}
	usualCategory, err := s.merchantCategories(ctx, uid)
	if err != nil {
		return nil, err
	}
	liveCategories, err := liveCategoryNames(ctx, s.db, uid)
	if err != nil {
		return nil, err
	}
	fx, err := latestFxRate(ctx, s.db, uid)
	if err != nil {
		return nil, err
	}
	var fixed fixedIndex
	var transfers transferIndex
	var sightings itemSightings
	if status == ImportPendiente {
		if fixed, err = s.loadFixedIndex(ctx, uid); err != nil {
			return nil, err
		}
		if transfers, err = s.loadTransferIndex(ctx, uid, items); err != nil {
			return nil, err
		}
		if sightings, err = s.sightingsNear(ctx, uid, items); err != nil {
			return nil, err
		}
	}
	reopenable := map[int64]bool{}
	if status == ImportConfirmado {
		if reopenable, err = reopenableItems(ctx, s.db, uid); err != nil {
			return nil, err
		}
	}
	dups, err := s.duplicateCandidates(ctx, uid, items)
	if err != nil {
		return nil, err
	}
	refundable, err := s.refundCandidates(ctx, uid, items)
	if err != nil {
		return nil, err
	}
	matchedByID, err := s.matchedItems(ctx, uid, items)
	if err != nil {
		return nil, err
	}

	out := make([]ImportItemView, 0, len(items))
	for _, it := range items {
		v := ImportItemView{ImportItem: it, SuggestedPattern: suggestPattern(it.Description), Reopenable: reopenable[it.ID]}
		var cutoff cardCutoff
		if c, ok := cardByDigits[it.CardLastDigits]; ok {
			v.CardID, v.CardName, cutoff = &c.ID, c.Name, cutoffs[c.ID]
		}
		if r, ok := ruleFor(rules, it.Description); ok {
			v.RulePattern, v.SuggestedMerchant, v.SuggestedCategory = r.Pattern, r.Merchant, r.Category
			if v.SuggestedCategory == "" {
				v.SuggestedCategory = usualCategory[strings.ToLower(r.Merchant)]
			}
		}
		if v.SuggestedCategory == "" && it.AICategory != "" {
			// The AI's pick for an email, while that category still exists.
			v.SuggestedCategory = liveCategories[strings.ToLower(strings.TrimSpace(it.AICategory))]
		}
		v.SuggestedAmountClp = suggestClp(it, fx)
		if it.Status == ImportPendiente && it.Kind == ImportKindExpense {
			period := billingPeriodOf(it, cutoff)
			if fe, ok := fixed.suggest(it, period, v.CardID, clpAmountOf(it, v.SuggestedAmountClp)); ok {
				v.SuggestedFixedID, v.SuggestedFixedDescription, v.SuggestedFixedPeriod = &fe.ID, fe.Description, period
			}
		}
		if duplicateReviewable(it) {
			if dup := dups.find(it, v.CardID); dup != nil {
				v.DuplicateExpenseID, v.DuplicateDescription = &dup.ID, dup.Description
				v.DuplicateDate = dup.Date.UTC().Format(dateLayout)
			}
		}
		if refundReviewable(it) {
			if ex := refundable.refundOf(it, v.CardID); ex != nil {
				v.SuggestedRefundExpenseID, v.SuggestedRefundDescription = &ex.ID, ex.Description
			}
		}
		if it.MatchedItemID != nil {
			matched := matchedByID[*it.MatchedItemID]
			v.MatchedSource, v.MatchedDate = matched.Source, matched.Date
		}
		if t, period, ok := transfers.suggest(it); ok {
			v.SuggestedTransferID, v.SuggestedTransferDescription, v.SuggestedTransferPeriod = &t.ID, transfers.label(t), period
		}
		if o := sightings.find(it); o != nil {
			v.DuplicateItemID, v.DuplicateItemSource, v.DuplicateItemStatus, v.DuplicateItemDescription = &o.ID, o.Source, o.Status, o.Description
		}
		out = append(out, v)
	}
	return out, nil
}

// clpAmountOf is the item's amount in pesos: its own for a CLP item, the
// suggested conversion for a USD one, zero when neither is known.
func clpAmountOf(it ImportItem, suggestedClp string) types.Decimal {
	if it.Currency == "CLP" {
		return it.Amount
	}
	if v, err := types.New(suggestedClp); err == nil {
		return v
	}
	return types.Zero()
}

// suggestClp converts a USD item at the given CLP-per-USD rate, rounded to
// whole pesos; "" for CLP items or without a known rate.
func suggestClp(it ImportItem, fx string) string {
	if it.Currency != "USD" || fx == "" {
		return ""
	}
	rate, err := types.New(fx)
	if err != nil {
		return ""
	}
	return it.Amount.Decimal.Mul(rate.Decimal).Round(0).String()
}

// cardsByLastDigits maps last digits to the one live card that has them;
// digits shared by several cards are ambiguous and resolve to none.
func cardsByLastDigits(cards []Card) map[string]Card {
	out := map[string]Card{}
	seen := map[string]int{}
	for _, c := range cards {
		if c.LastDigits == "" {
			continue
		}
		seen[c.LastDigits]++
		out[c.LastDigits] = c
	}
	for digits, n := range seen {
		if n > 1 {
			delete(out, digits)
		}
	}
	return out
}

// duplicateReviewable reports whether an item gets a "did you already enter
// it?" suggestion: a pending CLP charge.
func duplicateReviewable(it ImportItem) bool {
	return it.Status == ImportPendiente && it.Kind != ImportKindCredit && it.Currency == "CLP"
}

// expenseCandidates are the live, not-yet-linked expenses dated near any of
// the listed items, loaded once for the whole inbox instead of per item.
type expenseCandidates []Expense

// duplicateCandidates loads the expenses find may suggest for `items`: one
// query over the date span of every reviewable item (±duplicateWindowDays). The
// date column holds "YYYY-MM-DD…" in both the bun and the web engine formats,
// so a plain string range selects it and can use an index.
func (s *FinanceService) duplicateCandidates(ctx context.Context, uid int64, items []ImportItem) (expenseCandidates, error) {
	var from, to time.Time
	for _, it := range items {
		if !duplicateReviewable(it) {
			continue
		}
		d, err := time.Parse(dateLayout, it.Date)
		if err != nil {
			continue
		}
		if from.IsZero() || d.Before(from) {
			from = d
		}
		if to.IsZero() || d.After(to) {
			to = d
		}
	}
	if from.IsZero() {
		return nil, nil
	}
	var cands []Expense
	err := s.db.NewSelect().Model(&cands).
		Where("user_id = ?", uid).
		Where("date >= ? AND date < ?",
			from.AddDate(0, 0, -duplicateWindowDays).Format(dateLayout),
			to.AddDate(0, 0, duplicateWindowDays+1).Format(dateLayout)).
		Where("id NOT IN (SELECT expense_id FROM import_items WHERE user_id = ? AND expense_id IS NOT NULL)", uid).
		Order("id ASC").Scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("finding duplicate expenses: %w", err)
	}
	return cands, nil
}

// find returns the expense that looks like the same purchase as it: dated
// within duplicateWindowDays, its cuota or its total equal to the amount and,
// when the item's card is known, on that card. The closest date wins, then
// the oldest expense.
func (c expenseCandidates) find(it ImportItem, cardID *int64) *Expense {
	day, err := time.Parse(dateLayout, it.Date)
	if err != nil {
		return nil
	}
	var best *Expense
	bestGap := 0
	for i := range c {
		ex := &c[i]
		if cardID != nil && (ex.CardID == nil || *ex.CardID != *cardID) {
			continue
		}
		gap := int(math.Abs(dateOnly(ex.Date).Sub(day).Hours() / 24))
		if gap > duplicateWindowDays {
			continue
		}
		if ex.InstallmentAmount.Cmp(it.Amount) != 0 && ex.InstallmentAmount.MulInt(int64(ex.InstallmentsTotal)).Cmp(it.Amount) != 0 {
			continue
		}
		if best == nil || gap < bestGap { // c is ordered by id: ties keep the oldest
			best, bestGap = ex, gap
		}
	}
	return best
}

// dateOnly is t's calendar date as stored (UTC), at midnight.
func dateOnly(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// matchedItems loads, in one query, the items the listed ones were reconciled with.
func (s *FinanceService) matchedItems(ctx context.Context, uid int64, items []ImportItem) (map[int64]ImportItem, error) {
	var ids []int64
	for _, it := range items {
		if it.MatchedItemID != nil {
			ids = append(ids, *it.MatchedItemID)
		}
	}
	out := map[int64]ImportItem{}
	if len(ids) == 0 {
		return out, nil
	}
	var matched []ImportItem
	if err := s.db.NewSelect().Model(&matched).Where("user_id = ? AND id IN (?)", uid, bun.List(ids)).Scan(ctx); err != nil {
		return nil, fmt.Errorf("loading matched items: %w", err)
	}
	for _, m := range matched {
		out[m.ID] = m
	}
	return out, nil
}

// loadPendingItem returns uid's item `id` when it is still pendiente: NotFound
// when it does not exist for uid, Conflict when it was already processed.
func loadPendingItem(ctx context.Context, db bun.IDB, uid, id int64) (*ImportItem, error) {
	item := new(ImportItem)
	err := db.NewSelect().Model(item).Where("id = ? AND user_id = ?", id, uid).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, shared.NewError(shared.ErrNotFound, "movimiento no encontrado")
	}
	if err != nil {
		return nil, fmt.Errorf("loading import item: %w", err)
	}
	if item.Status != ImportPendiente {
		return nil, shared.NewError(shared.ErrConflict, "el movimiento ya fue procesado")
	}
	return item, nil
}

// requireKind fails unless the item is of the kind the action handles: a bank
// credit is income, never an expense (and a charge is never income). The kind
// is fixed when the item is staged, so the amount's sign never has to decide.
func requireKind(item *ImportItem, kind string) error {
	if item.Kind == kind {
		return nil
	}
	if item.Kind == ImportKindCredit {
		return shared.NewError(shared.ErrValidation, "es un abono del banco: regístralo como ingreso")
	}
	return shared.NewError(shared.ErrValidation, "es un cargo del banco: regístralo como gasto")
}

// requirePesos guards the amount entered for an item billed in another
// currency: it must be a peso amount (CLP has no minor unit, ISO 4217) and not
// the foreign figure copied as is — US$119 saved as $119 would silently
// understate the month.
func requirePesos(item *ImportItem, amount types.Decimal) error {
	if item.Currency == "CLP" {
		return nil
	}
	if !amount.Decimal.IsInteger() {
		return shared.NewError(shared.ErrValidation, "ingresa el monto en pesos, sin decimales")
	}
	if amount.Cmp(item.Amount) == 0 {
		return shared.NewError(shared.ErrValidation,
			fmt.Sprintf("el monto es el mismo que en %s: ingrésalo convertido a pesos", item.Currency))
	}
	return nil
}

// ConfirmImportItem turns a pending item into an expense (with the values the
// user reviewed) in one transaction. A non-empty rulePattern also saves the
// merchant/category rule for descriptors starting with it.
func (s *FinanceService) ConfirmImportItem(
	ctx context.Context, id int64, dateStr, description, category, merchant string,
	cardID *int64, kind, installmentAmount string, installmentsTotal int, rulePattern string,
) ExpenseResult {
	uid := s.uid()
	ex, aerr := validateExpense(uid, dateStr, description, category, merchant, cardID, kind, installmentAmount, installmentsTotal)
	if aerr != nil {
		return ExpenseResult{Error: aerr}
	}
	pattern, aerr := validateRulePattern(rulePattern)
	if aerr != nil {
		return ExpenseResult{Error: aerr}
	}
	cutoff, aerr := s.cutoffFor(ctx, uid, cardID, false)
	if aerr != nil {
		return ExpenseResult{Error: aerr}
	}
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		item, err := loadPendingItem(ctx, tx, uid, id)
		if err != nil {
			return err
		}
		if err := requireKind(item, ImportKindExpense); err != nil {
			return err
		}
		if err := requirePesos(item, ex.InstallmentAmount); err != nil {
			return err
		}
		if err := confirmIntoNewExpense(ctx, tx, uid, item, ex, cutoff); err != nil {
			return err
		}
		if pattern == "" {
			return nil
		}
		return saveMerchantRule(ctx, tx, &MerchantRule{UserID: uid, Pattern: pattern, Merchant: ex.Merchant, Category: ex.Category})
	})
	if err != nil {
		return ExpenseResult{Error: appErr(err)}
	}
	return ExpenseResult{Data: ex}
}

// confirmIntoNewExpense inserts ex (already validated, on the card whose
// cutoff is given) as the expense of a pending item and confirms the item.
// Shared by ConfirmImportItem and the mail reader's auto-confirmation.
func confirmIntoNewExpense(ctx context.Context, tx bun.Tx, uid int64, item *ImportItem, ex *Expense, cutoff cardCutoff) error {
	if _, err := tx.NewInsert().Model(ex).Returning("*").Exec(ctx); err != nil {
		return fmt.Errorf("inserting expense: %w", err)
	}
	// A card statement places the purchase exactly: cuota n/N started n-1
	// months before it (and the earlier cuotas are paid), and a one-payment
	// purchase or fee is billed in the statement's month.
	first, paid := "", 0
	if item.FirstPeriod != "" && ex.InstallmentsTotal == item.InstallmentsTotal {
		first, paid = item.FirstPeriod, item.InstallmentNumber-1
	}
	if err := generateInstallmentsFrom(ctx, tx, ex, cutoff, first, paid); err != nil {
		return fmt.Errorf("generating installments: %w", err)
	}
	if bankRounded(item, ex) {
		if err := settleLastCuota(ctx, tx, uid, ex.ID, item.Amount); err != nil {
			return err
		}
	}
	if err := recordItemCurrency(ctx, tx, uid, item, ex); err != nil {
		return fmt.Errorf("recording the original currency: %w", err)
	}
	if _, err := tx.NewUpdate().Model((*ImportItem)(nil)).
		Set("status = ?", ImportConfirmado).Set("expense_id = ?", ex.ID).
		Where("id = ? AND user_id = ?", item.ID, uid).Exec(ctx); err != nil {
		return fmt.Errorf("confirming import item: %w", err)
	}
	return nil
}

// LinkImportItem merges a pending item into an expense the user had already
// entered by hand, instead of creating a duplicate: the expense takes the
// bank's date, amount and billing month and keeps the user's words (see
// merge.go). An expense is one purchase: it takes the sighting of one item only.
func (s *FinanceService) LinkImportItem(ctx context.Context, id, expenseID int64) OpResult {
	uid := s.uid()
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		item, err := loadPendingItem(ctx, tx, uid, id)
		if err != nil {
			return err
		}
		if err := requireKind(item, ImportKindExpense); err != nil {
			return err
		}
		ex := new(Expense)
		err = tx.NewSelect().Model(ex).Where("id = ? AND user_id = ?", expenseID, uid).Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return shared.NewError(shared.ErrNotFound, "gasto no encontrado")
		}
		if err != nil {
			return fmt.Errorf("checking expense: %w", err)
		}
		taken, err := tx.NewSelect().Model((*ImportItem)(nil)).
			Where("user_id = ? AND expense_id = ? AND id <> ?", uid, expenseID, id).Exists(ctx)
		if err != nil {
			return fmt.Errorf("checking expense links: %w", err)
		}
		if taken {
			return shared.NewError(shared.ErrConflict, "ese gasto ya está enlazado a otro movimiento del banco")
		}
		var cutoff cardCutoff
		if ex.CardID != nil {
			cuts, err := cutoffsFor(ctx, tx, uid, *ex.CardID)
			if err != nil {
				return err
			}
			cutoff = cuts[*ex.CardID]
		}
		return mergeIntoExpense(ctx, tx, uid, item, ex, cutoff)
	})
	if err != nil {
		return OpResult{Error: appErr(err)}
	}
	return OpResult{}
}

// DiscardImportItem drops a pending item from review (a card bill payment, a
// transfer between own accounts…). RestoreImportItem brings it back.
func (s *FinanceService) DiscardImportItem(ctx context.Context, id int64) OpResult {
	return s.moveImportItem(ctx, id, ImportPendiente, ImportDescartado)
}

// RestoreImportItem returns an item to the pending list: a discarded one, or
// a confirmed one whose expense, income or fixed expense went to the trash
// (or is gone) — otherwise that bank movement could never be reviewed again.
// Reopening forgets the link; a fixed month it marked paid stays as it is.
func (s *FinanceService) RestoreImportItem(ctx context.Context, id int64) OpResult {
	uid := s.uid()
	item := new(ImportItem)
	err := s.db.NewSelect().Model(item).Where("id = ? AND user_id = ?", id, uid).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return OpResult{Error: shared.NewError(shared.ErrNotFound, "movimiento no encontrado")}
	}
	if err != nil {
		return OpResult{Error: internalErr(err)}
	}
	if item.Status != ImportConfirmado {
		return s.moveImportItem(ctx, id, ImportDescartado, ImportPendiente)
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		open, err := reopenableItems(ctx, tx, uid)
		if err != nil {
			return err
		}
		if !open[id] {
			return shared.NewError(shared.ErrConflict,
				"el movimiento sigue registrado: elimina primero el gasto o ingreso que creó")
		}
		_, err = tx.NewUpdate().Model((*ImportItem)(nil)).
			Set("status = ?", ImportPendiente).
			Set("expense_id = NULL").Set("income_id = NULL").Set("fixed_expense_id = NULL").Set("fixed_period = ''").
			Set("refund_id = NULL").Set("transfer_id = NULL").Set("transfer_period = ''").
			Where("id = ? AND user_id = ? AND status = ?", id, uid, ImportConfirmado).Exec(ctx)
		return err
	})
	if err != nil {
		return OpResult{Error: appErr(err)}
	}
	return OpResult{}
}

// reopenableItems returns the ids of uid's confirmed items that no longer
// point at anything live: every target they had (expense, income, fixed
// expense, refund — or the expense of that refund —, transfer) is in the
// trash or gone.
func reopenableItems(ctx context.Context, db bun.IDB, uid int64) (map[int64]bool, error) {
	var ids []int64
	err := db.NewRaw(`
		SELECT ii.id FROM import_items AS ii
		LEFT JOIN expenses AS e ON e.id = ii.expense_id
		LEFT JOIN incomes AS inc ON inc.id = ii.income_id
		LEFT JOIN fixed_expenses AS f ON f.id = ii.fixed_expense_id
		LEFT JOIN refunds AS rf ON rf.id = ii.refund_id
		LEFT JOIN expenses AS rfe ON rfe.id = rf.expense_id
		WHERE ii.user_id = ? AND ii.status = ?
		  AND (e.id IS NULL OR e.deleted_at IS NOT NULL)
		  AND (inc.id IS NULL OR inc.deleted_at IS NOT NULL)
		  AND (f.id IS NULL OR f.deleted_at IS NOT NULL)
		  AND (rf.id IS NULL OR rfe.deleted_at IS NOT NULL)
		  AND ii.transfer_id IS NULL`, uid, ImportConfirmado).Scan(ctx, &ids)
	if err != nil {
		return nil, fmt.Errorf("finding reopenable items: %w", err)
	}
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

func (s *FinanceService) moveImportItem(ctx context.Context, id int64, from, to string) OpResult {
	uid := s.uid()
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		item := new(ImportItem)
		err := tx.NewSelect().Model(item).Where("id = ? AND user_id = ?", id, uid).Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return shared.NewError(shared.ErrNotFound, "movimiento no encontrado")
		}
		if err != nil {
			return fmt.Errorf("loading import item: %w", err)
		}
		if item.Status != from {
			return shared.NewError(shared.ErrConflict, "el movimiento no está "+from)
		}
		_, err = tx.NewUpdate().Model((*ImportItem)(nil)).Set("status = ?", to).
			Where("id = ? AND user_id = ?", id, uid).Exec(ctx)
		return err
	})
	if err != nil {
		return OpResult{Error: appErr(err)}
	}
	return OpResult{}
}

// ---------- merchant rules ----------

// validateRulePattern normalizes a rule pattern the same way descriptors are
// normalized; "" means "do not learn a rule".
func validateRulePattern(pattern string) (string, *shared.AppError) {
	if strings.TrimSpace(pattern) == "" {
		return "", nil
	}
	norm := normalizeDescriptor(pattern)
	if norm == "" {
		return "", shared.NewError(shared.ErrValidation, "el patrón de la regla no tiene palabras válidas")
	}
	return norm, nil
}

// saveMerchantRule creates the rule or, when the pattern already exists,
// replaces its merchant and category with the latest choice.
func saveMerchantRule(ctx context.Context, db bun.IDB, rule *MerchantRule) error {
	_, err := db.NewInsert().Model(rule).
		On("CONFLICT (user_id, pattern) DO UPDATE").
		Set("merchant = EXCLUDED.merchant").Set("category = EXCLUDED.category").Exec(ctx)
	if err != nil {
		return fmt.Errorf("saving merchant rule: %w", err)
	}
	return nil
}

func (s *FinanceService) ListMerchantRules(ctx context.Context) ([]MerchantRule, error) {
	return s.listMerchantRules(ctx, s.uid())
}

func (s *FinanceService) listMerchantRules(ctx context.Context, uid int64) ([]MerchantRule, error) {
	rules := []MerchantRule{}
	if err := s.db.NewSelect().Model(&rules).Where("user_id = ?", uid).Order("pattern ASC", "id ASC").Scan(ctx); err != nil {
		return nil, fmt.Errorf("listing merchant rules: %w", err)
	}
	return rules, nil
}

// merchantCategories maps each live merchant (lowercased name) to its usual
// category, for rules that name a merchant but no category.
func (s *FinanceService) merchantCategories(ctx context.Context, uid int64) (map[string]string, error) {
	var mers []Merchant
	if err := s.db.NewSelect().Model(&mers).Where("user_id = ? AND category <> ''", uid).Scan(ctx); err != nil {
		return nil, fmt.Errorf("listing merchant categories: %w", err)
	}
	out := make(map[string]string, len(mers))
	for _, m := range mers {
		out[strings.ToLower(m.Name)] = m.Category
	}
	return out, nil
}

// DeleteMerchantRule forgets a learned rule for good (it is re-learned by
// confirming a movement with a pattern again).
func (s *FinanceService) DeleteMerchantRule(ctx context.Context, id int64) OpResult {
	res, err := s.db.NewDelete().Model((*MerchantRule)(nil)).Where("id = ? AND user_id = ?", id, s.uid()).Exec(ctx)
	return OpResult{Error: requireOne(res, err, "regla no encontrada")}
}

// StagedEmailRefs reports which of refs already have an email item in uid's inbox (any status).
// The mail reader asks before sending an email to the AI: an email read again (a resync, a sync
// interrupted between staging and saving its watermark) is skipped, not re-read — the AI's
// wording may differ the second time, and with it the item's key. A package function: the mail
// reader is a separate service.
func StagedEmailRefs(ctx context.Context, db bun.IDB, uid int64, refs []string) (map[string]bool, error) {
	seen := make(map[string]bool, len(refs))
	if len(refs) == 0 {
		return seen, nil
	}
	var found []string
	err := db.NewSelect().Model((*ImportItem)(nil)).Column("reference").Distinct().
		Where("user_id = ? AND source = ? AND reference IN (?)", uid, ImportSourceEmail, bun.List(refs)).
		Scan(ctx, &found)
	if err != nil {
		return nil, fmt.Errorf("checking staged emails: %w", err)
	}
	for _, r := range found {
		seen[r] = true
	}
	return seen, nil
}
