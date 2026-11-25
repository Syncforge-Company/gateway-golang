// Package app is the application layer: each use case is one transaction that locks
// the entity, calls the domain, saves it and puts the event in the outbox, all
// together. Every use case runs inside the application of the call, and never looks
// for a customer outside it.
package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/billing"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/platform/postgres"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
)

var (
	// ErrNotFound means no such customer in this application (another application's
	// customer is "not found" too).
	ErrNotFound = errors.New("cliente não encontrado nesta aplicação")
	// ErrTrialUsed means this document already had a trial in this application.
	ErrTrialUsed = store.ErrTrialUsed
	// ErrAlreadySubscribed means the customer already has a subscription here.
	ErrAlreadySubscribed = errors.New("cliente já tem assinatura nesta aplicação")
	// ErrUnknownCharge means a bank notice about a charge the gateway never created.
	ErrUnknownCharge = errors.New("cobrança desconhecida")
	// ErrUnknownRecurrence means a bank notice about a recurrence the gateway never created.
	ErrUnknownRecurrence = errors.New("recorrência desconhecida")
	// ErrAlreadyAutomatic means the subscription already has an authorized Pix Automático.
	ErrAlreadyAutomatic = errors.New("assinatura já está no Pix Automático")
)

// Repo is what the use cases need from the database (declared here, where it is used;
// store.Store satisfies it).
type Repo interface {
	InsertSubscription(ctx context.Context, tx pgx.Tx, s *billing.Subscription) error
	GetSubscriptionForUpdate(ctx context.Context, tx pgx.Tx, appID, customerRef string) (billing.Subscription, error)
	GetSubscriptionByIDForUpdate(ctx context.Context, tx pgx.Tx, id string) (billing.Subscription, error)
	UpdateSubscription(ctx context.Context, tx pgx.Tx, s billing.Subscription, oldVersion int64) error
	ClaimTrialDocument(ctx context.Context, tx pgx.Tx, appID, document, customerRef string) error
	TrialsEndingBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]billing.Subscription, error)
	ActiveDueWithin(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]billing.Subscription, error)
	PastDueBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]billing.Subscription, error)
	EndingPeriodsBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]billing.Subscription, error)
	MarkReminderSent(ctx context.Context, tx pgx.Tx, subID, kind string, day time.Time) (bool, error)

	InsertInvoice(ctx context.Context, tx pgx.Tx, inv *billing.Invoice) error
	UpdateInvoice(ctx context.Context, tx pgx.Tx, inv billing.Invoice) error
	GetInvoiceByChargeForUpdate(ctx context.Context, tx pgx.Tx, chargeID string) (billing.Invoice, error)
	GetInvoiceForUpdate(ctx context.Context, tx pgx.Tx, id string) (billing.Invoice, error)
	OpenInvoiceFor(ctx context.Context, tx pgx.Tx, subID string) (billing.Invoice, error)
	InvoicesFor(ctx context.Context, tx pgx.Tx, appID, subID string) ([]billing.Invoice, error)
	OpenInvoicesDueBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]billing.Invoice, error)
	FailedAutomaticInvoices(ctx context.Context, tx pgx.Tx, appID string) ([]billing.Invoice, error)
	OpenInvoices(ctx context.Context, tx pgx.Tx) ([]billing.Invoice, error)

	InsertRecurrence(ctx context.Context, tx pgx.Tx, r *billing.Recurrence) error
	UpdateRecurrence(ctx context.Context, tx pgx.Tx, r billing.Recurrence) error
	LiveRecurrenceFor(ctx context.Context, tx pgx.Tx, subID string) (billing.Recurrence, error)
	LastRecurrenceFor(ctx context.Context, tx pgx.Tx, subID string) (billing.Recurrence, error)
	GetRecurrenceByBankIDForUpdate(ctx context.Context, tx pgx.Tx, bankID string) (billing.Recurrence, error)
	PendingRecurrencesExpiredBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]billing.Recurrence, error)
	LiveRecurrences(ctx context.Context, tx pgx.Tx) ([]billing.Recurrence, error)
}

// Apps is what the use cases need from the application registry.
type Apps interface {
	ByID(ctx context.Context, id string) (apps.Application, error)
	List(ctx context.Context) ([]apps.Application, error)
}

// Service holds the use cases. Each subscription's policy is application.Policy(Defaults).
type Service struct {
	Pool     *pgxpool.Pool
	Repo     Repo
	Apps     Apps
	Bank     bank.Provider
	Clock    clock.Clock
	Defaults billing.Policy
}

// AutopayAuthorization is what the application shows the customer to authorize Pix
// Automático: the QR, until when it is valid, and the first invoice when the same QR
// also pays the first period.
type AutopayAuthorization struct {
	Recurrence   billing.Recurrence
	QR           string
	ExpiresAt    time.Time
	FirstInvoice *billing.Invoice
}

// SubscriptionView is everything an application may read about one customer.
type SubscriptionView struct {
	Subscription billing.Subscription
	Invoices     []billing.Invoice
	Autopay      *billing.Recurrence // the live recurrence, or the last one; nil if there never was one
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return postgres.WithTx(ctx, s.Pool, fn)
}

func (s *Service) policy(a apps.Application) billing.Policy { return a.Policy(s.Defaults) }

func notFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// save writes the subscription if nobody changed it since old.
func (s *Service) save(ctx context.Context, tx pgx.Tx, sub billing.Subscription, old int64) error {
	if sub.Version == old {
		return nil
	}
	return s.Repo.UpdateSubscription(ctx, tx, sub, old)
}

// loadForApp locks the customer's subscription in the application of the call.
func (s *Service) loadForApp(ctx context.Context, tx pgx.Tx, a apps.Application, ref string) (billing.Subscription, error) {
	sub, err := s.Repo.GetSubscriptionForUpdate(ctx, tx, a.ID, ref)
	return sub, notFound(err)
}

// newUUID makes a version 4 UUID for event ids.
func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// eachApp runs fn for every application and joins the errors, so one application's
// failure does not stop the others.
func (s *Service) eachApp(ctx context.Context, fn func(apps.Application, billing.Policy) error) error {
	all, err := s.Apps.List(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range all {
		if err := fn(a, s.policy(a)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a.Slug, err))
		}
	}
	return errors.Join(errs...)
}

// chargeOf rebuilds what the customer pays with from a stored invoice.
func chargeOf(inv billing.Invoice) bank.Charge {
	return bank.Charge{ID: inv.BankChargeID, Status: bank.ChargePending, Amount: inv.AmountCents,
		PixCopyPaste: inv.PixCopyPaste, BoletoLine: inv.BoletoLine, BoletoURL: inv.BoletoURL}
}
