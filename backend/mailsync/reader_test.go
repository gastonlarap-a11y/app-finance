package mailsync

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gastonlarap-a11y/app-finance/backend/finance"
	"github.com/gastonlarap-a11y/app-finance/backend/shared/ai"
)

func TestCandidateAcceptsOnlyWhatHoldsUp(t *testing.T) {
	email := day("2026-07-17")
	ok := func(date, amount, currency, merchant, digits, installments, kind string) finance.ImportCandidate {
		t.Helper()
		c, err := candidate(email, date, amount, currency, merchant, digits, installments, kind)
		if err != nil {
			t.Fatalf("candidate(%q, %q) = %v", date, amount, err)
		}
		return c
	}
	if c := ok("2026-07-17", "16182", "", "  CRUZ   VERDE ", "1234", "3", ""); c.Amount != "16182" || c.Currency != "CLP" ||
		c.Description != "CRUZ VERDE" || c.CardLastDigits != "1234" || c.InstallmentsTotal != 3 || c.Kind != finance.ImportKindExpense {
		t.Fatalf("candidate = %+v", c)
	}
	if c := ok("2026-07-16", "12.50", "usd", "STEAM", "XXXX-1234", "", "abono"); c.Amount != "12.5" || c.Currency != "USD" ||
		c.CardLastDigits != "" || c.InstallmentsTotal != 1 || c.Kind != finance.ImportKindCredit {
		t.Fatalf("candidate = %+v (a card number that is not 4 digits is dropped, not guessed)", c)
	}
	for name, args := range map[string][7]string{
		"thousands separator":  {"2026-07-17", "16.182", "CLP", "X", "", "1", "gasto"},
		"currency sign":        {"2026-07-17", "$16182", "CLP", "X", "", "1", "gasto"},
		"zero":                 {"2026-07-17", "0", "CLP", "X", "", "1", "gasto"},
		"pesos with decimals":  {"2026-07-17", "16182.50", "CLP", "X", "", "1", "gasto"},
		"bad currency":         {"2026-07-17", "100", "pesos", "X", "", "1", "gasto"},
		"bad date":             {"17/07/2026", "100", "CLP", "X", "", "1", "gasto"},
		"date long before":     {"2026-05-01", "100", "CLP", "X", "", "1", "gasto"},
		"date after the email": {"2026-07-20", "100", "CLP", "X", "", "1", "gasto"},
		"no merchant":          {"2026-07-17", "100", "CLP", "  ", "", "1", "gasto"},
		"absurd installments":  {"2026-07-17", "100", "CLP", "X", "", "500", "gasto"},
		"unknown kind":         {"2026-07-17", "100", "CLP", "X", "", "1", "transferencia"},
	} {
		if _, err := candidate(email, args[0], args[1], args[2], args[3], args[4], args[5], args[6]); err == nil {
			t.Errorf("%s: accepted %v", name, args)
		}
	}
}

// answerAI returns a fixed answer.
type answerAI string

func (a answerAI) Extract(context.Context, ai.Choice, ai.Request) (json.RawMessage, ai.EngineID, error) {
	return json.RawMessage(a), ai.Local, nil
}
func (answerAI) Statuses(context.Context) []ai.Status { return nil }
func (answerAI) Catalog(context.Context) []ai.Status  { return nil }

