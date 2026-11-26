package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/billing"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
)

// SubscribeInput is a customer subscribing: the application sends the plan, the
// period and the price (the gateway has no price table).
type SubscribeInput struct {
	Customer billing.Customer
	Plan     billing.PlanCode
	Period   billing.Period
	Price    billing.Cents
	Method   billing.Method // pix or boleto (the automatic path is SubscribeAutomatic)
}

// loadOrCreate locks the customer's subscription, creating it (already past any
// trial) when the customer is new.
func (s *Service) loadOrCreate(ctx context.Context, tx pgx.Tx, a apps.Application, c billing.Customer, plan billing.PlanCode) (billing.Subscription, error) {
	sub, err := s.Repo.GetSubscriptionForUpdate(ctx, tx, a.ID, c.Ref)
	if errors.Is(err, store.ErrNotFound) {
		sub = billing.NewWithoutTrial(a.ID, c, plan, s.now())
		err = s.Repo.InsertSubscription(ctx, tx, &sub)
	}
	return sub, err
}

// Subscribe creates a one-off invoice due today and its charge at the bank. If an
// invoice is already open, it is returned instead of a second one.
func (s *Service) Subscribe(ctx context.Context, a apps.Application, in SubscribeInput) (billing.Invoice, bank.Charge, error) {
	var inv billing.Invoice
	var ch bank.Charge
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadOrCreate(ctx, tx, a, in.Customer, in.Plan)
		if err != nil {
			return err
		}
		if sub.Status == billing.StatusActive {
			return billing.ErrInvalidTransition
		}
		if open, err := s.Repo.OpenInvoiceFor(ctx, tx, sub.ID); err == nil {
			inv, ch = open, chargeOf(open)
			return nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		today := billing.LocalDate(s.now())
		inv = billing.Invoice{
			ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: in.Plan, Period: in.Period, AmountCents: in.Price,
			Method: in.Method, DueDate: today, PeriodStart: today, PeriodEnd: billing.NextDueDate(today, in.Period, today.Day()),
			Status: billing.InvoiceOpen,
		}
		ch, err = s.createOneOff(ctx, tx, a, sub, &inv)
		return err
	})
	return inv, ch, err
}

// createOneOff saves a one-off invoice, creates its charge at the bank and publishes
// invoice.created. The bank call runs inside the transaction: if it fails, nothing is saved.
func (s *Service) createOneOff(ctx context.Context, tx pgx.Tx, a apps.Application, sub billing.Subscription, inv *billing.Invoice) (bank.Charge, error) {
	if err := s.Repo.InsertInvoice(ctx, tx, inv); err != nil {
		return bank.Charge{}, err
	}
	ch, err := s.Bank.CreateCharge(ctx, bank.ChargeRequest{
		InvoiceID: inv.ID, Amount: inv.AmountCents, DueDate: inv.DueDate, Method: inv.Method,
		Description: fmt.Sprintf("%s - %s %s", a.Name, inv.Plan, inv.Period),
		Payer:       bank.Payer{Name: sub.Customer.Name, Document: sub.Customer.Document, Email: sub.Customer.Email},
	})
	if err != nil {
		return bank.Charge{}, fmt.Errorf("banco: criar cobrança: %w", err)
	}
	inv.BankChargeID, inv.PixCopyPaste, inv.BoletoLine, inv.BoletoURL = ch.ID, ch.PixCopyPaste, ch.BoletoLine, ch.BoletoURL
	if err := s.Repo.UpdateInvoice(ctx, tx, *inv); err != nil {
		return bank.Charge{}, err
	}
	return ch, s.publish(ctx, tx, a, "invoice.created", sub, inv)
}

// VerifyCharge checks a charge at the bank and applies what changed. It is what a bank
// notice triggers: the notice's body is never trusted, the bank's API is.
func (s *Service) VerifyCharge(ctx context.Context, chargeID string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		inv, err := s.Repo.GetInvoiceByChargeForUpdate(ctx, tx, chargeID)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: %s", ErrUnknownCharge, chargeID)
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
			return s.applyFailure(ctx, tx, inv)
		}
		return nil
	})
}

// applyPayment marks the invoice paid and moves the subscription. A repeated notice
// changes nothing and publishes nothing.
func (s *Service) applyPayment(ctx context.Context, tx pgx.Tx, inv billing.Invoice, ch bank.Charge) error {
	paidAt := s.now()
	if ch.PaidAt != nil {
		paidAt = *ch.PaidAt
	}
	changed, err := inv.MarkPaid(paidAt)
	if err != nil || !changed {
		return err
	}
	if err := s.Repo.UpdateInvoice(ctx, tx, inv); err != nil {
		return err
	}
	sub, err := s.Repo.GetSubscriptionByIDForUpdate(ctx, tx, inv.SubscriptionID)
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
	case billing.StatusTrialing, billing.StatusTrialExpired, billing.StatusCanceled:
		typ = "subscription.activated"
		if sub.Status == billing.StatusCanceled {
			typ = "subscription.reactivated"
		}
		// The period starts at the invoice's start (the trial's end, when the first Pix
		// Automático payment came early) or today, whichever is later: a late payment
		// starts a new cycle today.
		start := billing.LocalDate(inv.PeriodStart)
		if today := billing.LocalDate(paidAt); today.After(start) {
			start = today
		}
		if err := sub.Activate(paidAt, start, inv.Plan, inv.Period, inv.AmountCents); err != nil {
			return err
		}
	case billing.StatusActive, billing.StatusPastDue:
		// Renew only with the invoice of the current period; another one (paid twice,
		// or very late) is recorded as paid and moves nothing.
		if billing.LocalDate(inv.PeriodStart).Equal(billing.LocalDate(sub.CurrentPeriodEnd)) {
			if err := sub.Renew(paidAt); err != nil {
				return err
			}
			typ = "subscription.renewed"
		}
	}
	if err := s.save(ctx, tx, sub, old); err != nil {
		return err
	}
	if err := s.publish(ctx, tx, a, "invoice.paid", sub, &inv); err != nil {
		return err
	}
	if typ == "" {
		return nil
	}
	return s.publish(ctx, tx, a, typ, sub, nil)
}
