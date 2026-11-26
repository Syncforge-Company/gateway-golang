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

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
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
	InsertSubscription(ctx context.Context, tx pgx.Tx, s *entities.Subscription) error
	GetSubscriptionForUpdate(ctx context.Context, tx pgx.Tx, appID, customerRef string) (entities.Subscription, error)
	GetSubscriptionByIDForUpdate(ctx context.Context, tx pgx.Tx, id string) (entities.Subscription, error)
	UpdateSubscription(ctx context.Context, tx pgx.Tx, s entities.Subscription, oldVersion int64) error
	ClaimTrialDocument(ctx context.Context, tx pgx.Tx, appID, document, customerRef string) error
	TrialsEndingBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error)
	ActiveDueWithin(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error)
	PastDueBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error)
	EndingPeriodsBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error)
	MarkReminderSent(ctx context.Context, tx pgx.Tx, subID, kind string, day time.Time) (bool, error)

	InsertInvoice(ctx context.Context, tx pgx.Tx, inv *entities.Invoice) error
	UpdateInvoice(ctx context.Context, tx pgx.Tx, inv entities.Invoice) error
	GetInvoiceByChargeForUpdate(ctx context.Context, tx pgx.Tx, chargeID string) (entities.Invoice, error)
	GetInvoiceForUpdate(ctx context.Context, tx pgx.Tx, id string) (entities.Invoice, error)
	OpenInvoiceFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Invoice, error)
	InvoicesFor(ctx context.Context, tx pgx.Tx, appID, subID string) ([]entities.Invoice, error)
	OpenInvoicesDueBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Invoice, error)
	FailedAutomaticInvoices(ctx context.Context, tx pgx.Tx, appID string) ([]entities.Invoice, error)
	OpenInvoices(ctx context.Context, tx pgx.Tx) ([]entities.Invoice, error)

	InsertRecurrence(ctx context.Context, tx pgx.Tx, r *entities.Recurrence) error
	UpdateRecurrence(ctx context.Context, tx pgx.Tx, r entities.Recurrence) error
	LiveRecurrenceFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, error)
	LastRecurrenceFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, error)
	GetRecurrenceByBankIDForUpdate(ctx context.Context, tx pgx.Tx, bankID string) (entities.Recurrence, error)
	PendingRecurrencesExpiredBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Recurrence, error)
	LiveRecurrences(ctx context.Context, tx pgx.Tx) ([]entities.Recurrence, error)
}

// Apps is what the use cases need from the application registry.
type Apps interface {
	ByID(ctx context.Context, id string) (entities.Application, error)
	List(ctx context.Context) ([]entities.Application, error)
}

// Service holds the use cases. Each subscription's policy is application.Policy(Defaults).
type Service struct {
	Pool     *pgxpool.Pool
	Repo     Repo
	Apps     Apps
	Bank     bank.Provider
	Clock    clock.Clock
	Defaults utils.Policy
}

// AutopayAuthorization is what the application shows the customer to authorize Pix
// Automático: the QR, until when it is valid, and the first invoice when the same QR
// also pays the first period.
type AutopayAuthorization struct {
	Recurrence   entities.Recurrence
	QR           string
	ExpiresAt    time.Time
	FirstInvoice *entities.Invoice
}

// SubscriptionView is everything an application may read about one customer.
type SubscriptionView struct {
	Subscription entities.Subscription
	Invoices     []entities.Invoice
	Autopay      *entities.Recurrence // the live recurrence, or the last one; nil if there never was one
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, fn)
}

func (s *Service) policy(a entities.Application) utils.Policy { return a.Policy(s.Defaults) }

func notFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// save writes the subscription if nobody changed it since old.
func (s *Service) save(ctx context.Context, tx pgx.Tx, sub entities.Subscription, old int64) error {
	if sub.Version == old {
		return nil
	}
	return s.Repo.UpdateSubscription(ctx, tx, sub, old)
}

// loadForApp locks the customer's subscription in the application of the call.
func (s *Service) loadForApp(ctx context.Context, tx pgx.Tx, a entities.Application, ref string) (entities.Subscription, error) {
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
func (s *Service) eachApp(ctx context.Context, fn func(entities.Application, utils.Policy) error) error {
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
func chargeOf(inv entities.Invoice) bank.Charge {
	return bank.Charge{ID: inv.BankChargeID, Status: bank.ChargePending, Amount: inv.AmountCents,
		PixCopyPaste: inv.PixCopyPaste, BoletoLine: inv.BoletoLine, BoletoURL: inv.BoletoURL}
}
