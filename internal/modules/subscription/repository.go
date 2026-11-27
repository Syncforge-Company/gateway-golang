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

// Repository é o SQL das assinaturas, dos documentos que usaram o teste e dos lembretes
// enviados. Todo método recebe a transação: quem chama decide o que vai junto num
// commit. Os dados do cliente são sempre filtrados pela aplicação da chamada.
type Repository struct{}

const columns = `id, application_id, customer_ref, customer_name, document, email, plan, period,
	price_cents, custom_price, status, pay_method, trial_ends_at, current_period_end, anchor_day,
	cancel_at_period_end, canceled_at, version, customer_address`

func scan(row pgx.Row) (entities.Subscription, error) {
	var s entities.Subscription
	var trialEnds, periodEnd *time.Time
	err := row.Scan(&s.ID, &s.ApplicationID, &s.Customer.Ref, &s.Customer.Name, &s.Customer.Document,
		&s.Customer.Email, &s.Plan, &s.Period, &s.PriceCents, &s.CustomPrice, &s.Status, &s.PayMethod,
		&trialEnds, &periodEnd, &s.AnchorDay, &s.CancelAtPeriodEnd, &s.CanceledAt, &s.Version, &s.Customer.Address)
	s.TrialEndsAt, s.CurrentPeriodEnd = database.FromNull(trialEnds), database.FromNull(periodEnd)
	return s, database.NotFound(err)
}

func list(rows pgx.Rows, err error) ([]entities.Subscription, error) {
	return database.Collect(rows, err, scan)
}

// Insert cria a linha e preenche s.ID.
func (Repository) Insert(ctx context.Context, tx pgx.Tx, s *entities.Subscription) error {
	err := tx.QueryRow(ctx, `
		INSERT INTO subscriptions (application_id, customer_ref, customer_name, document, email, plan, period,
			price_cents, custom_price, status, pay_method, trial_ends_at, current_period_end, anchor_day,
			cancel_at_period_end, canceled_at, version, customer_address)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		RETURNING id`,
		s.ApplicationID, s.Customer.Ref, s.Customer.Name, s.Customer.Document, s.Customer.Email, s.Plan, s.Period,
		s.PriceCents, s.CustomPrice, s.Status, s.PayMethod, database.NullTime(s.TrialEndsAt), database.NullTime(s.CurrentPeriodEnd),
		s.AnchorDay, s.CancelAtPeriodEnd, s.CanceledAt, s.Version, s.Customer.Address).Scan(&s.ID)
	if err != nil {
		return fmt.Errorf("assinatura: inserir: %w", err)
	}
	return nil
}

// GetForUpdate trava a assinatura do cliente nesta aplicação.
func (Repository) GetForUpdate(ctx context.Context, tx pgx.Tx, appID, customerRef string) (entities.Subscription, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM subscriptions
		WHERE application_id = $1 AND customer_ref = $2 FOR UPDATE`, appID, customerRef))
}

// Get lê a assinatura do cliente nesta aplicação sem travar a linha (só para leitura).
func (Repository) Get(ctx context.Context, tx pgx.Tx, appID, customerRef string) (entities.Subscription, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM subscriptions
		WHERE application_id = $1 AND customer_ref = $2`, appID, customerRef))
}

