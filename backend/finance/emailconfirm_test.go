package finance

import (
	"slices"
	"testing"
)

// Purchase emails confirm themselves with safeguards (StageEmail), and the
// statement or cartola that reports them later completes them, never twice.

func emailBatch(issuer string, items ...ImportCandidate) ImportBatch {
	return ImportBatch{Source: ImportSourceEmail, Issuer: issuer, Items: items}
}

func alert(date, desc, amount, digits, ref string) ImportCandidate {
	return ImportCandidate{Date: date, Description: desc, Amount: amount, CardLastDigits: digits, Reference: ref}
}

func stageEmail(t *testing.T, s *FinanceService, b ImportBatch, opts EmailOptions) EmailStage {
	t.Helper()
	st, err := StageEmail(t.Context(), s.db, 1, b, opts)
	if err != nil {
		t.Fatalf("StageEmail: %v", err)
	}
	return st
}

func onlyExpense(t *testing.T, s *FinanceService) Expense {
	t.Helper()
	var exs []Expense
	if err := s.db.NewSelect().Model(&exs).Where("user_id = 1").Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(exs) != 1 {
		t.Fatalf("expenses = %+v, want exactly one", exs)
	}
	return exs[0]
}

func movimientoOf(t *testing.T, s *FinanceService, period string, expenseID int64) *Movimiento {
	t.Helper()
	sum := s.MonthlySummary(t.Context(), period)
	mustOK(t, "MonthlySummary", sum.Error)
	for i := range sum.Data.Movimientos {
		if sum.Data.Movimientos[i].ExpenseID == expenseID {
			return &sum.Data.Movimientos[i]
		}
	}
	t.Fatalf("no movimiento for expense %d in %s", expenseID, period)
	return nil
}

func TestEmailPurchaseConfirmsItself(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Salud").Error)
	card := s.CreateCard(ctx, "Itaú", "1000000", 24, "4321")
	mustOK(t, "CreateCard", card.Error)

	st := stageEmail(t, s, emailBatch("banco", alert("2026-08-12", "FARMACIA DEL BARRIO", "23990", "4321", "<m1@test>")),
		EmailOptions{Categories: []string{"Salud"}})
	if st.Confirmed != 1 || len(st.Held) != 0 {
		t.Fatalf("stage = %+v, want it confirmed", st)
	}
	ex := onlyExpense(t, s)
	if ex.Description != "FARMACIA DEL BARRIO" || ex.Category != "Salud" || ex.InstallmentAmount.String() != "23990" ||
		ex.CardID == nil || *ex.CardID != card.Data.ID || ex.Date.UTC().Format(dateLayout) != "2026-08-12" {
		t.Fatalf("expense = %+v", ex)
	}
	if mv := movimientoOf(t, s, "2026-08", ex.ID); len(mv.References) != 0 || !mv.FromEmail {
		t.Fatalf("movimiento = %+v: want it marked from email, and the Message-ID is no bank code", mv)
	}
	if n := len(mustList(t, s, ImportPendiente)); n != 0 {
		t.Fatalf("pending = %d, want none", n)
	}
	if conf := mustList(t, s, ImportConfirmado); len(conf) != 1 || conf[0].ExpenseID == nil || *conf[0].ExpenseID != ex.ID {
		t.Fatalf("confirmed items = %+v, want the email linked to its expense (undo = trash)", conf)
	}
	// The same email again (a resync) adds nothing.
	if again := stageEmail(t, s, emailBatch("banco", alert("2026-08-12", "FARMACIA DEL BARRIO", "23990", "4321", "<m1@test>")),
		EmailOptions{Categories: []string{"Salud"}}); again.Duplicates != 1 || again.Confirmed != 0 {
		t.Fatalf("again = %+v", again)
	}
}

