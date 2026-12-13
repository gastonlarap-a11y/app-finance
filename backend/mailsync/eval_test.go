package mailsync

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/uptrace/bun"

	"github.com/gastonlarap-a11y/app-finance/backend/finance"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/ai"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/config"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/db"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/prefs"
	"github.com/gastonlarap-a11y/app-finance/backend/users"
)

// TestLiveEval compares the AI engines on the person's own purchase emails, with their own hints
// for the AI (Account.Notes), on this computer
// only: the truth is what they confirmed in the import inbox (the expense each email became,
// after their corrections), the emails are fetched again from their mailbox, and every ready
// engine reads them. Nothing is written — not to the database, the mailbox nor the repository;
// the report is the test log (aggregate numbers only unless APP_FINANCE_AI_EVAL_SHOW=1).
//
//	APP_FINANCE_AI_EVAL=1 go test -run TestLiveEval -v -timeout 30m ./backend/mailsync
//
// APP_FINANCE_AI_EVAL_LIMIT caps the emails (default 20); APP_FINANCE_AI_EVAL_USER picks the
// profile (default: the active one); APP_FINANCE_AI_EVAL_ENGINES lists the engines to run
// (comma-separated ids such as "ollama", default: every ready one); APP_FINANCE_AI_EVAL_MODEL
// names the model, for one engine at a time (default: each engine's own).
func TestLiveEval(t *testing.T) {
	if os.Getenv("APP_FINANCE_AI_EVAL") == "" {
		t.Skip("opt-in: set APP_FINANCE_AI_EVAL=1 (reads your real mailbox and database, read-only)")
	}
	t.Setenv("HOME", realHome) // the CLIs' sign-in, the app's data folder
	ctx := t.Context()

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	appName := cfg.DisplayName
	p := prefs.Load(appName)
	if p.DBFolder != "" {
		cfg.DataDir = p.DBFolder
	}
	bdb, err := db.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatalf("opening the database: %v", err)
	}
	t.Cleanup(func() { _ = bdb.Close() })

	uid := cmp.Or(envInt("APP_FINANCE_AI_EVAL_USER"), p.ActiveUserID, 1)
	store := NewStore(filepath.Join(prefs.Dir(appName), "mail"))
	acc, err := store.Load(uid)
	if err != nil || acc == nil {
		t.Fatalf("profile %d has no mailbox set up (Configuración › Correo e IA): %v", uid, err)
	}

	truth, err := evalTruth(ctx, bdb, uid, int(cmp.Or(envInt("APP_FINANCE_AI_EVAL_LIMIT"), 20)))
	if err != nil {
		t.Fatal(err)
	}
	if len(truth) == 0 {
		t.Skip("no confirmed purchase emails yet: read the mailbox with «revisar todo» on and confirm what is right in Importar")
	}
	categories, err := finance.CategoryNames(ctx, bdb, uid)
	if err != nil {
		t.Fatal(err)
	}

	session := users.NewSession()
	session.SetActive(uid)
	reg := ai.NewRegistry()
	svc := NewService(bdb, session, store, reg, nil)
	msgs, refs := fetchByRef(ctx, t, svc, acc, truth)
	t.Logf("%d confirmed purchase emails found in the mailbox (of %d asked)", len(msgs), len(truth))

	show := os.Getenv("APP_FINANCE_AI_EVAL_SHOW") != ""
	model := os.Getenv("APP_FINANCE_AI_EVAL_MODEL")
	only := strings.FieldsFunc(os.Getenv("APP_FINANCE_AI_EVAL_ENGINES"), func(r rune) bool { return r == ',' || r == ' ' })
	for _, st := range reg.Statuses(ctx) {
		if len(only) > 0 && !slices.Contains(only, string(st.ID)) {
			continue
		}
		if st.State != ai.StateReady {
			t.Logf("%-8s not ready (%s)", st.ID, st.State)
			continue
		}
		var score evalScore
		start := time.Now()
		for i := 0; i < len(msgs); i += readBatch {
			j := min(i+readBatch, len(msgs))
			res, _, err := readWithAI(ctx, reg, ai.Choice{Engine: st.ID}, model, msgs[i:j], refs[i:j], categories, acc.Notes)
			if err != nil {
				score.failed += j - i
				t.Logf("%-8s batch %d failed: %v", st.ID, i/readBatch, err)
				continue
			}
			for k, r := range res {
				score.add(truth[refs[i+k]], r, show, t, st.ID)
			}
		}
		perEmail := time.Since(start) / time.Duration(max(len(msgs), 1))
		t.Logf("%-8s %s purchase %d/%d · amount %d · date %d · category %d/%d · failed %d · %.1fs per email",
			st.ID, model, score.purchase, len(msgs), score.amount, score.date, score.category, score.categorized, score.failed, perEmail.Seconds())
	}
}

