// Package payment is what happens when the bank says something about a charge: the
// webhook only enqueues a check (controller.go), the worker asks the bank's API
// (consumer.go) and the service applies it. The notice's body is never trusted.
package payment

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/application"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Service applies what the bank says about a charge.
type Service struct {
	Pool          *pgxpool.Pool
	Invoices      *invoice.Service
	Subscriptions subscription.Repository
	Autopay       *autopay.Service
	Apps          *application.Service
	Bank          bank.Provider
	Events        *event.Publisher
	Clock         clock.Clock
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, fn)
}

// VerifyCharge checks a charge at the bank and applies what changed. It is what a bank
// notice triggers: the notice's body is never trusted, the bank's API is.
func (s *Service) VerifyCharge(ctx context.Context, chargeID string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		inv, err := s.Invoices.Repo.GetByChargeForUpdate(ctx, tx, chargeID)
		if errors.Is(err, database.ErrNotFound) {
			return fmt.Errorf("%w: %s", utils.ErrUnknownCharge, chargeID)
		}
		if err != nil {
			return err
		}
		ch, err := s.Bank.GetCharge(ctx, chargeID)
		if err != nil {
			return fmt.Errorf("banco: consultar cobrança: %w", err)
		}
		switch ch.Status {
		case bank.ChargePaid:
			return s.applyPayment(ctx, tx, inv, ch)
		case bank.ChargeFailed:
			return s.Autopay.ApplyFailure(ctx, tx, inv)
		}
		return nil
	})
}

// applyPayment marks the invoice paid and moves the subscription. A repeated notice
// changes nothing and publishes nothing.
func (s *Service) applyPayment(ctx context.Context, tx pgx.Tx, inv entities.Invoice, ch bank.Charge) error {
	paidAt := s.now()
	if ch.PaidAt != nil {
		paidAt = *ch.PaidAt
	}
	changed, err := inv.MarkPaid(paidAt)
	if err != nil || !changed {
		return err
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

	var typ string
	switch sub.Status {
	case entities.StatusTrialing, entities.StatusTrialExpired, entities.StatusCanceled:
		typ = "subscription.activated"
		if sub.Status == entities.StatusCanceled {
			typ = "subscription.reactivated"
		}
		// The period starts at the invoice's start (the trial's end, when the first Pix
		// Automático payment came early) or today, whichever is later: a late payment
		// starts a new cycle today.
		start := utils.LocalDate(inv.PeriodStart)
		if today := utils.LocalDate(paidAt); today.After(start) {
			start = today
		}
		if err := sub.Activate(paidAt, start, inv.Plan, inv.Period, inv.AmountCents); err != nil {
			return err
		}
	case entities.StatusActive, entities.StatusPastDue:
		// Renew only with the invoice of the current period; another one (paid twice,
		// or very late) is recorded as paid and moves nothing.
		if utils.LocalDate(inv.PeriodStart).Equal(utils.LocalDate(sub.CurrentPeriodEnd)) {
			if err := sub.Renew(paidAt); err != nil {
				return err
			}
			typ = "subscription.renewed"
		}
	}
	if err := s.Subscriptions.Save(ctx, tx, sub, old); err != nil {
		return err
	}
	if err := s.Events.Publish(ctx, tx, a, "invoice.paid", sub, &inv); err != nil {
		return err
	}
	if typ == "" {
		return nil
	}
	return s.Events.Publish(ctx, tx, a, typ, sub, nil)
}
