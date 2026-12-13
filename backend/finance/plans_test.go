package finance

import (
	"testing"
)

func TestActiveInstallmentPlans(t *testing.T) {
	ctx := t.Context()
	s := newTestService(t)
	card := s.CreateCard(ctx, "Visa", "1000000", 24, "")
	mustOK(t, "card", card.Error)
	mustOK(t, "sillón", s.CreateExpense(ctx, "2026-08-10", "Sillón", "Hogar", "", nil, KindCuotas, "100000", 3).Error)
	mustOK(t, "tele", s.CreateExpense(ctx, "2026-09-05", "Televisor", "Tecnología", "Tienda", &card.Data.ID, KindCuotas, "50000", 12).Error)
	mustOK(t, "one-off", s.CreateExpense(ctx, "2026-09-06", "Super", "Comida", "", nil, KindUnico, "30000", 1).Error)
	gone := s.CreateExpense(ctx, "2026-08-01", "Bicicleta", "Deporte", "", nil, KindCuotas, "20000", 6)
	mustOK(t, "bici", gone.Error)
	mustOK(t, "trash bici", s.DeleteExpense(ctx, gone.Data.ID).Error)

	res := s.ActiveInstallmentPlans(ctx, "2026-08")
	mustOK(t, "ActiveInstallmentPlans", res.Error)
	got := res.Data
	if len(got.Plans) != 2 {
		t.Fatalf("plans = %+v, want the sillón and the televisor (not the one-off nor the trashed one)", got.Plans)
	}
	sillon, tele := got.Plans[0], got.Plans[1]
	if sillon.Description != "Sillón" || sillon.RemainingCount != 2 || sillon.LastPeriod != "2026-10" || sillon.Total != 3 {
		t.Fatalf("sillón = %+v, want 2 cuotas left, ending 2026-10", sillon)
	}
	wantMoney(t, "sillón remaining", sillon.Remaining, "200000")
	wantMoney(t, "sillón monthly", sillon.Monthly, "100000")
	if tele.CardName != "Visa" || tele.Merchant != "Tienda" || tele.RemainingCount != 12 || tele.LastPeriod != "2027-08" {
		t.Fatalf("televisor = %+v, want 12 cuotas on Visa ending 2027-08", tele)
	}
	wantMoney(t, "total remaining", got.Remaining, "800000")
	if len(got.Months) != 12 || got.Months[0].Period != "2026-09" || got.Months[11].Period != "2027-08" {
		t.Fatalf("months = %+v, want 2026-09 to 2027-08", got.Months)
	}
	wantMoney(t, "september", got.Months[0].Amount, "150000")
	wantMoney(t, "october", got.Months[1].Amount, "150000")
	wantMoney(t, "november: the sillón is over", got.Months[2].Amount, "50000")

	// Past the last cuota there is nothing left.
	later := s.ActiveInstallmentPlans(ctx, "2027-08")
	mustOK(t, "later", later.Error)
	if len(later.Data.Plans) != 0 || len(later.Data.Months) != 0 {
		t.Fatalf("after the last cuota = %+v, want nothing", later.Data)
	}
	if bad := s.ActiveInstallmentPlans(ctx, "2026-13"); bad.Error == nil {
		t.Fatal("an invalid month must be rejected")
	}
}