func TestEmailLearnedRuleWinsOverTheAI(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Salud").Error)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Farmacia").Error)
	if err := saveMerchantRule(ctx, s.db, &MerchantRule{UserID: 1, Pattern: "farmacia del", Merchant: "Farmacia Barrio", Category: "Farmacia"}); err != nil {
		t.Fatal(err)
	}
	stageEmail(t, s, emailBatch("banco", alert("2026-08-12", "FARMACIA DEL BARRIO", "23990", "", "<m1@test>")),
		EmailOptions{Categories: []string{"Salud"}})
	if ex := onlyExpense(t, s); ex.Category != "Farmacia" || ex.Merchant != "Farmacia Barrio" || ex.CardID != nil {
		t.Fatalf("expense = %+v, want the user's rule (and no card: none was named)", ex)
	}
}

func TestEmailSafeguardsLeaveItemsForReview(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Salud").Error)
	opts := EmailOptions{Categories: []string{"Salud"}}
	cases := []struct {
		name string
		c    ImportCandidate
		opts EmailOptions
		want string
	}{
		{"credit", ImportCandidate{Date: "2026-08-01", Description: "DEVOLUCION", Amount: "1000", Kind: ImportKindCredit, Reference: "<a>"}, opts, HoldCredit},
		{"dollars", ImportCandidate{Date: "2026-08-02", Description: "STEAM", Amount: "12.5", Currency: "USD", Reference: "<b>"}, opts, HoldCurrency},
		{"cuotas", ImportCandidate{Date: "2026-08-03", Description: "TV", Amount: "300000", InstallmentsTotal: 6, Reference: "<c>"}, opts, HoldCuotas},
		{"no category", ImportCandidate{Date: "2026-08-04", Description: "TIENDA X", Amount: "4000", Reference: "<d>"}, EmailOptions{Categories: []string{""}}, HoldCategory},
		{"review all", ImportCandidate{Date: "2026-08-05", Description: "TIENDA Y", Amount: "5000", Reference: "<e>"}, EmailOptions{Categories: []string{"Salud"}, ReviewAll: true}, HoldReview},
	}
	for _, tc := range cases {
		st := stageEmail(t, s, emailBatch("banco", tc.c), tc.opts)
		if st.Held[tc.want] != 1 || st.Confirmed+st.Merged != 0 {
			t.Errorf("%s: stage = %+v, want held for %q", tc.name, st, tc.want)
		}
	}
	if n := len(mustList(t, s, ImportPendiente)); n != len(cases) {
		t.Fatalf("pending = %d, want %d", n, len(cases))
	}
	count, err := s.db.NewSelect().Model((*Expense)(nil)).Count(ctx)
	if err != nil || count != 0 {
		t.Fatalf("expenses = %d, %v; want none", count, err)
	}
}

func TestStoreReceiptAndBankAlertAreNotTwoExpenses(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Ropa").Error)
	opts := EmailOptions{Categories: []string{"Ropa"}}
	// The store's receipt names the store; the bank's alert, the next day, its descriptor.
	if st := stageEmail(t, s, emailBatch("paris", alert("2026-08-12", "Paris Parque Arauco", "29990", "", "<tienda@test>")), opts); st.Confirmed != 1 {
		t.Fatalf("receipt = %+v", st)
	}
	st := stageEmail(t, s, emailBatch("banco", alert("2026-08-13", "CENCOSUD RETAIL", "29990", "4321", "<banco@test>")), opts)
	if st.Held[HoldTwin] != 1 {
		t.Fatalf("alert = %+v, want held as the receipt's twin", st)
	}
	onlyExpense(t, s)
	pend := mustList(t, s, ImportPendiente)
	if len(pend) != 1 || pend[0].DuplicateItemID == nil {
		t.Fatalf("pending = %+v, want the alert flagged as a possible duplicate of the receipt", pend)
	}
}

