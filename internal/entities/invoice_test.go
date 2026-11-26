package entities

import (
	"errors"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func openInvoice(method Method, due time.Time) Invoice {
	return Invoice{ID: "inv-1", ApplicationID: "app-a", SubscriptionID: "sub-1", Plan: "plus", Period: utils.PeriodMonthly,
		AmountCents: 6000, Method: method, DueDate: due, Status: InvoiceOpen}
}

func TestMarkPaidIsIdempotent(t *testing.T) {
	inv := openInvoice(MethodPix, date(2027, 3, 10))
	changed, err := inv.MarkPaid(noonManaus(2027, 3, 9))
	if err != nil || !changed || inv.Status != InvoicePaid || inv.PaidAt == nil {
		t.Fatalf("first MarkPaid: changed=%v err=%v inv=%+v", changed, err, inv)
	}
	changed, err = inv.MarkPaid(noonManaus(2027, 3, 11))
	if err != nil || changed {
		t.Fatalf("second MarkPaid: changed=%v err=%v", changed, err)
	}
}

func TestMarkPaidAfterCancelStillRecords(t *testing.T) {
	// O banco confirmou o dinheiro: uma fatura cancelada que é paga fica registrada como
	// paga, nunca se perde (anti-objetivo "suspender quem pagou").
	inv := openInvoice(MethodBoleto, date(2027, 3, 10))
	inv.Status = InvoiceCanceled
	changed, err := inv.MarkPaid(noonManaus(2027, 3, 20))
	if err != nil || !changed || inv.Status != InvoicePaid {
		t.Fatalf("MarkPaid on canceled: changed=%v err=%v status=%s", changed, err, inv.Status)
	}
}

func TestMarkFailedOnlyAutomaticAndOnce(t *testing.T) {
	pix := openInvoice(MethodPix, date(2027, 3, 10))
	if pix.MarkFailed(noonManaus(2027, 3, 10)) {
		t.Error("MarkFailed on a pix invoice should not change it")
	}
	auto := openInvoice(MethodAutomatic, date(2027, 3, 10))
	if !auto.MarkFailed(noonManaus(2027, 3, 10)) || auto.FailedAt == nil {
		t.Fatal("first MarkFailed should change")
	}
	if auto.MarkFailed(noonManaus(2027, 3, 10)) {
		t.Error("second MarkFailed with a pending failure should not change")
	}
}

func TestRetrySchedule(t *testing.T) {
	due := date(2027, 3, 10)
	failed := func(at time.Time, retries int) Invoice {
		inv := openInvoice(MethodAutomatic, due)
		inv.Retries = retries
		inv.MarkFailed(at)
		return inv
	}

	inv := failed(noonManaus(2027, 3, 10), 0)
	next, ok := inv.NextRetryDate()
	if !ok || !next.Equal(date(2027, 3, 11)) {
		t.Errorf("NextRetryDate = %s %v, want 11/03", next, ok)
	}
	if inv.CanRetry(noonManaus(2027, 3, 10)) {
		t.Error("CanRetry on the failure day should be false")
	}
	if !inv.CanRetry(noonManaus(2027, 3, 11)) {
		t.Error("CanRetry the next day should be true")
	}
	if inv.RetriesExhausted(noonManaus(2027, 3, 11)) {
		t.Error("not exhausted yet")
	}

	three := failed(noonManaus(2027, 3, 13), 3)
	if _, ok := three.NextRetryDate(); ok {
		t.Error("after 3 retries there is no next date")
	}
	if !three.RetriesExhausted(noonManaus(2027, 3, 14)) {
		t.Error("after 3 retries the invoice is exhausted")
	}

	late := failed(noonManaus(2027, 3, 17), 2)
	if _, ok := late.NextRetryDate(); ok {
		t.Error("18/03 is past the 7-day window")
	}
	if !late.RetriesExhausted(noonManaus(2027, 3, 17)) {
		t.Error("failure on 17/03 is exhausted")
	}

	edge := failed(noonManaus(2027, 3, 16), 1)
	if !edge.CanRetry(noonManaus(2027, 3, 17)) {
		t.Error("17/03 is still inside the window")
	}
	if edge.CanRetry(noonManaus(2027, 3, 18)) || !edge.RetriesExhausted(noonManaus(2027, 3, 18)) {
		t.Error("18/03 is past the window: exhausted")
	}
}

func TestStartRetry(t *testing.T) {
	inv := openInvoice(MethodAutomatic, date(2027, 3, 10))
	inv.MarkFailed(noonManaus(2027, 3, 10))
	if err := inv.StartRetry(noonManaus(2027, 3, 10)); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Errorf("StartRetry same day err = %v", err)
	}
	if err := inv.StartRetry(noonManaus(2027, 3, 11)); err != nil {
		t.Fatal(err)
	}
	if inv.Retries != 1 || inv.FailedAt != nil {
		t.Errorf("after StartRetry: %+v", inv)
	}
	if inv.RetriesExhausted(noonManaus(2027, 3, 12)) {
		t.Error("a retry in progress is not exhausted")
	}
}