type evalTruthRow struct {
	date     time.Time
	amount   string // the expense's total in pesos
	category string
}

// evalTruth: the latest confirmed email items of the profile, each with the expense it became.
func evalTruth(ctx context.Context, bdb *bun.DB, uid int64, limit int) (map[string]evalTruthRow, error) {
	var rows []struct {
		Reference string    `bun:"reference"`
		Date      time.Time `bun:"date"`
		Amount    string    `bun:"amount"`
		Total     int       `bun:"installments_total"`
		Category  string    `bun:"category"`
	}
	err := bdb.NewRaw(`SELECT ii.reference, ex.date, ex.installment_amount AS amount, ex.installments_total, ex.category
		FROM import_items AS ii JOIN expenses AS ex ON ex.id = ii.expense_id AND ex.user_id = ii.user_id
		WHERE ii.user_id = ? AND ii.source = ? AND ii.status = ? AND ex.deleted_at IS NULL AND ex.installments_total = 1
		ORDER BY ii.id DESC LIMIT ?`, uid, finance.ImportSourceEmail, finance.ImportConfirmado, limit).Scan(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("loading confirmed email items: %w", err)
	}
	out := map[string]evalTruthRow{}
	for _, r := range rows {
		out[r.Reference] = evalTruthRow{date: r.Date.UTC(), amount: r.Amount, category: r.Category}
	}
	return out, nil
}

// fetchByRef fetches each reference's email again: by Message-ID, or by UID for the
// "imap:<uidvalidity>:<uid>" references of emails without one.
func fetchByRef(ctx context.Context, t *testing.T, svc *Service, acc *Account, truth map[string]evalTruthRow) ([]Message, []string) {
	t.Helper()
	sess, err := svc.open(ctx, acc)
	if err != nil {
		t.Fatalf("opening the mailbox: %v", err)
	}
	defer sess.close()
	var msgs []Message
	var refs []string
	for _, ref := range slices.Sorted(func(yield func(string) bool) {
		for r := range truth {
			if !yield(r) {
				return
			}
		}
	}) {
		var uids []imap.UID
		if rest, ok := strings.CutPrefix(ref, "imap:"); ok {
			if v, u, ok := strings.Cut(rest, ":"); ok && v == strconv.FormatUint(uint64(sess.folder.UIDValidity), 10) {
				if n, err := strconv.ParseUint(u, 10, 32); err == nil {
					uids = []imap.UID{imap.UID(n)}
				}
			}
		} else {
			found, err := sess.client.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: ref}}}, nil).Wait()
			if err != nil {
				t.Fatalf("searching the mailbox: %v", err)
			}
			uids = found.AllUIDs()
		}
		if len(uids) == 0 {
			continue // moved to another folder or deleted
		}
		fetched, err := sess.client.Fetch(imap.UIDSetNum(uids[0]), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{bodySection}}).Collect()
		if err != nil || len(fetched) == 0 {
			t.Fatalf("fetching an email: %v", err)
		}
		msg, err := parseMessage(fetched[0].FindBodySection(bodySection))
		if err != nil {
			continue
		}
		msgs = append(msgs, msg)
		refs = append(refs, ref)
	}
	return msgs, refs
}