func TestReadWithAIValidatesEmailByEmail(t *testing.T) {
	msgs := []Message{
		{From: "a@banco.test", Date: day("2026-07-17")},
		{From: "b@tienda.test", Date: day("2026-07-17")},
		{From: "c@banco.test", Date: day("2026-07-17")},
		{From: "d@banco.test", Date: day("2026-07-17")},
	}
	refs := []string{"<1>", "<2>", "<3>", "<4>"}
	// A local model wrote numbers where the schema says strings, answered email 1 twice, skipped
	// email 4 and invented an email 9.
	ans := `{"emails":[
	  {"index":1,"is_purchase":true,"issuer":"","movements":[{"date":"2026-07-17","amount":23990,"currency":"CLP","merchant":"FARMACIA","card_last_digits":4321,"installments":"1","kind":"gasto","category":"salud"}]},
	  {"index":"1","is_purchase":true,"issuer":"x","movements":[{"date":"2026-07-17","amount":"1","currency":"CLP","merchant":"OTRA","card_last_digits":"","installments":1,"kind":"gasto"}]},
	  {"index":2,"is_purchase":false,"issuer":"tienda","movements":[]},
	  {"index":3,"is_purchase":true,"issuer":"banco","movements":[{"date":"2026-07-17","amount":"16.182","currency":"CLP","merchant":"X","card_last_digits":"","installments":1,"kind":"gasto"}]},
	  {"index":9,"is_purchase":true,"issuer":"banco","movements":[]}
	]}`
	got, engine, err := readWithAI(t.Context(), answerAI(ans), ai.Choice{Engine: ai.Auto}, "", msgs, refs, []string{"Salud"}, "")
	if err != nil || engine != ai.Local {
		t.Fatalf("readWithAI = %v, %v", engine, err)
	}
	first := got[0]
	if !first.purchase || first.err != nil || len(first.batch.Items) != 1 || first.batch.Issuer != "banco.test" ||
		first.batch.Source != finance.ImportSourceEmail {
		t.Fatalf("email 1 = %+v", first)
	}
	if first.categories[0] != "Salud" {
		t.Fatalf("category = %q, want the profile's spelling of the AI's choice", first.categories[0])
	}
	if c := first.batch.Items[0]; c.Amount != "23990" || c.CardLastDigits != "4321" || c.Reference != "<1>" || c.Description != "FARMACIA" {
		t.Fatalf("email 1 movement = %+v (the first answer wins, numbers accepted)", c)
	}
	if got[1].purchase || got[1].err != nil {
		t.Fatalf("email 2 = %+v, want not a purchase", got[1])
	}
	if got[2].err == nil {
		t.Fatalf("email 3 = %+v, want unreadable (amount with a thousands separator)", got[2])
	}
	if got[3].err == nil {
		t.Fatalf("email 4 = %+v, want unreadable (no answer for it)", got[3])
	}

	if _, _, err := readWithAI(t.Context(), answerAI(`{"emails":"no"}`), ai.Choice{}, "", msgs[:1], refs[:1], nil, ""); ai.KindOf(err) != ai.KindNoOutput {
		t.Fatalf("an answer of another shape = %v, want no_output", err)
	}
}

func TestAllowedKeepsOnlyTheProfilesCategories(t *testing.T) {
	cats := []string{"Salud", "Supermercado"}
	for _, tc := range []struct{ said, want string }{
		{"salud", "Salud"}, {"\tSUPERMERCADO\n", "Supermercado"}, {"Viajes", ""}, {"", ""}, {noCategory, ""},
	} {
		if got := allowed(cats, tc.said); got != tc.want {
			t.Errorf("allowed(%q) = %q, want %q", tc.said, got, tc.want)
		}
	}
}

func TestAIInputBoundsEachEmail(t *testing.T) {
	long := strings.Repeat("ñ", maxEmailText+500)
	in := aiInput([]Message{{From: "a@b.test", Subject: "Compra", Date: day("2026-07-17"), Text: long}, {From: "c@d.test"}})
	if !strings.Contains(in, "### Correo 1\nDe: a@b.test\nAsunto: Compra\nFecha: 2026-07-17") || !strings.Contains(in, "### Correo 2") {
		t.Fatalf("input layout:\n%.200s", in)
	}
	if n := strings.Count(in, "ñ"); n != maxEmailText {
		t.Fatalf("body runes sent = %d, want %d", n, maxEmailText)
	}
}

