package mailsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/gastonlarap-a11y/app-finance/backend/finance"
	"github.com/gastonlarap-a11y/app-finance/backend/shared"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/ai"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/db/dbtest"
	"github.com/gastonlarap-a11y/app-finance/backend/users"
)

// ---------- fixtures ----------

// fakeAI stands in for the AI layer: it reads the synthetic emails of these tests ("Monto:
// $16.182" / "Comercio: X" / optional "Fecha: YYYY-MM-DD") the way a model would, and records
// what it was sent. fail, when set, is returned instead of an answer; answer, when set, replaces
// the reading.
type fakeAI struct {
	mu       sync.Mutex
	calls    []ai.Request
	choices  []ai.Choice
	fail     error
	answer   func(req ai.Request) string
	statuses []ai.Status
}

var (
	reMonto    = regexp.MustCompile(`Monto: \$([\d.]+)`)
	reComercio = regexp.MustCompile(`Comercio: ([^\n]+)`)
	reFecha    = regexp.MustCompile(`Fecha compra: (\d{4}-\d{2}-\d{2})`)
	reCat      = regexp.MustCompile(`Categoria: ([^\n]+)`)
)

func (f *fakeAI) Extract(_ context.Context, choice ai.Choice, req ai.Request) (json.RawMessage, ai.EngineID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, req)
	f.choices = append(f.choices, choice)
	if f.fail != nil {
		return nil, "", f.fail
	}
	if f.answer != nil {
		return json.RawMessage(f.answer(req)), ai.Claude, nil
	}
	return json.RawMessage(readSynthetic(req.Input)), ai.Claude, nil
}

func (f *fakeAI) Statuses(context.Context) []ai.Status { return f.statuses }

func (f *fakeAI) Catalog(ctx context.Context) []ai.Status { return f.Statuses(ctx) }

func (f *fakeAI) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// readSynthetic answers like a model would for the synthetic emails.
func readSynthetic(input string) string {
	var emails []map[string]any
	for _, b := range splitEmails(input) {
		e := map[string]any{"index": b.index, "is_purchase": false, "issuer": "banco", "movements": []any{}}
		amount, merchant := reMonto.FindStringSubmatch(b.body), reComercio.FindStringSubmatch(b.body)
		if amount == nil && merchant != nil { // an order confirmation without the price
			e["is_purchase"] = true
			e["movements"] = []any{map[string]any{
				"date": b.date, "amount": "", "currency": "CLP", "merchant": merchant[1],
				"card_last_digits": "", "installments": 1, "kind": "gasto", "category": "",
			}}
		}
		if amount != nil && merchant != nil {
			date := b.date
			if d := reFecha.FindStringSubmatch(b.body); d != nil {
				date = d[1]
			}
			category := ""
			if c := reCat.FindStringSubmatch(b.body); c != nil {
				category = c[1]
			}
			e["is_purchase"] = true
			e["movements"] = []any{map[string]any{
				"date": date, "amount": strings.ReplaceAll(amount[1], ".", ""), "currency": "CLP",
				"merchant": merchant[1], "card_last_digits": "", "installments": 1, "kind": "gasto", "category": category,
			}}
		}
		emails = append(emails, e)
	}
	b, err := json.Marshal(map[string]any{"emails": emails})
	if err != nil {
		panic(err) // test fixture
	}
	return string(b)
}

type block struct {
	index      int
	date, body string
}

func splitEmails(input string) []block {
	var out []block
	parts := strings.Split(input, "### Correo ")
	for _, p := range parts[1:] {
		var b block
		head, body, _ := strings.Cut(p, "\n\n")
		lines := strings.Split(head, "\n")
		if _, err := fmt.Sscanf(lines[0], "%d", &b.index); err != nil {
			panic(err) // test fixture
		}
		for _, l := range lines[1:] {
			if d, ok := strings.CutPrefix(l, "Fecha: "); ok {
				b.date = d
			}
		}
		b.body = body
		out = append(out, b)
	}
	return out
}

// pipeListener hands the server the far end of in-process pipes: no ports.
type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return &net.UnixAddr{Name: "pipe", Net: "pipe"} }

type harness struct {
	svc    *Service
	ai     *fakeAI
	user   *imapmemserver.User
	events []SyncEvent
}

const (
	testUser     = "yo@correo.test"
	testPassword = "app-password"
)