// A store's total and the payment app's charge for it may differ by a few pesos (Mercado Pago's
// cuotas round the total): still one purchase. A clearly different amount is another purchase.
func TestStoreTotalAndPaymentAFewPesosApartAreTwins(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Hogar").Error)
	opts := EmailOptions{Categories: []string{"Hogar"}}
	if st := stageEmail(t, s, emailBatch("tienda", alert("2026-08-20", "TIENDA HOGAR", "1250013", "", "<tienda@test>")), opts); st.Confirmed != 1 {
		t.Fatalf("store receipt = %+v", st)
	}
	st := stageEmail(t, s, emailBatch("pagos", alert("2026-08-20", "TIENDA HOGAR", "1249998", "4321", "<pagos@test>")), opts)
	if st.Held[HoldTwin] != 1 {
		t.Fatalf("payment = %+v, want held as the receipt's twin", st)
	}
	pend := mustList(t, s, ImportPendiente)
	if len(pend) != 1 || pend[0].DuplicateItemID == nil {
		t.Fatalf("pending = %+v, want the payment flagged as a possible duplicate", pend)
	}
	// 12 % apart: not the same purchase, nothing flagged.
	if st := stageEmail(t, s, emailBatch("pagos", alert("2026-08-20", "TIENDA HOGAR", "1100000", "", "<otra@test>")), opts); st.Confirmed != 1 {
		t.Fatalf("another purchase = %+v, want it confirmed", st)
	}
}

func TestNearAmountAllowsHalfAPercent(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1250013", "1249998", true},
		{"10000", "10050", true},
		{"10000", "10051", false},
		{"23990", "23990", true},
		{"1100000", "1250013", false},
	} {
		if got := nearAmount(dec(t, c.a), dec(t, c.b)); got != c.want {
			t.Errorf("nearAmount(%s, %s) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestEmailCompletesTheExpenseEnteredByHand(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Salud").Error)
	card := s.CreateCard(ctx, "Itaú", "1000000", 24, "4321")
	mustOK(t, "CreateCard", card.Error)
	manual := s.CreateExpense(ctx, "2026-08-10", "Remedios", "Salud", "", nil, KindUnico, "23990", 1)
	mustOK(t, "CreateExpense", manual.Error)

	st := stageEmail(t, s, emailBatch("banco", alert("2026-08-12", "FARMACIA DEL BARRIO", "23990", "4321", "<m1@test>")),
		EmailOptions{Categories: []string{"Salud"}})
	if st.Merged != 1 {
		t.Fatalf("stage = %+v, want merged into the expense typed by hand", st)
	}
	ex := onlyExpense(t, s)
	if !movimientoOf(t, s, "2026-08", ex.ID).FromEmail {
		t.Fatal("a hand-typed expense completed by an email should be marked from email")
	}
	if ex.ID != manual.Data.ID || ex.Description != "Remedios" || ex.BankDescription != "FARMACIA DEL BARRIO" ||
		ex.Date.UTC().Format(dateLayout) != "2026-08-12" || ex.CardID == nil || *ex.CardID != card.Data.ID {
		t.Fatalf("expense = %+v, want the user's words, the alert's date and card", ex)
	}

	// Two expenses typed by hand that both look like it: the user picks.
	mustOK(t, "CreateExpense", s.CreateExpense(ctx, "2026-08-20", "Pan", "Salud", "", nil, KindUnico, "1500", 1).Error)
	mustOK(t, "CreateExpense", s.CreateExpense(ctx, "2026-08-21", "Pan otra vez", "Salud", "", nil, KindUnico, "1500", 1).Error)
	if st := stageEmail(t, s, emailBatch("banco", alert("2026-08-21", "PANADERIA", "1500", "", "<m2@test>")),
		EmailOptions{Categories: []string{"Salud"}}); st.Held[HoldAmbiguous] != 1 {
		t.Fatalf("stage = %+v, want held: two expenses look like it", st)
	}
}

