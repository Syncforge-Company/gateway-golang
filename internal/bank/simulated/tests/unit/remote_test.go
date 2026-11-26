package unit

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func TestClientTalksToHandler(t *testing.T) {
	b, clk, _ := newBank(day(3, 5))
	srv := httptest.NewServer(simulated.Handler(b))
	defer srv.Close()
	var p bank.Provider = &simulated.Client{BaseURL: srv.URL}

	c, err := p.CreateCharge(ctx, bank.ChargeRequest{InvoiceID: "inv-1", Amount: 6000, DueDate: day(3, 5), Method: entities.MethodBoleto, Payer: payer})
	if err != nil || c.Status != bank.ChargePending || c.BoletoLine == "" {
		t.Fatalf("CreateCharge = %+v, %v", c, err)
	}
	_ = b.Pay(c.ID, day(3, 5))
	got, err := p.GetCharge(ctx, c.ID)
	if err != nil || got.Status != bank.ChargePaid || got.PaidAt == nil {
		t.Fatalf("GetCharge = %+v, %v", got, err)
	}
	if _, err := p.GetCharge(ctx, "nope"); !errors.Is(err, bank.ErrNotFound) {
		t.Fatalf("unknown charge err = %v", err)
	}

	r, err := p.CreateRecurrence(ctx, bank.RecurrenceRequest{RecurrenceID: "rec-x", Amount: 6000, Period: utils.PeriodMonthly, FirstDueDate: day(3, 15)})
	if err != nil || r.Status != bank.RecurrencePending || r.AuthorizationQR == "" {
		t.Fatalf("CreateRecurrence = %+v, %v", r, err)
	}
	if _, err := p.ScheduleCharge(ctx, bank.ScheduleRequest{RecurrenceID: r.ID, InvoiceID: "inv-2", Amount: 6000, DueDate: day(3, 15)}); !errors.Is(err, bank.ErrNotAuthorized) {
		t.Fatalf("schedule on pending err = %v", err)
	}
	_ = b.Authorize(r.ID)
	if _, err := p.ScheduleCharge(ctx, bank.ScheduleRequest{RecurrenceID: r.ID, InvoiceID: "inv-2", Amount: 6000, DueDate: day(3, 6)}); !errors.Is(err, bank.ErrOutsideWindow) {
		t.Fatalf("schedule outside window err = %v", err)
	}
	sc, err := p.ScheduleCharge(ctx, bank.ScheduleRequest{RecurrenceID: r.ID, InvoiceID: "inv-2", Amount: 6000, DueDate: day(3, 10)})
	if err != nil {
		t.Fatal(err)
	}
	clk.Set(day(3, 10))
	_ = b.FailInsufficientFunds(sc.ID)
	if err := p.RetryCharge(ctx, sc.ID); !errors.Is(err, bank.ErrRetryNotAllowed) {
		t.Fatalf("same-day retry err = %v", err)
	}
	if err := p.CancelRecurrence(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := p.GetRecurrence(ctx, r.ID); got.Status != bank.RecurrenceCanceled {
		t.Fatalf("recurrence = %s", got.Status)
	}
	if err := p.CancelCharge(ctx, c.ID); err == nil {
		t.Fatal("canceled a paid charge")
	}
}
