package jobs

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// MarkOverdue flags active subscriptions whose one-off invoice passed its due date
// (Pix Automático failures are handled by the retries).
func (s *Service) MarkOverdue(ctx context.Context) error {
	return s.Apps.ForEach(ctx, s.Defaults, func(a entities.Application, _ utils.Policy) error {
		now := s.now()
		invs, err := s.listInvoices(ctx, func(tx pgx.Tx) ([]entities.Invoice, error) {
			return s.Invoices.Repo.OpenDueBefore(ctx, tx, a.ID, utils.LocalDate(now))
		})
		if err != nil {
			return err
		}
		var errs []error
		for _, inv := range invs {
			if inv.Method == entities.MethodAutomatic {
				continue
			}
			errs = append(errs, s.tx(ctx, func(tx pgx.Tx) error {
				sub, err := s.Subscriptions.GetByIDForUpdate(ctx, tx, inv.SubscriptionID)
				if err != nil {
					return err
				}
				old := sub.Version
				if sub.MarkPastDue(now) != nil {
					return nil // not active: nothing to flag
				}
				if err := s.Subscriptions.Save(ctx, tx, sub, old); err != nil {
					return err
				}
				return s.Events.Publish(ctx, tx, a, "subscription.past_due", sub, &inv)
			}))
		}
		return errors.Join(errs...)
	})
}

// CancelOverdue cancels past-due subscriptions after the grace days. The open invoice
// stays payable: paying it late reactivates the subscription (spec: "pagou atrasado").
func (s *Service) CancelOverdue(ctx context.Context) error {
	return s.Apps.ForEach(ctx, s.Defaults, func(a entities.Application, pol utils.Policy) error {
		now := s.now()
		subs, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Subscriptions.PastDueBefore(ctx, tx, a.ID, utils.AddDays(utils.LocalDate(now), -pol.GraceDays))
		})
		if err != nil {
			return err
		}
		return s.eachSub(ctx, subs, func(tx pgx.Tx, sub *entities.Subscription) error {
			old := sub.Version
			if sub.CancelForNonPayment(now) != nil {
				return nil
			}
			if err := s.Autopay.CancelLive(ctx, tx, sub.ID); err != nil {
				return err
			}
			if err := s.Subscriptions.Save(ctx, tx, *sub, old); err != nil {
				return err
			}
			return s.Events.Publish(ctx, tx, a, "subscription.canceled", *sub, nil)
		})
	})
}