func newHarness(t *testing.T) *harness {
	t.Helper()
	mem := imapmemserver.New()
	user := imapmemserver.NewUser(testUser, testPassword)
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatalf("create INBOX: %v", err)
	}
	mem.AddUser(user)
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}},
		InsecureAuth: true, // plain pipe, test only
	})
	ln := &pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = srv.Serve(ln) // returns net.ErrClosed once the listener closes
	}()
	t.Cleanup(func() {
		_ = ln.Close() // never fails
		<-served
	})

	h := &harness{user: user, ai: &fakeAI{}}
	h.svc = NewService(dbtest.OpenMigrated(t), users.NewSession(), NewStore(t.TempDir()), h.ai, func(_ string, data any) {
		if ev, ok := data.(SyncEvent); ok {
			h.events = append(h.events, ev)
		}
	})
	h.svc.now = func() time.Time { return day("2026-07-01") }
	h.svc.dial = func(ctx context.Context, _ string) (*imapclient.Client, error) {
		client, server := net.Pipe()
		select {
		case ln.conns <- server:
			return imapclient.New(client, nil), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return h
}

var msgSeq int

// deliver appends an email to INBOX with the given internal date.
func (h *harness) deliver(t *testing.T, from, subject, body string, at time.Time) {
	t.Helper()
	msgSeq++
	raw := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <m%d@test>\r\n"+
		"Content-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
		from, testUser, subject, at.Format(time.RFC1123Z), msgSeq, body)
	if _, err := h.user.Append("INBOX", bytes.NewReader([]byte(raw)), &imap.AppendOptions{Time: at}); err != nil {
		t.Fatalf("append: %v", err)
	}
}

func input(startDate string) AccountInput {
	return AccountInput{
		Host: "imap.test", Username: testUser, Password: testPassword, StartDate: startDate,
		AutoSync: true, Engine: ai.Auto, Fallback: true,
	}
}

func (h *harness) configure(t *testing.T, startDate string) {
	t.Helper()
	if r := h.svc.SaveMailAccount(t.Context(), input(startDate)); r.Error != nil {
		t.Fatalf("SaveMailAccount: %v", r.Error)
	}
}

func (h *harness) account(t *testing.T) *Account {
	t.Helper()
	acc, err := h.svc.store.Load(h.svc.session.Active())
	if err != nil || acc == nil {
		t.Fatalf("Load = %v, %v", acc, err)
	}
	return acc
}

func (h *harness) sync(t *testing.T) SyncSummary {
	t.Helper()
	if err := h.svc.runSync(t.Context(), h.svc.session.Active()); err != nil {
		t.Fatalf("runSync: %v", err)
	}
	return *h.events[len(h.events)-1].Summary
}

func (h *harness) pending(t *testing.T) []finance.ImportItemView {
	t.Helper()
	r := finance.NewFinanceService(h.svc.db, h.svc.session).ListImportItems(t.Context(), finance.ImportPendiente)
	if r.Error != nil {
		t.Fatalf("ListImportItems: %v", r.Error)
	}
	return r.Data
}

func day(s string) time.Time {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		panic(err) // test literal
	}
	return t.Add(12 * time.Hour)
}

// ---------- tests ----------