func TestCardStatementCompletesAnEmailExpenseWithoutDuplicating(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Transporte").Error)
	card := s.CreateCard(ctx, "Itaú", "1000000", 24, "4321")
	mustOK(t, "CreateCard", card.Error)
	// A receipt names no card.
	stageEmail(t, s, emailBatch("uber", alert("2026-08-12", "Uber viaje", "2340", "", "<uber@test>")),
		EmailOptions{Categories: []string{"Transporte"}})
	before := onlyExpense(t, s)

	got := importStatement(t, s, taxiStatement()) // TAXI VIAJE 2.340 on 2026-08-12, card 4321
	if got.Added != 0 || got.Reconciled != 1 {
		t.Fatalf("statement = %+v, want its line reconciled with the email", got)
	}
	ex := onlyExpense(t, s)
	if ex.ID != before.ID || ex.Description != "Uber viaje" || ex.Category != "Transporte" ||
		ex.BankDescription != "TAXI VIAJE" || ex.CardID == nil || *ex.CardID != card.Data.ID {
		t.Fatalf("expense = %+v, want it completed: the statement's card and descriptor, the user's words", ex)
	}
	if n := len(mustList(t, s, ImportPendiente)); n != 0 {
		t.Fatalf("pending = %d, want nothing to review", n)
	}
	mv := movimientoOf(t, s, "2026-08", ex.ID)
	if !slices.Equal(mv.References, []string{"1308 33333333"}) {
		t.Fatalf("references = %v, want the statement's code", mv.References)
	}
}

func TestCardStatementLinksAnEmailExpenseOnItsCard(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Transporte").Error)
	mustOK(t, "CreateCard", s.CreateCard(ctx, "Itaú", "1000000", 24, "4321").Error)
	stageEmail(t, s, emailBatch("banco", alert("2026-08-12", "UBER", "2340", "4321", "<alerta@test>")),
		EmailOptions{Categories: []string{"Transporte"}})

	got := importStatement(t, s, taxiStatement())
	if got.Added != 0 || got.LinkedInstallments != 1 {
		t.Fatalf("statement = %+v, want the line linked to the email's expense", got)
	}
	if ex := onlyExpense(t, s); ex.BankDescription != "TAXI VIAJE" || ex.Description != "UBER" {
		t.Fatalf("expense = %+v, want the bank's descriptor learned", ex)
	}
}

func TestCartolaCompletesAnEmailExpense(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Supermercado").Error)
	stageEmail(t, s, emailBatch("mercadopago", alert("2026-08-12", "Lider Express", "15990", "", "<mp@test>")),
		EmailOptions{Categories: []string{"Supermercado"}})

	r := s.StageImport(ctx, ImportBatch{Source: ImportSourceCSV, Issuer: "bancochile", Items: []ImportCandidate{
		{Date: "2026-08-13", Description: "COMPRA LIDER EXP 123", Amount: "15990", Reference: "998877"},
	}})
	mustOK(t, "StageImport", r.Error)
	if r.Data.Reconciled != 1 || r.Data.Added != 0 {
		t.Fatalf("cartola = %+v, want its line reconciled with the email", r.Data)
	}
	ex := onlyExpense(t, s)
	if ex.Date.UTC().Format(dateLayout) != "2026-08-13" || ex.BankDescription != "COMPRA LIDER EXP 123" || ex.Description != "Lider Express" {
		t.Fatalf("expense = %+v, want the bank's date and descriptor, the email's words", ex)
	}
	if mv := movimientoOf(t, s, "2026-08", ex.ID); !slices.Equal(mv.References, []string{"998877"}) {
		t.Fatalf("references = %v, want the cartola's code", mv.References)
	}
}