// evalScore counts the hits; category is judged only on the emails whose expense the person gave
// a category (categorized), since an empty one says nothing about the AI's pick.
type evalScore struct{ purchase, amount, date, category, categorized, failed int }

// add scores one email: the engine found a purchase, with the confirmed amount, a date within a
// day of it (a later statement may have moved it) and the confirmed category, when there is one.
func (s *evalScore) add(want evalTruthRow, got readEmail, show bool, t *testing.T, engine ai.EngineID) {
	if !got.purchase || got.err != nil || len(got.batch.Items) == 0 {
		if show {
			t.Logf("  %s missed a purchase of %s on %s", engine, want.amount, want.date.Format(dateLayout))
		}
		return
	}
	s.purchase++
	for i, c := range got.batch.Items {
		if c.Amount != want.amount {
			continue
		}
		s.amount++
		if d, err := time.Parse(dateLayout, c.Date); err == nil && d.Sub(want.date).Abs() <= 24*time.Hour {
			s.date++
		}
		if want.category != "" {
			s.categorized++
			if strings.EqualFold(got.categories[i], want.category) {
				s.category++
			}
		}
		return
	}
	if show {
		t.Logf("  %s read %s, confirmed %s", engine, got.batch.Items[0].Amount, want.amount)
	}
}

func envInt(key string) int64 {
	n, _ := strconv.ParseInt(os.Getenv(key), 10, 64) // unset or malformed = 0, the default
	return n
}

// The eval's own plumbing, on the in-memory mailbox: a confirmed email is found again by its
// Message-ID and scored against the expense it became, corrections included.
func TestEvalScoresAgainstWhatTheUserConfirmed(t *testing.T) {
	ctx := t.Context()
	h := newHarness(t)
	fin := finance.NewFinanceService(h.svc.db, h.svc.session)
	if r := fin.CreateCategory(ctx, "Salud"); r.Error != nil {
		t.Fatalf("CreateCategory: %v", r.Error)
	}
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE\nCategoria: Salud", day("2026-07-17"))
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $5.000\nComercio: KIOSKO\nCategoria: Salud", day("2026-07-18"))
	h.configure(t, "2026-07-01")
	if got := h.sync(t); got.Confirmed != 2 {
		t.Fatalf("sync = %+v", got)
	}
	// The user corrects the kiosk's amount: the eval must take their word, not the AI's.
	var kiosk finance.Expense
	if err := h.svc.db.NewSelect().Model(&kiosk).Where("description = 'KIOSKO'").Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.db.NewUpdate().Model((*finance.Expense)(nil)).Set("installment_amount = '5500'").Where("id = ?", kiosk.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	uid := h.svc.session.Active()
	truth, err := evalTruth(ctx, h.svc.db, uid, 20)
	if err != nil || len(truth) != 2 {
		t.Fatalf("truth = %v, %v", truth, err)
	}
	msgs, refs := fetchByRef(ctx, t, h.svc, h.account(t), truth)
	if len(msgs) != 2 {
		t.Fatalf("fetched %d emails, want 2", len(msgs))
	}
	res, _, err := readWithAI(ctx, h.ai, ai.Choice{Engine: ai.Auto}, "", msgs, refs, []string{"Salud"}, "")
	if err != nil {
		t.Fatal(err)
	}
	var score evalScore
	for i, r := range res {
		score.add(truth[refs[i]], r, false, t, ai.Claude)
	}
	if score != (evalScore{purchase: 2, amount: 1, date: 1, category: 1, categorized: 1}) {
		t.Fatalf("score = %+v, want the corrected kiosk counted as a wrong amount", score)
	}
}
