// Package autopay is the Pix Automático: the customer authorizes a fixed amount once
// and each period the gateway schedules the debit with the bank. Without a valid
// authorization, or too late for the minimum lead, a period falls back to a one-off
// invoice. The use cases are in the usecase_*.go files.
package autopay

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
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Subscriptions is what Pix Automático needs from the subscriptions
// (subscription.Repository has it). Declared here, where it is used: the subscription
// module calls this one, so this one cannot import it back.
type Subscriptions interface {
	GetForUpdate(ctx context.Context, tx pgx.Tx, appID, customerRef string) (entities.Subscription, error)
	GetByIDForUpdate(ctx context.Context, tx pgx.Tx, id string) (entities.Subscription, error)
	Insert(ctx context.Context, tx pgx.Tx, s *entities.Subscription) error
	Save(ctx context.Context, tx pgx.Tx, s entities.Subscription, oldVersion int64) error
}

// Service holds the Pix Automático use cases.
type Service struct {
	Pool          *pgxpool.Pool
	Repo          Repository
	Subscriptions Subscriptions
	Invoices      *invoice.Service
	Apps          *application.Service
	Bank          bank.Provider
	Events        *event.Publisher
	Clock         clock.Clock
	Defaults      utils.Policy
}

// Authorization is what the application shows the customer to authorize Pix
// Automático: the QR, until when it is valid, and the first invoice when the same QR
// also pays the first period.
type Authorization struct {
	Recurrence   entities.Recurrence
	QR           string
	ExpiresAt    time.Time
	FirstInvoice *entities.Invoice
}

// SubscribeInput is a customer subscribing with Pix Automático: the application sends
// the plan, the period and the price.
type SubscribeInput struct {
	Customer entities.Customer
	Plan     utils.PlanCode
	Period   utils.Period
	Price    utils.Cents
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, fn)
}

func customerNotFound(err error) error {
	if errors.Is(err, database.ErrNotFound) {
		return utils.ErrCustomerNotFound
	}
	return err
}

// loadForApp locks the customer's subscription in the application of the call.
func (s *Service) loadForApp(ctx context.Context, tx pgx.Tx, a entities.Application, ref string) (entities.Subscription, error) {
	sub, err := s.Subscriptions.GetForUpdate(ctx, tx, a.ID, ref)
	return sub, customerNotFound(err)
}

// loadOrCreate locks the customer's subscription, creating it (already past any
// trial) when the customer is new.
func (s *Service) loadOrCreate(ctx context.Context, tx pgx.Tx, a entities.Application, c entities.Customer, plan utils.PlanCode) (entities.Subscription, error) {
	sub, err := s.Subscriptions.GetForUpdate(ctx, tx, a.ID, c.Ref)
	if errors.Is(err, database.ErrNotFound) {
		sub = entities.NewWithoutTrial(a.ID, c, plan, s.now())
		err = s.Subscriptions.Insert(ctx, tx, &sub)
	}
	return sub, err
}

// newRecurrence saves a pending recurrence and creates it at the bank. The bank uses
// our id, so repeating the call after a failed commit returns the same recurrence.
func (s *Service) newRecurrence(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription,
	plan utils.PlanCode, period utils.Period, amount utils.Cents, start entities.AutopayStart) (Authorization, error) {
	now := s.now()
	rec := entities.Recurrence{
		ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: plan, Period: period, AmountCents: amount,
		FirstDueDate: start.FirstAutoDue, PayFirstNow: start.PayNow, Status: entities.RecurrencePending,
		ExpiresAt: now.AddDate(0, 0, utils.AutoAuthorizationValidDays),
	}
	if err := s.Repo.Insert(ctx, tx, &rec); err != nil {
		return Authorization{}, err
	}
	br, err := s.Bank.CreateRecurrence(ctx, bank.RecurrenceRequest{
		RecurrenceID: rec.ID, Amount: amount, Period: period, FirstDueDate: start.FirstAutoDue, PayFirstNow: start.PayNow,
		Description: fmt.Sprintf("%s - %s %s", a.Name, plan, period), Payer: invoice.PayerOf(sub),
	})
	if err != nil {
		return Authorization{}, fmt.Errorf("banco: criar recorrência: %w", err)
	}
	rec.BankRecurrenceID = br.ID
	if err := s.Repo.Update(ctx, tx, rec); err != nil {
		return Authorization{}, err
	}
	auth := Authorization{Recurrence: rec, QR: br.AuthorizationQR, ExpiresAt: rec.ExpiresAt}

	if start.PayNow {
		today := utils.LocalDate(now)
		inv := entities.Invoice{
			ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: plan, Period: period, AmountCents: amount,
			Method: entities.MethodAutomatic, DueDate: today, PeriodStart: start.PeriodStart,
			PeriodEnd: utils.NextDueDate(start.PeriodStart, period, start.PeriodStart.Day()), Status: entities.InvoiceOpen,
			BankChargeID: br.FirstChargeID, PixCopyPaste: br.AuthorizationQR,
		}
		if err := s.Invoices.Repo.Insert(ctx, tx, &inv); err != nil {
			return Authorization{}, err
		}
		auth.FirstInvoice = &inv
		if err := s.Events.Publish(ctx, tx, a, "invoice.created", sub, &inv); err != nil {
			return Authorization{}, err
		}
	}
	return auth, nil
}