func TestStageEmailIsPerProfile(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Salud").Error)
	// Profile 2 typed the same purchase by hand: profile 1's email must not touch it.
	if _, err := s.db.NewInsert().Model(&Expense{UserID: 2, Description: "ajeno", Category: "Salud", Kind: KindUnico,
		InstallmentAmount: dec(t, "23990"), InstallmentsTotal: 1, Currency: CurrencyCLP, Date: d(2026, 8, 12)}).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	st := stageEmail(t, s, emailBatch("banco", alert("2026-08-12", "FARMACIA", "23990", "", "<m1@test>")),
		EmailOptions{Categories: []string{"Salud"}})
	if st.Confirmed != 1 || st.Merged != 0 {
		t.Fatalf("stage = %+v, want a new expense for profile 1, not a merge into profile 2's", st)
	}
	// Profile 2's expense is not marked from email by profile 1's item.
	var ajeno Expense
	if err := s.db.NewSelect().Model(&ajeno).Where("user_id = 2").Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := s.fromEmail(ctx, 2, []int64{ajeno.ID}); err != nil || got[ajeno.ID] {
		t.Fatalf("fromEmail(profile 2) = %v, %v", got, err)
	}
	if names, err := CategoryNames(ctx, s.db, 2); err != nil || len(names) != 0 {
		t.Fatalf("profile 2's categories = %v, %v; want none of profile 1's", names, err)
	}
}

func TestHandTypedExpenseIsNotMarkedFromEmail(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	r := s.CreateExpense(ctx, "2026-08-10", "Pan", "", "", nil, KindUnico, "1500", 1)
	mustOK(t, "CreateExpense", r.Error)
	if movimientoOf(t, s, "2026-08", r.Data.ID).FromEmail {
		t.Fatal("an expense typed by hand is not from email")
	}
}

func TestHeldEmailKeepsTheAIsCategoryForTheInbox(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	salud := s.CreateCategory(ctx, "Salud")
	mustOK(t, "CreateCategory", salud.Error)
	mustOK(t, "CreateCategory", s.CreateCategory(ctx, "Hogar").Error)

	// «Revisar todo» leaves both in the inbox; the AI named a real category for
	// the first and an invented one for the second.
	stageEmail(t, s, emailBatch("banco",
		alert("2026-08-12", "FARMACIA DEL BARRIO", "23990", "", "<m1@test>"),
		alert("2026-08-13", "TIENDA RARA", "5000", "", "<m1@test>#2"),
	), EmailOptions{Categories: []string{" salud ", "Inventada"}, ReviewAll: true})
	byDesc := func() map[string]ImportItemView {
		out := map[string]ImportItemView{}
		for _, v := range mustList(t, s, ImportPendiente) {
			out[v.Description] = v
		}
		return out
	}
	got := byDesc()
	if v := got["FARMACIA DEL BARRIO"]; v.AICategory != "Salud" || v.SuggestedCategory != "Salud" {
		t.Fatalf("farmacia = %+v, want the AI's category kept as the profile writes it and offered", v)
	}
	if v := got["TIENDA RARA"]; v.AICategory != "" || v.SuggestedCategory != "" {
		t.Fatalf("tienda = %+v, want a category the profile lacks never kept", v)
	}

	// A rename follows; a learned rule wins; a trashed category is no longer offered.
	mustOK(t, "UpdateCategory", s.UpdateCategory(ctx, salud.Data.ID, "Salud y farmacia").Error)
	if v := byDesc()["FARMACIA DEL BARRIO"]; v.SuggestedCategory != "Salud y farmacia" {
		t.Fatalf("after rename = %+v", v)
	}
	if err := saveMerchantRule(ctx, s.db, &MerchantRule{UserID: 1, Pattern: "farmacia del", Merchant: "Farmacia Barrio", Category: "Hogar"}); err != nil {
		t.Fatal(err)
	}
	if v := byDesc()["FARMACIA DEL BARRIO"]; v.SuggestedCategory != "Hogar" {
		t.Fatalf("with a rule = %+v, want the rule's category", v)
	}
	if _, err := s.db.NewDelete().Model((*MerchantRule)(nil)).Where("user_id = 1").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	mustOK(t, "DeleteCategory", s.DeleteCategory(ctx, salud.Data.ID).Error)
	if v := byDesc()["FARMACIA DEL BARRIO"]; v.SuggestedCategory != "" {
		t.Fatalf("after trashing the category = %+v, want nothing offered", v)
	}
}
