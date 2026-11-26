// Package store is the gateway's PostgreSQL repository: hand-written SQL with pgx.
// Every method receives the transaction, so the caller decides what goes together in
// one commit. Customer data is always filtered by the application of the call.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrNotFound means no row in this application (another application's row is "not found" too).
	ErrNotFound = errors.New("não encontrado")
	// ErrConflict means someone else changed the subscription first (stale version).
	ErrConflict = errors.New("conflito de versão")
	// ErrTrialUsed means this document already had a trial in this application.
	ErrTrialUsed = errors.New("documento já usou o teste grátis")
)

// Store has no state: the transaction carries the connection.
type Store struct{}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// nullTime stores a zero time as NULL.
func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func fromNull(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func emptyNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func fromNullString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// --- subscriptions ---

const subColumns = `id, application_id, customer_ref, customer_name, document, email, plan, period,
	price_cents, custom_price, status, pay_method, trial_ends_at, current_period_end, anchor_day,
	cancel_at_period_end, canceled_at, version`

func scanSubscription(row pgx.Row) (entities.Subscription, error) {
	var s entities.Subscription
	var trialEnds, periodEnd *time.Time
	err := row.Scan(&s.ID, &s.ApplicationID, &s.Customer.Ref, &s.Customer.Name, &s.Customer.Document,
		&s.Customer.Email, &s.Plan, &s.Period, &s.PriceCents, &s.CustomPrice, &s.Status, &s.PayMethod,
		&trialEnds, &periodEnd, &s.AnchorDay, &s.CancelAtPeriodEnd, &s.CanceledAt, &s.Version)
	s.TrialEndsAt, s.CurrentPeriodEnd = fromNull(trialEnds), fromNull(periodEnd)
	return s, notFound(err)
}

func collectSubscriptions(rows pgx.Rows, err error) ([]entities.Subscription, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entities.Subscription
	for rows.Next() {
		s, err := scanSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// InsertSubscription creates the row and sets s.ID.
func (Store) InsertSubscription(ctx context.Context, tx pgx.Tx, s *entities.Subscription) error {
	err := tx.QueryRow(ctx, `
		INSERT INTO subscriptions (application_id, customer_ref, customer_name, document, email, plan, period,
			price_cents, custom_price, status, pay_method, trial_ends_at, current_period_end, anchor_day,
			cancel_at_period_end, canceled_at, version)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
		RETURNING id`,
		s.ApplicationID, s.Customer.Ref, s.Customer.Name, s.Customer.Document, s.Customer.Email, s.Plan, s.Period,
		s.PriceCents, s.CustomPrice, s.Status, s.PayMethod, nullTime(s.TrialEndsAt), nullTime(s.CurrentPeriodEnd),
		s.AnchorDay, s.CancelAtPeriodEnd, s.CanceledAt, s.Version).Scan(&s.ID)
	if err != nil {
		return fmt.Errorf("store: inserir assinatura: %w", err)
	}
	return nil
}

// GetSubscriptionForUpdate locks the customer's subscription in this application.
func (Store) GetSubscriptionForUpdate(ctx context.Context, tx pgx.Tx, appID, customerRef string) (entities.Subscription, error) {
	return scanSubscription(tx.QueryRow(ctx, `SELECT `+subColumns+` FROM subscriptions
		WHERE application_id = $1 AND customer_ref = $2 FOR UPDATE`, appID, customerRef))
}

// GetSubscriptionByIDForUpdate locks a subscription found through an invoice or a
// recurrence (the bank's notices do not know the application: the row does).
func (Store) GetSubscriptionByIDForUpdate(ctx context.Context, tx pgx.Tx, id string) (entities.Subscription, error) {
	return scanSubscription(tx.QueryRow(ctx, `SELECT `+subColumns+` FROM subscriptions WHERE id = $1 FOR UPDATE`, id))
}

// UpdateSubscription saves s if nobody changed it since oldVersion (optimistic lock).
func (Store) UpdateSubscription(ctx context.Context, tx pgx.Tx, s entities.Subscription, oldVersion int64) error {
	tag, err := tx.Exec(ctx, `
		UPDATE subscriptions SET customer_name=$3, document=$4, email=$5, plan=$6, period=$7, price_cents=$8,
			custom_price=$9, status=$10, pay_method=$11, trial_ends_at=$12, current_period_end=$13, anchor_day=$14,
			cancel_at_period_end=$15, canceled_at=$16, version=$17, updated_at=now()
		WHERE id = $1 AND version = $2`,
		s.ID, oldVersion, s.Customer.Name, s.Customer.Document, s.Customer.Email, s.Plan, s.Period, s.PriceCents,
		s.CustomPrice, s.Status, s.PayMethod, nullTime(s.TrialEndsAt), nullTime(s.CurrentPeriodEnd), s.AnchorDay,
		s.CancelAtPeriodEnd, s.CanceledAt, s.Version)
	if err != nil {
		return fmt.Errorf("store: atualizar assinatura: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

// CustomerFor reads the customer's contact (for the e-mails), only in this application.
func (Store) CustomerFor(ctx context.Context, tx pgx.Tx, appID, customerRef string) (entities.Customer, error) {
	var c entities.Customer
	err := tx.QueryRow(ctx, `SELECT customer_ref, customer_name, document, email FROM subscriptions
		WHERE application_id = $1 AND customer_ref = $2`, appID, customerRef).Scan(&c.Ref, &c.Name, &c.Document, &c.Email)
	return c, notFound(err)
}

// ClaimTrialDocument records the document's trial; a second one is ErrTrialUsed.
func (Store) ClaimTrialDocument(ctx context.Context, tx pgx.Tx, appID, document, customerRef string) error {
	_, err := tx.Exec(ctx, `INSERT INTO trial_documents (application_id, document, customer_ref) VALUES ($1,$2,$3)`,
		appID, document, customerRef)
	if isUniqueViolation(err) {
		return ErrTrialUsed
	}
	return err
}

// TrialsEndingBefore lists the application's trials ending at or before t.
func (Store) TrialsEndingBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return collectSubscriptions(tx.Query(ctx, `SELECT `+subColumns+` FROM subscriptions
		WHERE application_id = $1 AND status = 'trialing' AND trial_ends_at <= $2 ORDER BY trial_ends_at`, appID, t))
}

// ActiveDueWithin lists active subscriptions that renew (no cancel requested) with
// the period ending at or before t.
func (Store) ActiveDueWithin(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return collectSubscriptions(tx.Query(ctx, `SELECT `+subColumns+` FROM subscriptions
		WHERE application_id = $1 AND status = 'active' AND NOT cancel_at_period_end AND current_period_end <= $2
		ORDER BY current_period_end`, appID, t))
}

// PastDueBefore lists past-due subscriptions whose open one-off invoice is due before t.
func (Store) PastDueBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return collectSubscriptions(tx.Query(ctx, `SELECT `+subColumns+` FROM subscriptions s
		WHERE s.application_id = $1 AND s.status = 'past_due' AND EXISTS (
			SELECT 1 FROM invoices i WHERE i.subscription_id = s.id AND i.status = 'open'
			AND i.method <> 'automatic' AND i.due_date < $2)`, appID, t))
}

// EndingPeriodsBefore lists subscriptions that asked to cancel and whose period ended.
func (Store) EndingPeriodsBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return collectSubscriptions(tx.Query(ctx, `SELECT `+subColumns+` FROM subscriptions
		WHERE application_id = $1 AND cancel_at_period_end AND status <> 'canceled' AND current_period_end <= $2`, appID, t))
}

// MarkReminderSent records a reminder; false when it was already sent that day.
func (Store) MarkReminderSent(ctx context.Context, tx pgx.Tx, subID, kind string, day time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO reminders_sent (subscription_id, kind, day) VALUES ($1,$2,$3)
		ON CONFLICT DO NOTHING`, subID, kind, utils.LocalDate(day).Format("2006-01-02"))
	if err != nil {
		return false, fmt.Errorf("store: lembrete: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// --- invoices ---

const invColumns = `id, application_id, subscription_id, plan, period, amount_cents, method, due_date,
	period_start, period_end, status, bank_charge_id, pix_copy_paste, boleto_line, boleto_url, paid_at, retries, failed_at`

func scanInvoice(row pgx.Row) (entities.Invoice, error) {
	var i entities.Invoice
	var charge *string
	err := row.Scan(&i.ID, &i.ApplicationID, &i.SubscriptionID, &i.Plan, &i.Period, &i.AmountCents, &i.Method,
		&i.DueDate, &i.PeriodStart, &i.PeriodEnd, &i.Status, &charge, &i.PixCopyPaste, &i.BoletoLine, &i.BoletoURL,
		&i.PaidAt, &i.Retries, &i.FailedAt)
	i.BankChargeID = fromNullString(charge)
	return i, notFound(err)
}

func collectInvoices(rows pgx.Rows, err error) ([]entities.Invoice, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entities.Invoice
	for rows.Next() {
		i, err := scanInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// InsertInvoice creates the row and sets inv.ID.
func (Store) InsertInvoice(ctx context.Context, tx pgx.Tx, inv *entities.Invoice) error {
	err := tx.QueryRow(ctx, `
		INSERT INTO invoices (application_id, subscription_id, plan, period, amount_cents, method, due_date,
			period_start, period_end, status, bank_charge_id, pix_copy_paste, boleto_line, boleto_url, paid_at, retries, failed_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING id`,
		inv.ApplicationID, inv.SubscriptionID, inv.Plan, inv.Period, inv.AmountCents, inv.Method, inv.DueDate,
		inv.PeriodStart, inv.PeriodEnd, inv.Status, emptyNull(inv.BankChargeID), inv.PixCopyPaste, inv.BoletoLine,
		inv.BoletoURL, inv.PaidAt, inv.Retries, inv.FailedAt).Scan(&inv.ID)
	if err != nil {
		return fmt.Errorf("store: inserir fatura: %w", err)
	}
	return nil
}

// UpdateInvoice saves the invoice.
func (Store) UpdateInvoice(ctx context.Context, tx pgx.Tx, inv entities.Invoice) error {
	_, err := tx.Exec(ctx, `UPDATE invoices SET status=$2, bank_charge_id=$3, pix_copy_paste=$4, boleto_line=$5,
		boleto_url=$6, paid_at=$7, retries=$8, failed_at=$9, updated_at=now() WHERE id = $1`,
		inv.ID, inv.Status, emptyNull(inv.BankChargeID), inv.PixCopyPaste, inv.BoletoLine, inv.BoletoURL,
		inv.PaidAt, inv.Retries, inv.FailedAt)
	if err != nil {
		return fmt.Errorf("store: atualizar fatura: %w", err)
	}
	return nil
}

// GetInvoiceByChargeForUpdate finds the invoice of a bank charge (the webhook does
// not know the application: the invoice says).
func (Store) GetInvoiceByChargeForUpdate(ctx context.Context, tx pgx.Tx, chargeID string) (entities.Invoice, error) {
	return scanInvoice(tx.QueryRow(ctx, `SELECT `+invColumns+` FROM invoices WHERE bank_charge_id = $1 FOR UPDATE`, chargeID))
}

// GetInvoiceForUpdate locks an invoice by id.
func (Store) GetInvoiceForUpdate(ctx context.Context, tx pgx.Tx, id string) (entities.Invoice, error) {
	return scanInvoice(tx.QueryRow(ctx, `SELECT `+invColumns+` FROM invoices WHERE id = $1 FOR UPDATE`, id))
}

// OpenInvoiceFor returns the subscription's open invoice, if any.
func (Store) OpenInvoiceFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Invoice, error) {
	return scanInvoice(tx.QueryRow(ctx, `SELECT `+invColumns+` FROM invoices
		WHERE subscription_id = $1 AND status = 'open' ORDER BY due_date DESC LIMIT 1`, subID))
}

// InvoicesFor lists the subscription's invoices, newest first, only in this application.
func (Store) InvoicesFor(ctx context.Context, tx pgx.Tx, appID, subID string) ([]entities.Invoice, error) {
	return collectInvoices(tx.Query(ctx, `SELECT `+invColumns+` FROM invoices
		WHERE application_id = $1 AND subscription_id = $2 ORDER BY due_date DESC`, appID, subID))
}

// OpenInvoicesDueBefore lists the application's open invoices due before t.
func (Store) OpenInvoicesDueBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Invoice, error) {
	return collectInvoices(tx.Query(ctx, `SELECT `+invColumns+` FROM invoices
		WHERE application_id = $1 AND status = 'open' AND due_date < $2 ORDER BY due_date`, appID, t))
}

// FailedAutomaticInvoices lists open Pix Automático invoices whose last attempt failed.
func (Store) FailedAutomaticInvoices(ctx context.Context, tx pgx.Tx, appID string) ([]entities.Invoice, error) {
	return collectInvoices(tx.Query(ctx, `SELECT `+invColumns+` FROM invoices
		WHERE application_id = $1 AND status = 'open' AND method = 'automatic' AND failed_at IS NOT NULL`, appID))
}

// OpenInvoices lists every open invoice with a bank charge (for the daily check).
func (Store) OpenInvoices(ctx context.Context, tx pgx.Tx) ([]entities.Invoice, error) {
	return collectInvoices(tx.Query(ctx, `SELECT `+invColumns+` FROM invoices
		WHERE status = 'open' AND bank_charge_id IS NOT NULL`))
}

// --- recurrences ---

const recColumns = `id, application_id, subscription_id, bank_recurrence_id, plan, period, amount_cents,
	first_due_date, pay_first_now, status, expires_at, authorized_at, ended_at`

func scanRecurrence(row pgx.Row) (entities.Recurrence, error) {
	var r entities.Recurrence
	var bankID *string
	err := row.Scan(&r.ID, &r.ApplicationID, &r.SubscriptionID, &bankID, &r.Plan, &r.Period, &r.AmountCents,
		&r.FirstDueDate, &r.PayFirstNow, &r.Status, &r.ExpiresAt, &r.AuthorizedAt, &r.EndedAt)
	r.BankRecurrenceID = fromNullString(bankID)
	return r, notFound(err)
}

func collectRecurrences(rows pgx.Rows, err error) ([]entities.Recurrence, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entities.Recurrence
	for rows.Next() {
		r, err := scanRecurrence(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// InsertRecurrence creates the row and sets r.ID. A second live recurrence for the
// same subscription violates the unique index.
func (Store) InsertRecurrence(ctx context.Context, tx pgx.Tx, r *entities.Recurrence) error {
	err := tx.QueryRow(ctx, `
		INSERT INTO recurrences (application_id, subscription_id, bank_recurrence_id, plan, period, amount_cents,
			first_due_date, pay_first_now, status, expires_at, authorized_at, ended_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
		r.ApplicationID, r.SubscriptionID, emptyNull(r.BankRecurrenceID), r.Plan, r.Period, r.AmountCents,
		r.FirstDueDate, r.PayFirstNow, r.Status, r.ExpiresAt, r.AuthorizedAt, r.EndedAt).Scan(&r.ID)
	if err != nil {
		return fmt.Errorf("store: inserir recorrência: %w", err)
	}
	return nil
}

// UpdateRecurrence saves the recurrence.
func (Store) UpdateRecurrence(ctx context.Context, tx pgx.Tx, r entities.Recurrence) error {
	_, err := tx.Exec(ctx, `UPDATE recurrences SET bank_recurrence_id=$2, status=$3, authorized_at=$4, ended_at=$5,
		updated_at=now() WHERE id = $1`, r.ID, emptyNull(r.BankRecurrenceID), r.Status, r.AuthorizedAt, r.EndedAt)
	if err != nil {
		return fmt.Errorf("store: atualizar recorrência: %w", err)
	}
	return nil
}

// LiveRecurrenceFor returns the subscription's pending or authorized recurrence.
func (Store) LiveRecurrenceFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, error) {
	return scanRecurrence(tx.QueryRow(ctx, `SELECT `+recColumns+` FROM recurrences
		WHERE subscription_id = $1 AND status IN ('pending','authorized') FOR UPDATE`, subID))
}

// LastRecurrenceFor returns the subscription's newest recurrence, live or not.
func (Store) LastRecurrenceFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, error) {
	return scanRecurrence(tx.QueryRow(ctx, `SELECT `+recColumns+` FROM recurrences
		WHERE subscription_id = $1 ORDER BY created_at DESC LIMIT 1`, subID))
}

// GetRecurrenceByBankIDForUpdate finds the recurrence of a bank notice.
func (Store) GetRecurrenceByBankIDForUpdate(ctx context.Context, tx pgx.Tx, bankID string) (entities.Recurrence, error) {
	return scanRecurrence(tx.QueryRow(ctx, `SELECT `+recColumns+` FROM recurrences WHERE bank_recurrence_id = $1 FOR UPDATE`, bankID))
}

// PendingRecurrencesExpiredBefore lists the application's pending QRs past validity.
func (Store) PendingRecurrencesExpiredBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Recurrence, error) {
	return collectRecurrences(tx.Query(ctx, `SELECT `+recColumns+` FROM recurrences
		WHERE application_id = $1 AND status = 'pending' AND expires_at <= $2`, appID, t))
}

// LiveRecurrences lists every live recurrence known to the bank (for the daily check).
func (Store) LiveRecurrences(ctx context.Context, tx pgx.Tx) ([]entities.Recurrence, error) {
	return collectRecurrences(tx.Query(ctx, `SELECT `+recColumns+` FROM recurrences
		WHERE status IN ('pending','authorized') AND bank_recurrence_id IS NOT NULL`))
}
