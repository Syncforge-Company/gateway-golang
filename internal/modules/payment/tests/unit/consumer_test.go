package unit

import (
	"context"
	"errors"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/modules/payment"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

type fakeVerifier struct{ charges, recs []string }

func (f *fakeVerifier) VerifyCharge(_ context.Context, id string) error {
	f.charges = append(f.charges, id)
	if id == "unknown" {
		return utils.ErrUnknownCharge
	}
	return nil
}
func (f *fakeVerifier) VerifyRecurrence(_ context.Context, id string) error {
	f.recs = append(f.recs, id)
	return nil
}

func TestChargesQueueRoutesRecurrenceVerify(t *testing.T) {
	f := &fakeVerifier{}
	h := payment.ChargeHandler(f)
	_ = h(context.Background(), nil, rabbitmq.Message{RoutingKey: "charge.verify", Body: []byte(`{"charge_id":"c1"}`)})
	_ = h(context.Background(), nil, rabbitmq.Message{RoutingKey: "recurrence.verify", Body: []byte(`{"recurrence_id":"r1"}`)})
	if len(f.charges) != 1 || f.charges[0] != "c1" || len(f.recs) != 1 || f.recs[0] != "r1" {
		t.Fatalf("charges=%v recs=%v", f.charges, f.recs)
	}
	if err := h(context.Background(), nil, rabbitmq.Message{RoutingKey: "charge.verify", Body: []byte(`{"charge_id":"unknown"}`)}); !errors.Is(err, rabbitmq.ErrPermanent) {
		t.Fatalf("unknown charge err = %v", err)
	}
	if err := h(context.Background(), nil, rabbitmq.Message{RoutingKey: "charge.verify", Body: []byte(`{`)}); !errors.Is(err, rabbitmq.ErrPermanent) {
		t.Fatalf("broken body err = %v", err)
	}
}
