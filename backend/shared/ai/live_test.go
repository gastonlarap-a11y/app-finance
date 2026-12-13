package ai

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestLiveEngines runs one invented, anonymized email through every engine this computer has
// ready. Opt-in (APP_FINANCE_AI_LIVE=1): it spends the person's plan quota and needs their
// sign-ins, so CI never runs it.
func TestLiveEngines(t *testing.T) {
	if os.Getenv("APP_FINANCE_AI_LIVE") != "1" {
		t.Skip("set APP_FINANCE_AI_LIVE=1 to run the installed AI CLIs")
	}
	reg := NewRegistry()
	ctx := context.Background()
	request := Request{
		Instructions: "Extrae del correo (llega por stdin) el monto de la compra en pesos chilenos, sin separadores de miles.",
		Input:        "Se realizó una compra por $23.990 en TIENDA DE PRUEBA con tu tarjeta terminada en 0000 el 10/12/2026.",
		Schema:       json.RawMessage(`{"type":"object","additionalProperties":false,"required":["amount"],"properties":{"amount":{"type":"string"}}}`),
	}
	for _, st := range reg.Statuses(ctx) {
		t.Logf("%-7s %-14s %s %s", st.ID, st.State, st.Version, st.Detail)
		if st.State != StateReady {
			continue
		}
		start := time.Now()
		out, err := reg.Engine(st.ID).Extract(ctx, request)
		if err != nil {
			t.Errorf("%s: %v", st.ID, err)
			continue
		}
		// A local model may answer the amount as a number although the schema says string: the
		// caller's validation accepts both, so this check does too.
		var got struct {
			Amount json.Number `json:"amount"`
		}
		if err := json.Unmarshal(out, &got); err != nil || got.Amount.String() != "23990" {
			t.Errorf("%s answered %s", st.ID, out)
		}
		t.Logf("%s → %s in %v", st.ID, out, time.Since(start).Round(time.Millisecond))
	}
}
