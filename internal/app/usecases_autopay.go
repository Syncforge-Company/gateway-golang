package app

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/billing"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
)

// Pix Automático use cases (Task 10 fills these in).

// createRenewal creates the next period's invoice: one-off for now.
func (s *Service) createRenewal(ctx context.Context, tx pgx.Tx, a apps.Application, sub billing.Subscription) error {
	inv := renewalInvoice(a, sub, billing.MethodPix)
	_, err := s.createOneOff(ctx, tx, a, sub, &inv)
	return err
}

// applyFailure handles a failed Pix Automático debit.
func (s *Service) applyFailure(ctx context.Context, tx pgx.Tx, inv billing.Invoice) error {
	return nil
}

// cancelLiveRecurrence cancels the subscription's live recurrence, at the bank and here.
func (s *Service) cancelLiveRecurrence(ctx context.Context, tx pgx.Tx, subID string) error {
	_, err := s.Repo.LiveRecurrenceFor(ctx, tx, subID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// replaceRecurrence swaps the authorized amount after a price change.
func (s *Service) replaceRecurrence(ctx context.Context, tx pgx.Tx, a apps.Application, sub billing.Subscription) (*AutopayAuthorization, error) {
	return nil, nil
}
