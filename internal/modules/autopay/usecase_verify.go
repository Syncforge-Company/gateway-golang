package autopay

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// VerifyRecurrence checks a recurrence at the bank and applies what changed. A
// repeated notice changes nothing and publishes nothing.
func (s *Service) VerifyRecurrence(ctx context.Context, bankRecurrenceID string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		rec, err := s.Repo.GetByBankIDForUpdate(ctx, tx, bankRecurrenceID)
		if errors.Is(err, database.ErrNotFound) {
			return fmt.Errorf("%w: %s", utils.ErrUnknownRecurrence, bankRecurrenceID)
		}
		if err != nil {
			return err
		}
		br, err := s.Bank.GetRecurrence(ctx, bankRecurrenceID)
		if err != nil {
			return fmt.Errorf("banco: consultar recorrência: %w", err)
		}
		now := s.now()
		var changed bool
		switch br.Status {
		case bank.RecurrenceAuthorized:
			changed, err = rec.Authorize(now)
		case bank.RecurrenceDeclined:
			changed, err = rec.Decline(now)
		case bank.RecurrenceRevoked:
			changed, err = rec.Revoke(now)
		case bank.RecurrenceCanceled:
			if rec.Live() {
				changed, err = rec.Cancel(now)
			}
		}
		if errors.Is(err, utils.ErrInvalidTransition) {
			return nil // the bank is behind ours (we already ended it): nothing to apply
		}
		if err != nil || !changed {
			return err
		}
		if err := s.Repo.Update(ctx, tx, rec); err != nil {
			return err
		}
		return s.applyRecurrence(ctx, tx, rec)
	})
}

// applyRecurrence moves the subscription after the recurrence changed.
func (s *Service) applyRecurrence(ctx context.Context, tx pgx.Tx, rec entities.Recurrence) error {
	sub, err := s.Subscriptions.GetByIDForUpdate(ctx, tx, rec.SubscriptionID)
	if err != nil {
		return err
	}
	a, err := s.Apps.ByID(ctx, rec.ApplicationID)
	if err != nil {
		return err
	}
	old := sub.Version
	var events []string

	switch rec.Status {
	case entities.RecurrenceAuthorized:
		events = append(events, "subscription.autopay_authorized")
		if sub.Status == entities.StatusTrialing && !rec.PayFirstNow {
			if err := sub.ActivateUntil(rec.FirstDueDate, rec.Plan, rec.Period, rec.AmountCents); err != nil {
				return err
			}
			events = append(events, "subscription.activated")
		}
		sub.SetPayMethod(entities.PayAutomatic)
	case entities.RecurrenceDeclined:
		events = append(events, "subscription.autopay_declined")
		if rec.PayFirstNow {
			if err := s.Invoices.CancelOpenAutomatic(ctx, tx, sub.ID); err != nil {
				return err
			}
		}
	case entities.RecurrenceRevoked:
		events = append(events, "subscription.autopay_revoked")
		switch sub.Status {
		case entities.StatusActive:
			if !sub.CancelAtPeriodEnd {
				if err := sub.RequestCancel(); err != nil {
					return err
				}
				events = append(events, "subscription.cancel_requested")
			}
		case entities.StatusPastDue:
			if err := sub.CancelForNonPayment(s.now()); err != nil {
				return err
			}
			events = append(events, "subscription.canceled")
		}
		if err := s.Invoices.CancelOpenAutomatic(ctx, tx, sub.ID); err != nil {
			return err
		}
	default:
		return nil
	}

	if err := s.Subscriptions.Save(ctx, tx, sub, old); err != nil {
		return err
	}
	for _, typ := range events {
		if err := s.Events.Publish(ctx, tx, a, typ, sub, nil); err != nil {
			return err
		}
	}
	return nil
}