func TestSyncIsIncrementalReadOnlyAndPrefiltered(t *testing.T) {
	h := newHarness(t)
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE", day("2026-07-17"))
	h.deliver(t, "news@tienda.test", "Ofertas de la semana", "Monto: $1.000\nComercio: PANADERIA", day("2026-07-18"))
	h.deliver(t, "notificaciones@paris.cl", "Realizaste una compra en Paris", "Monto: $5.990\nComercio: PARIS", day("2026-07-19"))
	h.deliver(t, "alertas@banco.test", "Aviso de pago", "Tu tarjeta vence pronto", day("2026-07-19"))
	h.deliver(t, "alertas@banco.test", "Compra antigua", "Monto: $9\nComercio: VIEJA", day("2026-01-01"))
	h.configure(t, "2026-07-01")

	first := h.sync(t)
	want := SyncSummary{Messages: 4, Skipped: 1, Read: 3, Purchases: 2, Pending: 2}
	if first != want {
		t.Fatalf("first sync = %+v, want %+v (the newsletter skipped, the old email never fetched)", first, want)
	}
	if n := h.ai.callCount(); n != 1 {
		t.Fatalf("AI calls = %d, want the 3 emails in one batch", n)
	}
	if in := h.ai.calls[0].Input; strings.Contains(in, "PANADERIA") || strings.Contains(in, "VIEJA") {
		t.Fatalf("AI was sent an email it should not have read:\n%s", in)
	}
	acc := h.account(t)
	if acc.LastUID != 5 || acc.UIDValidity == 0 || acc.LastSyncedAt == nil || acc.Last != want || acc.LastEngine != ai.Claude {
		t.Fatalf("account after first sync = %+v, want watermark at UIDNEXT-1", acc)
	}
	items := h.pending(t)
	if len(items) != 2 || items[0].Source != finance.ImportSourceEmail || items[0].Description != "PARIS" ||
		items[0].Amount.String() != "5990" || items[0].Date != "2026-07-19" {
		t.Fatalf("pending = %+v", items)
	}

	if again := h.sync(t); again != (SyncSummary{}) {
		t.Fatalf("second sync without new mail = %+v, want nothing fetched", again)
	}
	if n := h.ai.callCount(); n != 1 {
		t.Fatalf("AI calls after an empty sync = %d, want still 1", n)
	}

	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $2.000\nComercio: NOTARIO", day("2026-07-24"))
	if next := h.sync(t); next != (SyncSummary{Messages: 1, Read: 1, Purchases: 1, Pending: 1}) {
		t.Fatalf("sync after a new alert = %+v, want just that one", next)
	}
}

func TestSyncNeverRereadsAStagedEmail(t *testing.T) {
	h := newHarness(t)
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE", day("2026-07-17"))
	h.configure(t, "2026-07-01")
	if first := h.sync(t); first.Pending != 1 {
		t.Fatalf("first sync = %+v", first)
	}
	// A resync (or a read interrupted before its watermark was saved) meets the same email: it
	// must be skipped before the AI, whose wording could differ and slip past the inbox's key.
	h.ai.answer = func(ai.Request) string { t.Fatal("a staged email was sent to the AI again"); return "" }
	if r := h.svc.ResyncMailFrom(t.Context(), "2026-07-01"); r.Error != nil {
		t.Fatalf("ResyncMailFrom: %v", r.Error)
	}
	if got := h.sync(t); got != (SyncSummary{Messages: 1, Duplicates: 1}) {
		t.Fatalf("resync = %+v, want the email recognized as staged", got)
	}
	if n := len(h.pending(t)); n != 1 {
		t.Fatalf("pending = %d, want 1", n)
	}
}

func TestSyncPausesWhenTheAICannotRun(t *testing.T) {
	h := newHarness(t)
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE", day("2026-07-17"))
	h.configure(t, "2026-07-01")
	h.ai.fail = &ai.Error{Engine: ai.Claude, Kind: ai.KindUsageLimit}

	if err := h.svc.runSync(t.Context(), h.svc.session.Active()); err == nil {
		t.Fatal("runSync with the AI over its limit = nil error")
	}
	ev := h.events[len(h.events)-1]
	if !strings.Contains(ev.Error, "límite de uso de Claude") {
		t.Fatalf("event error = %q, want the usage-limit explanation", ev.Error)
	}
	if acc := h.account(t); acc.LastUID != 0 || !strings.Contains(acc.LastError, "límite") {
		t.Fatalf("account = %+v, want the watermark untouched and the error recorded", acc)
	}

	h.ai.fail = nil
	if got := h.sync(t); got.Pending != 1 {
		t.Fatalf("sync after the limit lifted = %+v, want the email read now", got)
	}
	if acc := h.account(t); acc.LastError != "" {
		t.Fatalf("last error after a good read = %q", acc.LastError)
	}
}

func TestSyncMovesOnWhenTheAnswerDoesNotHoldUp(t *testing.T) {
	h := newHarness(t)
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE", day("2026-07-17"))
	h.configure(t, "2026-07-01")
	h.ai.fail = &ai.Error{Engine: ai.Claude, Kind: ai.KindNoOutput}
	if got := h.sync(t); got != (SyncSummary{Messages: 1, Read: 1, Unreadable: 1}) {
		t.Fatalf("sync = %+v, want the email unreadable", got)
	}
	if acc := h.account(t); acc.LastUID != 1 {
		t.Fatalf("last_uid = %d, want 1: an unusable answer must not block later emails", acc.LastUID)
	}
}

