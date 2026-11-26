package autopay

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// ChangePayMethod switches an active subscription between Pix Automático and one-off
// invoices, from the next period on.
func (s *Service) ChangePayMethod(ctx context.Context, a entities.Application, customerRef string, to entities.PayMethod) (*Authorization, error) {
	var auth *Authorization
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadForApp(ctx, tx, a, customerRef)
		if err != nil {
			return err
		}
		if sub.Status != entities.StatusActive {
			return utils.ErrInvalidTransition
		}
		switch to {
		case entities.PayAutomatic:
			live, ok, err := s.Live(ctx, tx, sub.ID)
			if err != nil {
				return err
			}
			if ok && live.Status == entities.RecurrenceAuthorized {
				return utils.ErrAlreadyAutomatic
			}
			var got Authorization
			if ok {
				got, err = s.pendingAuthorization(ctx, tx, live)
			} else {
				got, err = s.newRecurrence(ctx, tx, a, sub, sub.Plan, sub.Period, sub.PriceCents, entities.PlanAutopay(sub, sub.Period, s.now()))
			}
			auth = &got
			return err
		case entities.PayInvoice:
			if err := s.CancelLive(ctx, tx, sub.ID); err != nil {
				return err
			}
			old := sub.Version
			sub.SetPayMethod(entities.PayInvoice)
			if err := s.Subscriptions.Save(ctx, tx, sub, old); err != nil {
				return err
			}
			return s.Events.Publish(ctx, tx, a, "subscription.payment_method_changed", sub, nil)
		}
		return fmt.Errorf("forma de pagamento inválida: %q", to)
	})
	return auth, err
}