// pendingAuthorization rebuilds the authorization of a recurrence still waiting.
func (s *Service) pendingAuthorization(ctx context.Context, tx pgx.Tx, rec entities.Recurrence) (Authorization, error) {
	br, err := s.Bank.GetRecurrence(ctx, rec.BankRecurrenceID)
	if err != nil {
		return Authorization{}, fmt.Errorf("banco: consultar recorrência: %w", err)
	}
	auth := Authorization{Recurrence: rec, QR: br.AuthorizationQR, ExpiresAt: rec.ExpiresAt}
	if rec.PayFirstNow {
		if inv, err := s.Invoices.Repo.OpenFor(ctx, tx, rec.SubscriptionID); err == nil && inv.Method == entities.MethodAutomatic {
			auth.FirstInvoice = &inv
		}
	}
	return auth, nil
}

// Live returns the live recurrence, or ok=false when there is none.
func (s *Service) Live(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, bool, error) {
	rec, err := s.Repo.LiveFor(ctx, tx, subID)
	if errors.Is(err, database.ErrNotFound) {
		return entities.Recurrence{}, false, nil
	}
	return rec, err == nil, err
}

// CancelLive cancels the subscription's live recurrence, at the bank first
// and then here, with any automatic invoice still open: nothing more is debited.
func (s *Service) CancelLive(ctx context.Context, tx pgx.Tx, subID string) error {
	rec, ok, err := s.Live(ctx, tx, subID)
	if err != nil || !ok {
		return err
	}
	if rec.BankRecurrenceID != "" {
		if err := s.Bank.CancelRecurrence(ctx, rec.BankRecurrenceID); err != nil {
			return fmt.Errorf("banco: cancelar recorrência: %w", err)
		}
	}
	if _, err := rec.Cancel(s.now()); err != nil {
		return err
	}
	if err := s.Repo.Update(ctx, tx, rec); err != nil {
		return err
	}
	return s.Invoices.CancelOpenAutomatic(ctx, tx, subID)
}

// Replace swaps the authorized amount after a price change: the old
// recurrence is canceled at the bank first (never debit the old amount), then a new one
// waits for the customer. Without a live recurrence, nothing to do.
func (s *Service) Replace(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription) (*Authorization, error) {
	if _, ok, err := s.Live(ctx, tx, sub.ID); err != nil || !ok {
		return nil, err
	}
	if err := s.CancelLive(ctx, tx, sub.ID); err != nil {
		return nil, err
	}
	start := entities.PlanAutopay(sub, sub.Period, s.now())
	start.PayNow = false // the period is already paid or invoiced: only authorize
	auth, err := s.newRecurrence(ctx, tx, a, sub, sub.Plan, sub.Period, sub.PriceCents, start)
	if err != nil {
		return nil, err
	}
	return &auth, nil
}

// ScheduleRenewal tries the automatic invoice inside a savepoint: if the bank refuses
// the window or the authorization, the savepoint is undone and the caller falls back
// to a one-off invoice.
func (s *Service) ScheduleRenewal(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription, live entities.Recurrence) (bool, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = sp.Rollback(ctx) }()

	inv := invoice.Renewal(a, sub, entities.MethodAutomatic)
	if err := s.Invoices.Repo.Insert(ctx, sp, &inv); err != nil {
		return false, err
	}
	ch, err := s.Bank.ScheduleCharge(ctx, bank.ScheduleRequest{
		RecurrenceID: live.BankRecurrenceID, InvoiceID: inv.ID, Amount: inv.AmountCents, DueDate: inv.DueDate,
	})
	if errors.Is(err, bank.ErrOutsideWindow) || errors.Is(err, bank.ErrNotAuthorized) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("banco: agendar cobrança: %w", err)
	}
	inv.BankChargeID = ch.ID
	if err := s.Invoices.Repo.Update(ctx, sp, inv); err != nil {
		return false, err
	}
	if err := s.Events.Publish(ctx, sp, a, "invoice.created", sub, &inv); err != nil {
		return false, err
	}
	return true, sp.Commit(ctx)
}

func (s *Service) listInvoices(ctx context.Context, fn func(pgx.Tx) ([]entities.Invoice, error)) ([]entities.Invoice, error) {
	var out []entities.Invoice
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = fn(tx)
		return err
	})
	return out, err
}