func TestPrefilter(t *testing.T) {
	acc := &Account{Extra: "netflix, @miempresa.cl"}
	for _, tc := range []struct {
		from, subject string
		want          bool
	}{
		{"alertas@bancochile.cl", "Aviso", true},
		{"no-reply@tienda.test", "Realizaste una compra en Paris", true},
		{"info@netflix.com", "Tu cuenta", true},
		{"rrhh@miempresa.cl", "Hola", true},
		{"news@tienda.test", "Ofertas de la semana", false},
	} {
		if got := wanted(acc, Message{From: tc.from, Subject: tc.subject}); got != tc.want {
			t.Errorf("wanted(%s, %q) = %v, want %v", tc.from, tc.subject, got, tc.want)
		}
	}
	if !wanted(&Account{ReadAll: true}, Message{From: "news@tienda.test", Subject: "Ofertas"}) {
		t.Error("ReadAll still filtered")
	}
}

func TestAIErrorTextExplainsWhatToDo(t *testing.T) {
	for kind, want := range map[ai.Kind]string{
		ai.KindUsageLimit:   "límite de uso de Codex",
		ai.KindSignedOut:    "inicia sesión",
		ai.KindNotInstalled: "Configuración",
		ai.KindServerDown:   "Ollama no está corriendo",
		ai.KindTimeout:      "tardó demasiado",
	} {
		if got := errorText(&ai.Error{Engine: ai.Codex, Kind: kind}); !strings.Contains(got, want) {
			t.Errorf("%s: %q, want it to mention %q", kind, got, want)
		}
	}
}

func TestTestAIEngineChecksTheSampleAnswer(t *testing.T) {
	h := newHarness(t)
	h.ai.answer = func(req ai.Request) string {
		return `{"emails":[{"index":1,"is_purchase":true,"issuer":"banco","movements":[{"date":"2026-12-10","amount":"23990","currency":"CLP","merchant":"FARMACIA DEL BARRIO","card_last_digits":"4321","installments":1,"kind":"gasto","category":"Salud"}]}]}`
	}
	r := h.svc.TestAIEngine(t.Context(), ai.Codex, "gpt-x")
	if r.Error != nil || !r.Data.Correct || r.Data.Amount != "23990" {
		t.Fatalf("TestAIEngine = %+v / %+v", r.Data, r.Error)
	}
	if c, req := h.ai.choices[0], h.ai.calls[0]; c != (ai.Choice{Engine: ai.Codex}) || req.Model != "gpt-x" {
		t.Fatalf("test ran with %+v model %q, want that engine alone", c, req.Model)
	}
	h.ai.fail = &ai.Error{Engine: ai.Codex, Kind: ai.KindSignedOut}
	if r := h.svc.TestAIEngine(t.Context(), ai.Codex, ""); r.Error != nil || r.Data.ErrorKind != ai.KindSignedOut {
		t.Fatalf("TestAIEngine signed out = %+v / %+v", r.Data, r.Error)
	}
	if r := h.svc.TestAIEngine(t.Context(), "gpt", ""); r.Error == nil {
		t.Fatal("TestAIEngine accepted an unknown engine")
	}
}

// TestLiveSampleEmail runs the sample email through every ready engine on this computer. Opt-in
// (APP_FINANCE_AI_LIVE=1): it spends the plans' quota.
func TestLiveSampleEmail(t *testing.T) {
	if os.Getenv("APP_FINANCE_AI_LIVE") != "1" {
		t.Skip("set APP_FINANCE_AI_LIVE=1 to run the installed AI CLIs")
	}
	t.Setenv("HOME", realHome) // TestMain points HOME at a temp folder; the CLIs' sign-in is in the real one
	svc := &Service{ai: ai.NewRegistry()}
	for _, st := range svc.ai.Statuses(t.Context()) {
		if st.State != ai.StateReady {
			t.Logf("%s: %s", st.ID, st.State)
			continue
		}
		t.Run(string(st.ID), func(t *testing.T) {
			start := time.Now()
			r := svc.TestAIEngine(t.Context(), st.ID, "")
			if r.Error != nil || !r.Data.Correct {
				t.Fatalf("%+v / %+v", r.Data, r.Error)
			}
			t.Logf("%s read the sample in %s", st.ID, time.Since(start).Round(time.Millisecond))
		})
	}
}