func TestSyncUsesTheChosenEngineAndModel(t *testing.T) {
	h := newHarness(t)
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE", day("2026-07-17"))
	in := input("2026-07-01")
	in.Engine, in.Model, in.LocalOnly, in.Fallback = ai.Local, "qwen3:8b", true, false
	if r := h.svc.SaveMailAccount(t.Context(), in); r.Error != nil {
		t.Fatalf("SaveMailAccount: %v", r.Error)
	}
	h.sync(t)
	if c, req := h.ai.choices[0], h.ai.calls[0]; c != (ai.Choice{Engine: ai.Local, LocalOnly: true}) || req.Model != "qwen3:8b" {
		t.Fatalf("choice = %+v, model = %q", c, req.Model)
	}
}

func TestSyncFallsBackToDateWhenUIDsReset(t *testing.T) {
	h := newHarness(t)
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE", day("2026-07-17"))
	h.configure(t, "2026-07-01")
	if first := h.sync(t); first.Pending != 1 {
		t.Fatalf("first sync = %+v", first)
	}
	if _, err := h.svc.store.Update(1, func(a *Account) *Account { a.UIDValidity = 999; return a }); err != nil {
		t.Fatalf("simulate reset: %v", err)
	}
	// The read restarts by date; the email already staged is skipped by reference.
	if got := h.sync(t); got.Pending != 0 || got.Duplicates != 1 {
		t.Fatalf("sync after UIDVALIDITY change = %+v, want the email as a duplicate", got)
	}
}

func TestSyncWithWrongPasswordRecordsTheError(t *testing.T) {
	h := newHarness(t)
	h.configure(t, "2026-07-01")
	bad := input("2026-07-01")
	bad.Password = "otra"
	if r := h.svc.SaveMailAccount(t.Context(), bad); r.Error != nil {
		t.Fatalf("SaveMailAccount: %v", r.Error)
	}
	if err := h.svc.runSync(t.Context(), 1); err == nil {
		t.Fatal("runSync with a wrong password = nil error")
	}
	if ev := h.events[len(h.events)-1]; ev.Error == "" || ev.UserID != 1 || strings.HasPrefix(ev.Error, "VALIDATION_ERROR") {
		t.Fatalf("event = %+v, want the login error for user 1 without its code", ev)
	}
	if acc := h.account(t); !strings.Contains(acc.LastError, "contraseña") || acc.LastSyncedAt != nil {
		t.Fatalf("account after failed sync = %+v", acc)
	}
	if r := h.svc.TestMailConnection(t.Context()); r.Error == nil {
		t.Fatal("TestMailConnection with a wrong password = ok")
	}
	if r := h.svc.SaveMailAccount(t.Context(), input("2026-07-01")); r.Error != nil {
		t.Fatalf("SaveMailAccount: %v", r.Error)
	}
	if acc := h.account(t); acc.LastError != "" {
		t.Fatalf("last error after saving new credentials = %q, want none", acc.LastError)
	}
	if r := h.svc.TestMailConnection(t.Context()); r.Error != nil {
		t.Fatalf("TestMailConnection with the right password: %v", r.Error)
	}
}

func TestAutoSyncPausesAfterRejectedLogins(t *testing.T) {
	h := newHarness(t)
	bad := input("2026-07-01")
	bad.Password = "otra"
	if r := h.svc.SaveMailAccount(t.Context(), bad); r.Error != nil {
		t.Fatalf("SaveMailAccount: %v", r.Error)
	}
	acc := h.account(t)
	for i := range maxAuthFailures {
		if h.svc.authPaused(1) {
			t.Fatalf("paused after %d failures, want %d", i, maxAuthFailures)
		}
		if _, err := h.svc.open(t.Context(), acc); err == nil {
			t.Fatal("open with a wrong password succeeded")
		}
	}
	if uids, err := h.svc.autoSyncAccounts(t.Context()); err != nil || len(uids) != 0 {
		t.Fatalf("autoSyncAccounts = %v, %v; want the paused mailbox left out", uids, err)
	}
	if r := h.svc.SaveMailAccount(t.Context(), input("2026-07-01")); r.Error != nil {
		t.Fatalf("SaveMailAccount: %v", r.Error)
	}
	if h.svc.authPaused(1) {
		t.Fatal("still paused after saving new credentials")
	}
}

