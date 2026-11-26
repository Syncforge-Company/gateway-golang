package payment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Verifier checks charges and recurrences at the bank (payment.Service for charges, autopay.Service for recurrences).
type Verifier interface {
	VerifyCharge(ctx context.Context, chargeID string) error
	VerifyRecurrence(ctx context.Context, bankRecurrenceID string) error
}

// ChargeHandler is the consumer of the gateway.charges queue: it routes charge.verify
// and recurrence.verify. A notice about something
// the gateway never created will never work: permanent.
func ChargeHandler(v Verifier) rabbitmq.Handler {
	return func(ctx context.Context, _ pgx.Tx, msg rabbitmq.Message) error {
		var body struct {
			ChargeID     string `json:"charge_id"`
			RecurrenceID string `json:"recurrence_id"`
		}
		if err := json.Unmarshal(msg.Body, &body); err != nil {
			return fmt.Errorf("aviso inválido: %w", rabbitmq.ErrPermanent)
		}
		var err error
		switch {
		case msg.RoutingKey == "charge.verify" && body.ChargeID != "":
			err = v.VerifyCharge(ctx, body.ChargeID)
		case msg.RoutingKey == "recurrence.verify" && body.RecurrenceID != "":
			err = v.VerifyRecurrence(ctx, body.RecurrenceID)
		default:
			return fmt.Errorf("aviso sem id ou de tipo %q: %w", msg.RoutingKey, rabbitmq.ErrPermanent)
		}
		if errors.Is(err, utils.ErrUnknownCharge) || errors.Is(err, utils.ErrUnknownRecurrence) {
			return fmt.Errorf("%v: %w", err, rabbitmq.ErrPermanent)
		}
		return err
	}
}
