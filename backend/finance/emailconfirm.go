package finance

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun"
)

// Purchase emails confirm themselves, with safeguards. The mail reader
// (backend/mailsync, desktop only) stages each email through StageEmail, which
// turns a plain purchase into an expense at once and leaves in the inbox, for
// the user, everything a person should look at. This relaxes "nothing becomes
// an expense until the user confirms it" for emails only — the user asked for
// it — and every expense made this way is undone by sending it to the trash
// (its item becomes reopenable).

// Reasons an email item stays in the inbox instead of confirming itself.
const (
	HoldCredit    = "abono"         // money back: income or a refund, the user decides
	HoldCurrency  = "moneda"        // another currency: needs its peso amount
	HoldCuotas    = "cuotas"        // the alert's cuota amount is not the bank's
	HoldTwin      = "duplicado"     // another email of the same purchase (store + bank)
	HoldAmbiguous = "varios gastos" // more than one expense entered by hand looks like it
	HoldCategory  = "categoria"     // no learned rule and no category the AI could name
	HoldReview    = "revisar"       // the user asked to review every email
)

// emailTwinDays is how far apart two emails of one purchase may be dated (the
// store's receipt and the bank's alert arrive the same day or the next).
const emailTwinDays = 1

// emailMergeDays is how far an expense entered by hand may be from the email's
// date to be the same purchase. Narrower than statements' mergeWindowDays: an
// alert is dated the day of the purchase.
const emailMergeDays = 3

// EmailStage reports what StageEmail did with one email's movements.
type EmailStage struct {
	Confirmed  int            `json:"confirmed"`  // became new expenses
	Merged     int            `json:"merged"`     // completed an expense entered by hand
	Held       map[string]int `json:"held"`       // left in the inbox, by reason
	Duplicates int            `json:"duplicates"` // already in the inbox
	Reconciled int            `json:"reconciled"` // a statement already had them
}

// EmailOptions are the per-email inputs of StageEmail.
type EmailOptions struct {
	// Categories holds, per movement of the batch, the category the AI chose
	// among the profile's ("" = none). A learned merchant rule wins over it.
	Categories []string
	// ReviewAll leaves every movement in the inbox (the user turned the
	// automatic confirmation off).
	ReviewAll bool
}

// CategoryNames lists the profile's live category names, for the AI to choose
// from. A package function: the mail reader is a separate service.
func CategoryNames(ctx context.Context, db bun.IDB, uid int64) ([]string, error) {
	var names []string
	if err := db.NewSelect().Model((*Category)(nil)).Column("name").Where("user_id = ?", uid).
		Order("name ASC").Scan(ctx, &names); err != nil {
		return nil, fmt.Errorf("listing categories: %w", err)
	}
	return names, nil
}

// liveCategoryNames maps each live category's lowercased name to the name as
// the user wrote it.
func liveCategoryNames(ctx context.Context, db bun.IDB, uid int64) (map[string]string, error) {
	names, err := CategoryNames(ctx, db, uid)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(names))
	for _, n := range names {
		out[strings.ToLower(strings.TrimSpace(n))] = n
	}
	return out, nil
}