func TestAutoSyncSkipsTrashedProfilesAndForgetsPurgedOnes(t *testing.T) {
	h := newHarness(t)
	h.configure(t, "2026-07-01") // user 1's mailbox
	if uids, err := h.svc.autoSyncAccounts(t.Context()); err != nil || len(uids) != 1 || uids[0] != 1 {
		t.Fatalf("autoSyncAccounts = %v, %v; want the live profile's mailbox", uids, err)
	}
	usr := users.NewService(h.svc.db, h.svc.session, "test-app-finance-mailsync")
	if r := usr.CreateUser(t.Context(), "Otra"); r.Error != nil {
		t.Fatalf("CreateUser: %v", r.Error)
	}
	if r := usr.DeleteUser(t.Context(), 1); r.Error != nil {
		t.Fatalf("DeleteUser: %v", r.Error)
	}
	if uids, err := h.svc.autoSyncAccounts(t.Context()); err != nil || len(uids) != 0 {
		t.Fatalf("autoSyncAccounts after trashing the profile = %v, %v; want none", uids, err)
	}
	if acc, _ := h.svc.store.Load(1); acc == nil {
		t.Fatal("a trashed profile's mailbox was forgotten: restoring it must keep it")
	}
	if r := usr.PurgeUser(t.Context(), 1); r.Error != nil {
		t.Fatalf("PurgeUser: %v", r.Error)
	}
	if _, err := h.svc.autoSyncAccounts(t.Context()); err != nil {
		t.Fatalf("autoSyncAccounts: %v", err)
	}
	if acc, _ := h.svc.store.Load(1); acc != nil {
		t.Fatal("a purged profile's mailbox settings are still on disk")
	}
	if _, err := h.svc.store.Password(1); !errors.Is(err, ErrNoPassword) {
		t.Fatalf("a purged profile's password = %v, want it deleted", err)
	}
}

func TestMailAccountIsPerProfile(t *testing.T) {
	ctx := t.Context()
	h := newHarness(t)
	h.configure(t, "2026-07-01")
	usr := users.NewService(h.svc.db, h.svc.session, "test-app-finance-mailsync")
	if r := usr.CreateUser(ctx, "Camila"); r.Error != nil { // switches to her
		t.Fatalf("CreateUser: %v", r.Error)
	}
	if st := h.svc.GetMailState(ctx); st.Error != nil || st.Data.Configured {
		t.Fatalf("Camila sees Gastón's mailbox: %+v", st.Data)
	}
	for name, r := range map[string]OpResult{
		"TestMailConnection": h.svc.TestMailConnection(ctx),
		"SyncNow":            h.svc.SyncNow(ctx),
		"ResyncMailFrom":     h.svc.ResyncMailFrom(ctx, "2026-01-01"),
		"DisconnectMail":     h.svc.DisconnectMail(ctx),
	} {
		if r.Error == nil || r.Error.Code != "NOT_FOUND" {
			t.Errorf("Camila %s = %+v, want NOT_FOUND", name, r.Error)
		}
	}
	// Saving without a password is refused for her: Gastón's is not hers.
	noPw := input("2026-07-01")
	noPw.Password = ""
	if r := h.svc.SaveMailAccount(ctx, noPw); r.Error == nil {
		t.Fatal("Camila saved a mailbox without a password")
	}
	if r := usr.SwitchUser(ctx, 1); r.Error != nil {
		t.Fatalf("SwitchUser: %v", r.Error)
	}
	if st := h.svc.GetMailState(ctx); !st.Data.Configured || !st.Data.HasPassword || st.Data.StartDate != "2026-07-01" {
		t.Fatalf("Gastón's mailbox changed: %+v", st.Data)
	}
}

