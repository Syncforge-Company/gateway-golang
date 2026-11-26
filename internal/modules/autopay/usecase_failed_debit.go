package autopay

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// ApplyFailure handles a failed Pix Automático debit: the subscription becomes past
// due, and the retries take over.
func (s *Service) ApplyFailure(ctx context.Context, tx pgx.Tx, inv entities.Invoice) error {
	if !inv.MarkFailed(s.now()) {
		return nil
	}
	if err := s.Invoices.Repo.Update(ctx, tx, inv); err != nil {
		return err
	}
	sub, err := s.Subscriptions.GetByIDForUpdate(ctx, tx, inv.SubscriptionID)
	if err != nil {
		return err
	}
	a, err := s.Apps.ByID(ctx, inv.ApplicationID)
	if err != nil {
		return err
	}
	old := sub.Version
	pastDue := sub.MarkPastDue(s.now()) == nil
	if err := s.Subscriptions.Save(ctx, tx, sub, old); err != nil {
		return err
	}
	if err := s.Events.Publish(ctx, tx, a, "invoice.payment_failed", sub, &inv); err != nil {
		return err
	}
	if pastDue {
		return s.Events.Publish(ctx, tx, a, "subscription.past_due", sub, &inv)
	}
	return nil
}

// RetryCharges asks the bank for a new attempt of each failed debit when allowed, and
// cancels the subscriptions whose attempts are over.
func (s *Service) RetryCharges(ctx context.Context) error {
	return s.Apps.ForEach(ctx, s.Defaults, func(a entities.Application, _ utils.Policy) error {
		invs, err := s.listInvoices(ctx, func(tx pgx.Tx) ([]entities.Invoice, error) {
			return s.Invoices.Repo.FailedAutomatic(ctx, tx, a.ID)
		})
		if err != nil {
			return err
		}
		var errs []error
		for _, listed := range invs {
			errs = append(errs, s.tx(ctx, func(tx pgx.Tx) error {
				inv, err := s.Invoices.Repo.GetForUpdate(ctx, tx, listed.ID)
				if err != nil {
					return err
				}
				now := s.now()
				switch {
				case inv.CanRetry(now):
					if err := s.Bank.RetryCharge(ctx, inv.BankChargeID); err != nil {
						return fmt.Errorf("banco: nova tentativa: %w", err)
					}
					if err := inv.StartRetry(now); err != nil {
						return err
					}
					return s.Invoices.Repo.Update(ctx, tx, inv)
				case inv.RetriesExhausted(now):
					return s.cancelForFailedDebits(ctx, tx, a, inv)
				}
				return nil
			}))
		}
		return errors.Join(errs...)
	})
}

// cancelForFailedDebits ends the subscription after the last attempt failed.
func (s *Service) cancelForFailedDebits(ctx context.Context, tx pgx.Tx, a entities.Application, inv entities.Invoice) error {
	inv.Status = entities.InvoiceCanceled
	if err := s.Invoices.Repo.Update(ctx, tx, inv); err != nil {
		return err
	}
	sub, err := s.Subscriptions.GetByIDForUpdate(ctx, tx, inv.SubscriptionID)
	if err != nil {
		return err
	}
	old := sub.Version
	if sub.Status == entities.StatusActive {
		_ = sub.MarkPastDue(s.now())
	}
	if err := sub.CancelForNonPayment(s.now()); err != nil {
		return nil // already canceled
	}
	if err := s.CancelLive(ctx, tx, sub.ID); err != nil {
		return err
	}
	if err := s.Subscriptions.Save(ctx, tx, sub, old); err != nil {
		return err
	}
	return s.Events.Publish(ctx, tx, a, "subscription.canceled", sub, &inv)
}