// StageEmail stages one email's movements (StageCandidates) and, in the same
// transaction, confirms each new one that needs no review: merged into the one
// expense entered by hand that looks like it, or turned into a new expense.
// The rest stay pendiente, counted by reason in Held.
func StageEmail(ctx context.Context, db bun.IDB, uid int64, batch ImportBatch, opts EmailOptions) (EmailStage, error) {
	if batch.Source != ImportSourceEmail {
		return EmailStage{}, fmt.Errorf("StageEmail takes email batches, not %q", batch.Source)
	}
	items, aerr := validateBatch(uid, batch)
	if aerr != nil {
		return EmailStage{}, aerr
	}
	out := EmailStage{Held: map[string]int{}}
	err := db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		ids, fresh, sum, err := stageItemsFresh(ctx, tx, uid, items)
		if err != nil {
			return err
		}
		out.Duplicates, out.Reconciled = sum.Duplicates, sum.Reconciled
		ac, err := newAutoConfirmer(ctx, tx, uid)
		if err != nil {
			return err
		}
		for k, id := range ids {
			if !fresh[k] {
				continue
			}
			item := new(ImportItem)
			if err := tx.NewSelect().Model(item).Where("id = ? AND user_id = ?", id, uid).Scan(ctx); err != nil {
				return fmt.Errorf("loading staged item: %w", err)
			}
			if item.Status != ImportPendiente {
				continue // reconciled with a statement that already had it
			}
			suggested := ""
			if k < len(opts.Categories) {
				suggested = opts.Categories[k]
			}
			// Kept on the item, so a movement left in the inbox offers it when
			// the person confirms it by hand.
			if c, ok := ac.categories[strings.ToLower(strings.TrimSpace(suggested))]; ok {
				item.AICategory = c
				if _, err := tx.NewUpdate().Model(item).Column("ai_category").Where("id = ? AND user_id = ?", id, uid).Exec(ctx); err != nil {
					return fmt.Errorf("keeping the AI's category: %w", err)
				}
			}
			outcome, err := ac.confirm(ctx, item, suggested, opts.ReviewAll)
			if err != nil {
				return err
			}
			switch outcome {
			case "confirmed":
				out.Confirmed++
			case "merged":
				out.Merged++
			default:
				out.Held[outcome]++
			}
		}
		return nil
	})
	if err != nil {
		return EmailStage{}, err
	}
	return out, nil
}

// autoConfirmer holds what the policy reads once per email.
type autoConfirmer struct {
	tx         bun.Tx
	uid        int64
	rules      []MerchantRule
	merchants  map[string]string // lowercased merchant name → its category
	categories map[string]string // lowercased category name → as the user wrote it
	cards      map[string]Card   // last digits → the one live card holding them
}

func newAutoConfirmer(ctx context.Context, tx bun.Tx, uid int64) (*autoConfirmer, error) {
	ac := &autoConfirmer{tx: tx, uid: uid, merchants: map[string]string{}}
	if err := tx.NewSelect().Model(&ac.rules).Where("user_id = ?", uid).Order("pattern ASC", "id ASC").Scan(ctx); err != nil {
		return nil, fmt.Errorf("listing merchant rules: %w", err)
	}
	var mers []Merchant
	if err := tx.NewSelect().Model(&mers).Where("user_id = ? AND category <> ''", uid).Scan(ctx); err != nil {
		return nil, fmt.Errorf("listing merchant categories: %w", err)
	}
	for _, m := range mers {
		ac.merchants[strings.ToLower(m.Name)] = m.Category
	}
	var err error
	if ac.categories, err = liveCategoryNames(ctx, tx, uid); err != nil {
		return nil, err
	}
	var cards []Card
	if err := tx.NewSelect().Model(&cards).Where("user_id = ? AND last_digits <> ''", uid).Scan(ctx); err != nil {
		return nil, fmt.Errorf("listing cards: %w", err)
	}
	ac.cards = cardsByLastDigits(cards)
	return ac, nil
}

// confirm applies the policy to one pending email item and answers
// "confirmed", "merged" or the Hold reason it stays in the inbox for.
func (ac *autoConfirmer) confirm(ctx context.Context, item *ImportItem, suggested string, reviewAll bool) (string, error) {
	switch {
	case reviewAll:
		return HoldReview, nil
	case item.Kind != ImportKindExpense:
		return HoldCredit, nil
	case item.Currency != CurrencyCLP:
		return HoldCurrency, nil
	case item.InstallmentsTotal > 1:
		return HoldCuotas, nil
	}
	twin, err := ac.hasTwin(ctx, item)
	if err != nil || twin {
		return HoldTwin, err
	}
	var card *Card
	if c, ok := ac.cards[item.CardLastDigits]; ok && item.CardLastDigits != "" {
		card = &c
	}
	manual, err := ac.manualMatches(ctx, item, card)
	if err != nil {
		return "", err
	}
	switch len(manual) {
	case 0:
	case 1:
		ex := &manual[0]
		if ex.CardID == nil && card != nil {
			ex.CardID = &card.ID // the alert names the card the user left out
		}
		var cutoff cardCutoff
		if ex.CardID != nil {
			cuts, err := cutoffsFor(ctx, ac.tx, ac.uid, *ex.CardID)
			if err != nil {
				return "", err
			}
			cutoff = cuts[*ex.CardID]
		}
		return "merged", mergeIntoExpense(ctx, ac.tx, ac.uid, item, ex, cutoff)
	default:
		return HoldAmbiguous, nil
	}

	category, merchant := ac.categoryFor(item.Description, suggested)
	if category == "" {
		return HoldCategory, nil
	}
	var cardID *int64
	var cutoff cardCutoff
	if card != nil {
		cardID = &card.ID
		cuts, err := cutoffsFor(ctx, ac.tx, ac.uid, card.ID)
		if err != nil {
			return "", err
		}
		cutoff = cuts[card.ID]
	}
	ex, aerr := validateExpense(ac.uid, item.Date, item.Description, category, merchant, cardID, KindUnico, item.Amount.String(), 1)
	if aerr != nil {
		return "", aerr
	}
	return "confirmed", confirmIntoNewExpense(ctx, ac.tx, ac.uid, item, ex, cutoff)
}