func TestMailAccountSettings(t *testing.T) {
	ctx := t.Context()
	h := newHarness(t)
	if st := h.svc.GetMailState(ctx); st.Data.Configured || st.Data.Engine != ai.Auto || !st.Data.Fallback {
		t.Fatalf("empty state = %+v, want automatic engine with fallback suggested", st.Data)
	}
	for name, in := range map[string]AccountInput{
		"no address":         {Username: "yo", Password: "x"},
		"bad port":           {Username: testUser, Password: "x", Port: 70000},
		"bad date":           {Username: testUser, Password: "x", StartDate: "01-07-2026"},
		"unknown engine":     {Username: testUser, Password: "x", Engine: "gpt"},
		"local-only + cloud": {Username: testUser, Password: "x", Engine: ai.Claude, LocalOnly: true},
		"first save, no pw":  {Username: testUser},
	} {
		if r := h.svc.SaveMailAccount(ctx, in); r.Error == nil || r.Error.Code != "VALIDATION_ERROR" {
			t.Errorf("%s: SaveMailAccount = %+v, want a validation error", name, r.Error)
		}
	}

	if r := h.svc.SaveMailAccount(ctx, AccountInput{Username: " " + testUser + " ", Password: "abcd efgh ijkl mnop"}); r.Error != nil {
		t.Fatalf("SaveMailAccount: %v", r.Error)
	}
	st := h.svc.GetMailState(ctx).Data
	if st.Host != gmailHost || st.Port != 993 || st.Folder != "INBOX" || st.StartDate != "2026-07-01" || st.Engine != ai.Auto || st.Username != testUser {
		t.Fatalf("defaults = %+v, want Gmail, INBOX, today, automatic", st)
	}
	if pw, _ := h.svc.store.Password(1); pw != "abcdefghijklmnop" {
		t.Fatalf("stored password = %q, want the app password without spaces", pw)
	}

	// Saving again without a password keeps it; moving the start date resets the watermark.
	if _, err := h.svc.store.Update(1, func(a *Account) *Account { a.UIDValidity, a.LastUID = 7, 42; return a }); err != nil {
		t.Fatal(err)
	}
	if r := h.svc.SaveMailAccount(ctx, AccountInput{Username: testUser, StartDate: "2026-06-01"}); r.Error != nil {
		t.Fatalf("SaveMailAccount without password: %v", r.Error)
	}
	if acc := h.account(t); acc.LastUID != 0 || acc.UIDValidity != 0 {
		t.Fatalf("watermark after moving the start date = %d/%d, want reset", acc.UIDValidity, acc.LastUID)
	}
	if pw, _ := h.svc.store.Password(1); pw != "abcdefghijklmnop" {
		t.Fatalf("password after a save without one = %q, want kept", pw)
	}

	if r := h.svc.DisconnectMail(ctx); r.Error != nil {
		t.Fatalf("DisconnectMail: %v", r.Error)
	}
	if st := h.svc.GetMailState(ctx); st.Data.Configured {
		t.Fatal("still configured after DisconnectMail")
	}
	if _, err := h.svc.store.Password(1); !errors.Is(err, ErrNoPassword) {
		t.Fatalf("password after DisconnectMail = %v, want deleted", err)
	}
}

func TestLoginErrorExplainsGmailAppPasswords(t *testing.T) {
	gmail := loginError(fmt.Errorf("imap: NO [ALERT] Application-specific password required: https://support.google.com/accounts/answer/185833"))
	if gmail.Code != "VALIDATION_ERROR" || !strings.Contains(gmail.Message, "contraseña de aplicación") {
		t.Fatalf("gmail = %+v", gmail)
	}
	other := loginError(fmt.Errorf("imap: NO [AUTHENTICATIONFAILED] Invalid credentials"))
	if !strings.Contains(other.Message, "rechazó el usuario o la contraseña") {
		t.Fatalf("other = %+v", other)
	}
	if got := errorText(other); got != other.Message {
		t.Fatalf("errorText = %q, want only the message", got)
	}
}

func TestSyncConfirmsPlainPurchasesAndLeavesTheRestForReview(t *testing.T) {
	ctx := t.Context()
	h := newHarness(t)
	fin := finance.NewFinanceService(h.svc.db, h.svc.session)
	if r := fin.CreateCategory(ctx, "Salud"); r.Error != nil {
		t.Fatalf("CreateCategory: %v", r.Error)
	}
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE\nCategoria: salud", day("2026-07-17"))
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $5.990\nComercio: ENTEL\nCategoria: Telefonía", day("2026-07-18"))
	h.configure(t, "2026-07-01")

	got := h.sync(t)
	if got.Confirmed != 1 || got.Pending != 1 {
		t.Fatalf("sync = %+v, want the pharmacy confirmed and the phone bill (no such category) left for review", got)
	}
	if !strings.Contains(h.ai.calls[0].Instructions, "Categorías permitidas: Salud.") ||
		!strings.Contains(string(h.ai.calls[0].Schema), `"enum":["(sin categoría)","Salud"]`) {
		t.Fatalf("the AI was not limited to the profile's categories:\n%s\n%s", h.ai.calls[0].Instructions, h.ai.calls[0].Schema)
	}
	exp, err := fin.ListExpenses(ctx, "2026-07")
	if err != nil || len(exp) != 1 || exp[0].Description != "CRUZ VERDE" || exp[0].Category != "Salud" {
		t.Fatalf("expenses = %+v / %v", exp, err)
	}
	if p := h.pending(t); len(p) != 1 || p[0].Description != "ENTEL" {
		t.Fatalf("pending = %+v", p)
	}
}

