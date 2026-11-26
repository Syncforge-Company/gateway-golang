package app

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/billing"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
)

// Event is what goes to the outbox and, from there, to the application and the e-mails.
// ApplicationID serves the worker; the application reads Application (its slug).
type Event struct {
	EventID       string               `json:"event_id"`
	Type          string               `json:"type"`
	OccurredAt    time.Time            `json:"occurred_at"`
	ApplicationID string               `json:"application_id"`
	Application   string               `json:"application"`
	CustomerRef   string               `json:"customer_ref"`
	Version       int64                `json:"version"`
	Subscription  SubscriptionSnapshot `json:"subscription"`
	Invoice       *InvoiceSnapshot     `json:"invoice,omitempty"`
}

// SubscriptionSnapshot is the subscription as the application mirrors it.
type SubscriptionSnapshot struct {
	Status            string           `json:"status"`
	Plan              string           `json:"plan"`
	Period            string           `json:"period"`
	PriceCents        int64            `json:"price_cents"`
	CustomPrice       bool             `json:"custom_price"`
	CurrentPeriodEnd  *time.Time       `json:"current_period_end"`
	TrialEndsAt       *time.Time       `json:"trial_ends_at"`
	CancelAtPeriodEnd bool             `json:"cancel_at_period_end"`
	PayMethod         string           `json:"pay_method"`
	Autopay           *AutopaySnapshot `json:"autopay"`
}

// AutopaySnapshot is the subscription's Pix Automático authorization.
type AutopaySnapshot struct {
	Status       string    `json:"status"`
	FirstDueDate time.Time `json:"first_due_date"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// InvoiceSnapshot is one invoice, with what the customer pays with.
type InvoiceSnapshot struct {
	ID            string     `json:"id"`
	AmountCents   int64      `json:"amount_cents"`
	DueDate       time.Time  `json:"due_date"`
	Method        string     `json:"method"`
	Status        string     `json:"status"`
	BankChargeID  string     `json:"bank_charge_id,omitempty"`
	PixCopyPaste  string     `json:"pix_copy_paste,omitempty"`
	BoletoLine    string     `json:"boleto_line,omitempty"`
	BoletoURL     string     `json:"boleto_url,omitempty"`
	Retries       int        `json:"retries"`
	NextRetryDate *time.Time `json:"next_retry_date"`
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// SnapshotOf describes a subscription for an event or an API answer.
func SnapshotOf(sub billing.Subscription, autopay *billing.Recurrence) SubscriptionSnapshot {
	snap := SubscriptionSnapshot{
		Status: string(sub.Status), Plan: string(sub.Plan), Period: string(sub.Period), PriceCents: int64(sub.PriceCents),
		CustomPrice: sub.CustomPrice, CurrentPeriodEnd: timePtr(sub.CurrentPeriodEnd), TrialEndsAt: timePtr(sub.TrialEndsAt),
		CancelAtPeriodEnd: sub.CancelAtPeriodEnd, PayMethod: string(sub.PayMethod),
	}
	if autopay != nil {
		snap.Autopay = &AutopaySnapshot{Status: string(autopay.Status), FirstDueDate: autopay.FirstDueDate, ExpiresAt: autopay.ExpiresAt}
	}
	return snap
}

// InvoiceSnapshotOf describes an invoice for an event or an API answer.
func InvoiceSnapshotOf(inv billing.Invoice) *InvoiceSnapshot {
	snap := &InvoiceSnapshot{ID: inv.ID, AmountCents: int64(inv.AmountCents), DueDate: inv.DueDate, Method: string(inv.Method),
		Status: string(inv.Status), BankChargeID: inv.BankChargeID, PixCopyPaste: inv.PixCopyPaste, BoletoLine: inv.BoletoLine, BoletoURL: inv.BoletoURL,
		Retries: inv.Retries}
	if next, ok := inv.NextRetryDate(); ok {
		snap.NextRetryDate = &next
	}
	return snap
}

// autopayOf returns the live recurrence, or the last one; nil when there never was one.
func (s *Service) autopayOf(ctx context.Context, tx pgx.Tx, subID string) (*billing.Recurrence, error) {
	r, err := s.Repo.LiveRecurrenceFor(ctx, tx, subID)
	if errors.Is(err, store.ErrNotFound) {
		r, err = s.Repo.LastRecurrenceFor(ctx, tx, subID)
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// publish puts one event in the outbox, in the caller's transaction.
func (s *Service) publish(ctx context.Context, tx pgx.Tx, a apps.Application, typ string, sub billing.Subscription, inv *billing.Invoice) error {
	autopay, err := s.autopayOf(ctx, tx, sub.ID)
	if err != nil {
		return err
	}
	ev := Event{
		EventID: newUUID(), Type: typ, OccurredAt: s.now().UTC(), ApplicationID: a.ID, Application: a.Slug,
		CustomerRef: sub.Customer.Ref, Version: sub.Version, Subscription: SnapshotOf(sub, autopay),
	}
	if inv != nil {
		ev.Invoice = InvoiceSnapshotOf(*inv)
	}
	_, err = outbox.Add(ctx, tx, typ, ev)
	return err
}