// GetByIDForUpdate trava uma assinatura achada por uma fatura ou uma recorrência (os
// avisos do banco não sabem a aplicação: a linha sabe).
func (Repository) GetByIDForUpdate(ctx context.Context, tx pgx.Tx, id string) (entities.Subscription, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM subscriptions WHERE id = $1 FOR UPDATE`, id))
}

// Save grava a assinatura se ela mudou desde oldVersion (um caso de uso que não mudou
// nada não grava nada).
func (r Repository) Save(ctx context.Context, tx pgx.Tx, s entities.Subscription, oldVersion int64) error {
	if s.Version == oldVersion {
		return nil
	}
	return r.Update(ctx, tx, s, oldVersion)
}

// Update salva s se ninguém a mudou desde oldVersion (trava otimista).
func (Repository) Update(ctx context.Context, tx pgx.Tx, s entities.Subscription, oldVersion int64) error {
	tag, err := tx.Exec(ctx, `
		UPDATE subscriptions SET customer_name=$3, document=$4, email=$5, plan=$6, period=$7, price_cents=$8,
			custom_price=$9, status=$10, pay_method=$11, trial_ends_at=$12, current_period_end=$13, anchor_day=$14,
			cancel_at_period_end=$15, canceled_at=$16, version=$17, customer_address=$18, updated_at=now()
		WHERE id = $1 AND version = $2`,
		s.ID, oldVersion, s.Customer.Name, s.Customer.Document, s.Customer.Email, s.Plan, s.Period, s.PriceCents,
		s.CustomPrice, s.Status, s.PayMethod, database.NullTime(s.TrialEndsAt), database.NullTime(s.CurrentPeriodEnd), s.AnchorDay,
		s.CancelAtPeriodEnd, s.CanceledAt, s.Version, s.Customer.Address)
	if err != nil {
		return fmt.Errorf("assinatura: atualizar: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return database.ErrConflict
	}
	return nil
}

// SetCustomerAddress guarda o endereço que a aplicação mandou para um cliente que já tem
// assinatura. Não sobe a Version: o endereço não muda nada que a aplicação acompanhe.
func (Repository) SetCustomerAddress(ctx context.Context, tx pgx.Tx, id string, a *entities.Address) error {
	_, err := tx.Exec(ctx, `UPDATE subscriptions SET customer_address = $2, updated_at = now() WHERE id = $1`, id, a)
	if err != nil {
		return fmt.Errorf("assinatura: guardar endereço: %w", err)
	}
	return nil
}

// CustomerFor lê o contato do cliente (para os e-mails), só nesta aplicação.
func (Repository) CustomerFor(ctx context.Context, tx pgx.Tx, appID, customerRef string) (entities.Customer, error) {
	var c entities.Customer
	err := tx.QueryRow(ctx, `SELECT customer_ref, customer_name, document, email FROM subscriptions
		WHERE application_id = $1 AND customer_ref = $2`, appID, customerRef).Scan(&c.Ref, &c.Name, &c.Document, &c.Email)
	return c, database.NotFound(err)
}

// ClaimTrialDocument registra o teste do documento; um segundo é utils.ErrTrialUsed.
func (Repository) ClaimTrialDocument(ctx context.Context, tx pgx.Tx, appID, document, customerRef string) error {
	_, err := tx.Exec(ctx, `INSERT INTO trial_documents (application_id, document, customer_ref) VALUES ($1,$2,$3)`,
		appID, document, customerRef)
	if database.IsUniqueViolation(err) {
		return utils.ErrTrialUsed
	}
	return err
}

// TrialsEndingBefore lista os testes da aplicação que terminam em t ou antes.
func (Repository) TrialsEndingBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM subscriptions
		WHERE application_id = $1 AND status = 'trialing' AND trial_ends_at <= $2 ORDER BY trial_ends_at`, appID, t))
}

// ActiveDueWithin lista as assinaturas ativas que renovam (sem cancelamento pedido) com
// o período terminando em t ou antes.
func (Repository) ActiveDueWithin(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM subscriptions
		WHERE application_id = $1 AND status = 'active' AND NOT cancel_at_period_end AND current_period_end <= $2
		ORDER BY current_period_end`, appID, t))
}

// PastDueBefore lista as assinaturas em atraso cuja fatura avulsa em aberto vence antes de t.
func (Repository) PastDueBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM subscriptions s
		WHERE s.application_id = $1 AND s.status = 'past_due' AND EXISTS (
			SELECT 1 FROM invoices i WHERE i.subscription_id = s.id AND i.status = 'open'
			AND i.method <> 'automatic' AND i.due_date < $2)`, appID, t))
}

// EndingPeriodsBefore lista as assinaturas que pediram o cancelamento e cujo período terminou.
func (Repository) EndingPeriodsBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Subscription, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM subscriptions
		WHERE application_id = $1 AND cancel_at_period_end AND status <> 'canceled' AND current_period_end <= $2`, appID, t))
}

// MarkReminderSent registra um lembrete; false quando ele já foi enviado naquele dia.
func (Repository) MarkReminderSent(ctx context.Context, tx pgx.Tx, subID, kind string, day time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO reminders_sent (subscription_id, kind, day) VALUES ($1,$2,$3)
		ON CONFLICT DO NOTHING`, subID, kind, utils.LocalDate(day).Format("2006-01-02"))
	if err != nil {
		return false, fmt.Errorf("assinatura: lembrete: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