// hasTwin reports another email from a different sender that moves the same or
// a near amount (nearAmount) within emailTwinDays: the store's receipt and the
// bank's or Mercado Pago's alert of one purchase. Both stay for the user
// (inboxmatch flags the later one).
func (ac *autoConfirmer) hasTwin(ctx context.Context, item *ImportItem) (bool, error) {
	var others []ImportItem
	err := ac.tx.NewSelect().Model(&others).Column("amount").
		Where("user_id = ? AND id <> ? AND source = ? AND issuer <> ? AND status <> ?",
			ac.uid, item.ID, ImportSourceEmail, item.Issuer, ImportDescartado).
		Where("kind = ? AND currency = ?", item.Kind, item.Currency).
		Where("ABS(julianday(date) - julianday(?)) <= ?", item.Date, emailTwinDays).
		Scan(ctx)
	if err != nil {
		return false, fmt.Errorf("finding email twins: %w", err)
	}
	return slices.ContainsFunc(others, func(o ImportItem) bool { return nearAmount(o.Amount, item.Amount) }), nil
}

// manualMatches lists the live expenses entered by hand (no bank movement
// yet) that look like the email's purchase: the same total or cuota, dated
// within emailMergeDays, on the email's card (or without one) when the card is
// known.
func (ac *autoConfirmer) manualMatches(ctx context.Context, item *ImportItem, card *Card) ([]Expense, error) {
	day, err := time.Parse(dateLayout, item.Date)
	if err != nil {
		return nil, fmt.Errorf("item date: %w", err)
	}
	var cands []Expense
	q := ac.tx.NewSelect().Model(&cands).
		Where("user_id = ?", ac.uid).
		Where("date >= ? AND date < ?",
			day.AddDate(0, 0, -emailMergeDays).Format(dateLayout),
			day.AddDate(0, 0, emailMergeDays+1).Format(dateLayout)).
		Where("id NOT IN (SELECT expense_id FROM import_items WHERE user_id = ? AND expense_id IS NOT NULL)", ac.uid).
		Where(`id NOT IN (SELECT i.expense_id FROM card_statement_lines AS l
			JOIN installments AS i ON i.id = l.installment_id WHERE l.user_id = ?)`, ac.uid).
		Order("id ASC")
	if card != nil {
		q = q.Where("(card_id = ? OR card_id IS NULL)", card.ID)
	}
	if err := q.Scan(ctx); err != nil {
		return nil, fmt.Errorf("finding manual expenses: %w", err)
	}
	out := cands[:0]
	for _, ex := range cands {
		if sameAmount(&ex, item.Amount.String(), "") {
			out = append(out, ex)
		}
	}
	return out, nil
}

// categoryFor is the category (and merchant) an email's purchase takes: a
// learned merchant rule first (its category, or its merchant's usual one),
// then the AI's choice when it names one of the profile's categories. "" when
// neither holds.
func (ac *autoConfirmer) categoryFor(description, suggested string) (category, merchant string) {
	if r, ok := ruleFor(ac.rules, description); ok {
		category, merchant = r.Category, r.Merchant
		if category == "" && merchant != "" {
			category = ac.merchants[strings.ToLower(merchant)]
		}
		if category != "" {
			return category, merchant
		}
	}
	if c, ok := ac.categories[strings.ToLower(strings.TrimSpace(suggested))]; ok {
		return c, merchant
	}
	return "", merchant
}
