package app

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// GetSubscription returns the customer's subscription, invoices and Pix Automático.
func (s *Service) GetSubscription(ctx context.Context, a entities.Application, customerRef string) (SubscriptionView, error) {
	var v SubscriptionView
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadForApp(ctx, tx, a, customerRef)
		if err != nil {
			return err
		}
		invs, err := s.Repo.InvoicesFor(ctx, tx, a.ID, sub.ID)
		if err != nil {
			return err
		}
		autopay, err := s.autopayOf(ctx, tx, sub.ID)
		if err != nil {
			return err
		}
		v = SubscriptionView{Subscription: sub, Invoices: invs, Autopay: autopay}
		return nil
	})
	return v, err
}

// RequestCancel ends the subscription at the end of the paid period.
func (s *Service) RequestCancel(ctx context.Context, a entities.Application, customerRef string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadForApp(ctx, tx, a, customerRef)
		if err != nil {
			return err
		}
		old := sub.Version
		if err := sub.RequestCancel(); err != nil {
			return err
		}
		if err := s.cancelLiveRecurrence(ctx, tx, sub.ID); err != nil {
			return err
		}
		if err := s.save(ctx, tx, sub, old); err != nil {
			return err
		}
		return s.publish(ctx, tx, a, "subscription.cancel_requested", sub, nil)
	})
}

// SetCustomPrice sets a special price that holds on every renewal. On Pix Automático
// the authorized amount is fixed, so the customer must authorize the new one: the
// returned authorization carries the QR (nil when the subscription is not automatic).
func (s *Service) SetCustomPrice(ctx context.Context, a entities.Application, customerRef string, price utils.Cents, period utils.Period) (*AutopayAuthorization, error) {
	var auth *AutopayAuthorization
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadForApp(ctx, tx, a, customerRef)
		if err != nil {
			return err
		}
		old := sub.Version
		sub.SetCustomPrice(price, period)
		auth, err = s.replaceRecurrence(ctx, tx, a, sub)
		if err != nil {
			return err
		}
		if err := s.save(ctx, tx, sub, old); err != nil {
			return err
		}
		return s.publish(ctx, tx, a, "subscription.plan_changed", sub, nil)
	})
	return auth, err
}

// MigrateInput brings a customer who already pays outside the gateway: an active
// subscription, no trial, nothing charged until NextDueDate.
type MigrateInput struct {
	Customer    entities.Customer
	Plan        utils.PlanCode
	Period      utils.Period
	Price       utils.Cents
	Custom      bool
	NextDueDate time.Time
}

// Migrate creates the active subscription of an existing customer.
func (s *Service) Migrate(ctx context.Context, a entities.Application, in MigrateInput) error {
	due := utils.LocalDate(in.NextDueDate)
	sub := entities.Subscription{
		ApplicationID: a.ID, Customer: in.Customer, Plan: in.Plan, Period: in.Period, PriceCents: in.Price,
		CustomPrice: in.Custom, Status: entities.StatusActive, PayMethod: entities.PayInvoice,
		CurrentPeriodEnd: due, AnchorDay: due.Day(), Version: 1,
	}
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := s.Repo.GetSubscriptionForUpdate(ctx, tx, a.ID, in.Customer.Ref); err == nil {
			return ErrAlreadySubscribed
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := s.Repo.InsertSubscription(ctx, tx, &sub); err != nil {
			return err
		}
		return s.publish(ctx, tx, a, "subscription.activated", sub, nil)
	})
}
