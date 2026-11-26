package subscription

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Repository is the SQL of the subscriptions, the trial documents and the reminders
// sent. Every method receives the transaction: the caller decides what goes together
// in one commit. Customer data is always filtered by the application of the call.
type Repository struct{}

const columns = `id, application_id, customer_ref, customer_name, document, email, plan, period,
	price_cents, custom_price, status, pay_method, trial_ends_at, current_period_end, anchor_day,
	cancel_at_period_end, canceled_at, version`

func scan(row pgx.Row) (entities.Subscription, error) {
	var s entities.Subscription
	var trialEnds, periodEnd *time.Time
	err := row.Scan(&s.ID, &s.ApplicationID, &s.Customer.Ref, &s.Customer.Name, &s.Customer.Document,
		&s.Customer.Email, &s.Plan, &s.Period, &s.PriceCents, &s.CustomPrice, &s.Status, &s.PayMethod,
		&trialEnds, &periodEnd, &s.AnchorDay, &s.CancelAtPeriodEnd, &s.CanceledAt, &s.Version)
	s.TrialEndsAt, s.CurrentPeriodEnd = database.FromNull(trialEnds), database.FromNull(periodEnd)
	return s, database.NotFound(err)
}

func list(rows pgx.Rows, err error) ([]entities.Subscription, error) {
	return database.Collect(rows, err, scan)
}

// Insert creates the row and sets s.ID.
func (Repository) Insert(ctx context.Context, tx pgx.Tx, s *entities.Subscription) error {
	err := tx.QueryRow(ctx, `
		INSERT INTO subscriptions (application_id, customer_ref, customer_name, document, email, plan, period,
			price_cents, custom_price, status, pay_method, trial_ends_at, current_period_end, anchor_day,
			cancel_at_period_end, canceled_at, version)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
		RETURNING id`,
		s.ApplicationID, s.Customer.Ref, s.Customer.Name, s.Customer.Document, s.Customer.Email, s.Plan, s.Period,
		s.PriceCents, s.CustomPrice, s.Status, s.PayMethod, database.NullTime(s.TrialEndsAt), database.NullTime(s.CurrentPeriodEnd),
		s.AnchorDay, s.CancelAtPeriodEnd, s.CanceledAt, s.Version).Scan(&s.ID)
	if err != nil {
		return fmt.Errorf("assinatura: inserir: %w", err)
	}
	return nil
}

// GetForUpdate locks the customer's subscription in this application.
func (Repository) GetForUpdate(ctx context.Context, tx pgx.Tx, appID, customerRef string) (entities.Subscription, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM subscriptions
		WHERE application_id = $1 AND customer_ref = $2 FOR UPDATE`, appID, customerRef))
}

// GetByIDForUpdate locks a subscription found through an invoice or a
// recurrence (the bank's notices do not know the application: the row does).
func (Repository) GetByIDForUpdate(ctx context.Context, tx pgx.Tx, id string) (entities.Subscription, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM subscriptions WHERE id = $1 FOR UPDATE`, id))
}

// Save writes the subscription if it changed since oldVersion (a use case that
// changed nothing writes nothing).
func (r Repository) Save(ctx context.Context, tx pgx.Tx, s entities.Subscription, oldVersion int64) error {
	if s.Version == oldVersion {
		return nil
	}
	return r.Update(ctx, tx, s, oldVersion)
}

// Update saves s if nobody changed it since oldVersion (optimistic lock).
func (Repository) Update(ctx context.Context, tx pgx.Tx, s entities.Subscription, oldVersion int64) error {
	tag, err := tx.Exec(ctx, `
		UPDATE subscriptions SET customer_name=$3, document=$4, email=$5, plan=$6, period=$7, price_cents=$8,
			custom_price=$9, status=$10, pay_method=$11, trial_ends_at=$12, current_period_end=$13, anchor_day=$14,
			cancel_at_period_end=$15, canceled_at=$16, version=$17, updated_at=now()
		WHERE id = $1 AND version = $2`,
		s.ID, oldVersion, s.Customer.Name, s.Customer.Document, s.Customer.Email, s.Plan, s.Period, s.PriceCents,
		s.CustomPrice, s.Status, s.PayMethod, database.NullTime(s.TrialEndsAt), database.NullTime(s.CurrentPeriodEnd), s.AnchorDay,
		s.CancelAtPeriodEnd, s.CanceledAt, s.Version)
	if err != nil {
		return fmt.Errorf("assinatura: atualizar: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return database.ErrConflict
	}
	return nil
}

// CustomerFor reads the customer's contact (for the e-mails), only in this application.
func (Repository) CustomerFor(ctx context.Context, tx pgx.Tx, appID, customerRef string) (entities.Customer, error) {
	var c entities.Customer
	err := tx.QueryRow(ctx, `SELECT customer_ref, customer_name, document, email FROM subscriptions
		WHERE application_id = $1 AND customer_ref = $2`, appID, customerRef).Scan(&c.Ref, &c.Name, &c.Document, &c.Email)
	return c, database.NotFound(err)
}

// ClaimTrialDocument records the document's trial; a second one is utils.ErrTrialUsed.
func (Repository) ClaimTrialDocument(ctx context.Context, tx pgx.Tx, appID, document, customerRef string) error {
	_, err := tx.Exec(ctx, `INSERT INTO trial_documents (application_id, document, customer_ref) VALUES ($1,$2,$3)`,
		appID, document, customerRef)
	if database.IsUniqueViolation(err) {
		return utils.ErrTrialUsed
	}
	return err
}

// TrialsEndingBefore lists the application's trials ending at or before t.
func (Repository) TrialsEndingBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM subscriptions
		WHERE application_id = $1 AND status = 'trialing' AND trial_ends_at <= $2 ORDER BY trial_ends_at`, appID, t))
}

// ActiveDueWithin lists active subscriptions that renew (no cancel requested) with
// the period ending at or before t.
func (Repository) ActiveDueWithin(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM subscriptions
		WHERE application_id = $1 AND status = 'active' AND NOT cancel_at_period_end AND current_period_end <= $2
		ORDER BY current_period_end`, appID, t))
}

// PastDueBefore lists past-due subscriptions whose open one-off invoice is due before t.
func (Repository) PastDueBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM subscriptions s
		WHERE s.application_id = $1 AND s.status = 'past_due' AND EXISTS (
			SELECT 1 FROM invoices i WHERE i.subscription_id = s.id AND i.status = 'open'
			AND i.method <> 'automatic' AND i.due_date < $2)`, appID, t))
}

// EndingPeriodsBefore lists subscriptions that asked to cancel and whose period ended.
func (Repository) EndingPeriodsBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM subscriptions
		WHERE application_id = $1 AND cancel_at_period_end AND status <> 'canceled' AND current_period_end <= $2`, appID, t))
}

// MarkReminderSent records a reminder; false when it was already sent that day.
func (Repository) MarkReminderSent(ctx context.Context, tx pgx.Tx, subID, kind string, day time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO reminders_sent (subscription_id, kind, day) VALUES ($1,$2,$3)
		ON CONFLICT DO NOTHING`, subID, kind, utils.LocalDate(day).Format("2006-01-02"))
	if err != nil {
		return false, fmt.Errorf("assinatura: lembrete: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