func TestSyncReviewAllLeavesEverythingInTheInbox(t *testing.T) {
	ctx := t.Context()
	h := newHarness(t)
	if r := finance.NewFinanceService(h.svc.db, h.svc.session).CreateCategory(ctx, "Salud"); r.Error != nil {
		t.Fatalf("CreateCategory: %v", r.Error)
	}
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE\nCategoria: Salud", day("2026-07-17"))
	in := input("2026-07-01")
	in.ReviewAll = true
	if r := h.svc.SaveMailAccount(ctx, in); r.Error != nil {
		t.Fatalf("SaveMailAccount: %v", r.Error)
	}
	if got := h.sync(t); got.Confirmed != 0 || got.Pending != 1 {
		t.Fatalf("sync = %+v, want the purchase left for review", got)
	}
}

// A store's «Compraste…» lists the products but not the price: it is no purchase to stage and
// no unreadable email either — the payment's own email or the statement brings the amount.
func TestSyncCountsOrdersWithoutAnAmountApart(t *testing.T) {
	h := newHarness(t)
	h.deliver(t, "compras@tienda.test", "Compraste pilas recargables", "Comercio: TIENDA\nLlega mañana", day("2026-07-17"))
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE", day("2026-07-17"))
	h.configure(t, "2026-07-01")
	got := h.sync(t)
	if got.NoAmount != 1 || got.Unreadable != 0 || got.Purchases != 1 {
		t.Fatalf("sync = %+v, want the order apart and the bank alert read", got)
	}
}

func TestSenderDomainKeepsOnlyTheDomain(t *testing.T) {
	for _, c := range []struct{ from, want string }{
		{"Tienda <no-reply@tienda.test>", "tienda.test"},
		{"alertas@banco.test", "banco.test"},
		{"sin arroba", ""},
	} {
		if got := senderDomain(c.from); got != c.want {
			t.Errorf("senderDomain(%q) = %q, want %q", c.from, got, c.want)
		}
	}
}

// The person's hints for the AI and the model they chose ride along with every read; a model name
// that could read as a flag, or hints past the limit, are refused when saved.
func TestNotesAndModelReachTheAI(t *testing.T) {
	h := newHarness(t)
	in := input("2026-07-01")
	in.Engine, in.Model = ai.Claude, "opus"
	in.Notes = "  Las transferencias a personas no son compras.  "
	if r := h.svc.SaveMailAccount(t.Context(), in); r.Error != nil {
		t.Fatalf("SaveMailAccount: %v", r.Error)
	}
	if st := h.svc.GetMailState(t.Context()).Data; st.Notes != "Las transferencias a personas no son compras." || st.Model != "opus" {
		t.Fatalf("state = %+v", st)
	}
	h.deliver(t, "alertas@banco.test", "Compra con tarjeta", "Monto: $16.182\nComercio: CRUZ VERDE", day("2026-07-17"))
	h.sync(t)
	if len(h.ai.calls) != 1 {
		t.Fatalf("AI calls = %d", len(h.ai.calls))
	}
	req, choice := h.ai.calls[0], h.ai.choices[0]
	if !strings.Contains(req.Instructions, "Indicaciones de la persona") || !strings.Contains(req.Instructions, "Las transferencias a personas no son compras.") {
		t.Errorf("instructions lack the person's notes:\n%s", req.Instructions)
	}
	if req.Model != "opus" || choice.Engine != ai.Claude {
		t.Errorf("model = %q, engine = %q", req.Model, choice.Engine)
	}

	bad := input("2026-07-01")
	bad.Model = "--dangerously-skip-permissions"
	if r := h.svc.SaveMailAccount(t.Context(), bad); r.Error == nil || r.Error.Code != shared.ErrValidation {
		t.Errorf("flag-like model saved: %+v", r)
	}
	long := input("2026-07-01")
	long.Notes = strings.Repeat("a", maxNotes+1)
	if r := h.svc.SaveMailAccount(t.Context(), long); r.Error == nil || r.Error.Code != shared.ErrValidation {
		t.Errorf("notes past the limit saved: %+v", r)
	}
}
