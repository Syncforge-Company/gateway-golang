package invoice

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// Repository is the SQL of the invoices table. Every method receives the
// transaction: the caller decides what goes together in one commit.
type Repository struct{}

const columns = `id, application_id, subscription_id, plan, period, amount_cents, method, due_date,
	period_start, period_end, status, bank_charge_id, pix_copy_paste, boleto_line, boleto_url, paid_at, retries, failed_at`

func scan(row pgx.Row) (entities.Invoice, error) {
	var i entities.Invoice
	var charge *string
	err := row.Scan(&i.ID, &i.ApplicationID, &i.SubscriptionID, &i.Plan, &i.Period, &i.AmountCents, &i.Method,
		&i.DueDate, &i.PeriodStart, &i.PeriodEnd, &i.Status, &charge, &i.PixCopyPaste, &i.BoletoLine, &i.BoletoURL,
		&i.PaidAt, &i.Retries, &i.FailedAt)
	i.BankChargeID = database.FromNullString(charge)
	return i, database.NotFound(err)
}

func list(rows pgx.Rows, err error) ([]entities.Invoice, error) {
	return database.Collect(rows, err, scan)
}

// Insert creates the row and sets inv.ID.
func (Repository) Insert(ctx context.Context, tx pgx.Tx, inv *entities.Invoice) error {
	err := tx.QueryRow(ctx, `
		INSERT INTO invoices (application_id, subscription_id, plan, period, amount_cents, method, due_date,
			period_start, period_end, status, bank_charge_id, pix_copy_paste, boleto_line, boleto_url, paid_at, retries, failed_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING id`,
		inv.ApplicationID, inv.SubscriptionID, inv.Plan, inv.Period, inv.AmountCents, inv.Method, inv.DueDate,
		inv.PeriodStart, inv.PeriodEnd, inv.Status, database.EmptyNull(inv.BankChargeID), inv.PixCopyPaste, inv.BoletoLine,
		inv.BoletoURL, inv.PaidAt, inv.Retries, inv.FailedAt).Scan(&inv.ID)
	if err != nil {
		return fmt.Errorf("fatura: inserir: %w", err)
	}
	return nil
}

// Update saves the invoice.
func (Repository) Update(ctx context.Context, tx pgx.Tx, inv entities.Invoice) error {
	_, err := tx.Exec(ctx, `UPDATE invoices SET status=$2, bank_charge_id=$3, pix_copy_paste=$4, boleto_line=$5,
		boleto_url=$6, paid_at=$7, retries=$8, failed_at=$9, updated_at=now() WHERE id = $1`,
		inv.ID, inv.Status, database.EmptyNull(inv.BankChargeID), inv.PixCopyPaste, inv.BoletoLine, inv.BoletoURL,
		inv.PaidAt, inv.Retries, inv.FailedAt)
	if err != nil {
		return fmt.Errorf("fatura: atualizar: %w", err)
	}
	return nil
}

// GetByChargeForUpdate finds the invoice of a bank charge (the webhook does not know
// the application: the invoice says).
func (Repository) GetByChargeForUpdate(ctx context.Context, tx pgx.Tx, chargeID string) (entities.Invoice, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM invoices WHERE bank_charge_id = $1 FOR UPDATE`, chargeID))
}

// GetForUpdate locks an invoice by id.
func (Repository) GetForUpdate(ctx context.Context, tx pgx.Tx, id string) (entities.Invoice, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM invoices WHERE id = $1 FOR UPDATE`, id))
}

// OpenFor returns the subscription's open invoice, if any.
func (Repository) OpenFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Invoice, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM invoices
		WHERE subscription_id = $1 AND status = 'open' ORDER BY due_date DESC LIMIT 1`, subID))
}

// ListFor lists the subscription's invoices, newest first, only in this application.
func (Repository) ListFor(ctx context.Context, tx pgx.Tx, appID, subID string) ([]entities.Invoice, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM invoices
		WHERE application_id = $1 AND subscription_id = $2 ORDER BY due_date DESC`, appID, subID))
}

// OpenDueBefore lists the application's open invoices due before t.
func (Repository) OpenDueBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Invoice, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM invoices
		WHERE application_id = $1 AND status = 'open' AND due_date < $2 ORDER BY due_date`, appID, t))
}

// FailedAutomatic lists open Pix Automático invoices whose last attempt failed.
func (Repository) FailedAutomatic(ctx context.Context, tx pgx.Tx, appID string) ([]entities.Invoice, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM invoices
		WHERE application_id = $1 AND status = 'open' AND method = 'automatic' AND failed_at IS NOT NULL`, appID))
}

// AllOpen lists every open invoice with a bank charge (for the daily check).
func (Repository) AllOpen(ctx context.Context, tx pgx.Tx) ([]entities.Invoice, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM invoices
		WHERE status = 'open' AND bank_charge_id IS NOT NULL`))
}
