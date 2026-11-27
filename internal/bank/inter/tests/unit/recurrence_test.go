package unit

import (
	"errors"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// Etapa 1: o Pix Automático do Inter ainda não. Nenhuma recorrência chega ao Inter, e o
// checkout não o oferece.
func TestAutopayNotYetWithInter(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	c := f.client(t, cfg, roots)
	if c.Supports(entities.MethodAutomatic) || !c.Supports(entities.MethodPix) || !c.Supports(entities.MethodBoleto) {
		t.Fatal("formas suportadas erradas")
	}
	checks := map[string]error{}
	_, checks["CreateRecurrence"] = c.CreateRecurrence(ctx, bank.RecurrenceRequest{})
	_, checks["GetRecurrence"] = c.GetRecurrence(ctx, "x")
	checks["CancelRecurrence"] = c.CancelRecurrence(ctx, "x")
	_, checks["ScheduleCharge"] = c.ScheduleCharge(ctx, bank.ScheduleRequest{})
	checks["RetryCharge"] = c.RetryCharge(ctx, "x")
	for name, err := range checks {
		if !errors.Is(err, bank.ErrNotSupported) {
			t.Errorf("%s = %v", name, err)
		}
	}
	if f.tokens.Load() != 0 {
		t.Fatal("chamou o Inter")
	}
	var _ bank.Provider = c
}
