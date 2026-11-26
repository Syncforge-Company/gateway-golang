package autopay

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// Repository é o SQL da tabela recurrences (autorizações do Pix Automático). Todo
// método recebe a transação.
type Repository struct{}

const columns = `id, application_id, subscription_id, bank_recurrence_id, plan, period, amount_cents,
	first_due_date, pay_first_now, status, expires_at, authorized_at, ended_at`

func scan(row pgx.Row) (entities.Recurrence, error) {
	var r entities.Recurrence
	var bankID *string
	err := row.Scan(&r.ID, &r.ApplicationID, &r.SubscriptionID, &bankID, &r.Plan, &r.Period, &r.AmountCents,
		&r.FirstDueDate, &r.PayFirstNow, &r.Status, &r.ExpiresAt, &r.AuthorizedAt, &r.EndedAt)
	r.BankRecurrenceID = database.FromNullString(bankID)
	return r, database.NotFound(err)
}

func list(rows pgx.Rows, err error) ([]entities.Recurrence, error) {
	return database.Collect(rows, err, scan)
}

// Insert cria a linha e preenche r.ID. Uma segunda recorrência viva para a mesma
// assinatura viola o índice único.
func (Repository) Insert(ctx context.Context, tx pgx.Tx, r *entities.Recurrence) error {
	err := tx.QueryRow(ctx, `
		INSERT INTO recurrences (application_id, subscription_id, bank_recurrence_id, plan, period, amount_cents,
			first_due_date, pay_first_now, status, expires_at, authorized_at, ended_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
		r.ApplicationID, r.SubscriptionID, database.EmptyNull(r.BankRecurrenceID), r.Plan, r.Period, r.AmountCents,
		r.FirstDueDate, r.PayFirstNow, r.Status, r.ExpiresAt, r.AuthorizedAt, r.EndedAt).Scan(&r.ID)
	if err != nil {
		return fmt.Errorf("recorrência: inserir: %w", err)
	}
	return nil
}

// Update salva a recorrência.
func (Repository) Update(ctx context.Context, tx pgx.Tx, r entities.Recurrence) error {
	_, err := tx.Exec(ctx, `UPDATE recurrences SET bank_recurrence_id=$2, status=$3, authorized_at=$4, ended_at=$5,
		updated_at=now() WHERE id = $1`, r.ID, database.EmptyNull(r.BankRecurrenceID), r.Status, r.AuthorizedAt, r.EndedAt)
	if err != nil {
		return fmt.Errorf("recorrência: atualizar: %w", err)
	}
	return nil
}

// LiveFor devolve a recorrência pendente ou autorizada da assinatura.
func (Repository) LiveFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM recurrences
		WHERE subscription_id = $1 AND status IN ('pending','authorized') FOR UPDATE`, subID))
}

// LastFor devolve a recorrência mais nova da assinatura, viva ou não.
func (Repository) LastFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM recurrences
		WHERE subscription_id = $1 ORDER BY created_at DESC LIMIT 1`, subID))
}

// Get lê uma recorrência pelo id sem travar a linha (só para leitura).
func (Repository) Get(ctx context.Context, tx pgx.Tx, id string) (entities.Recurrence, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM recurrences WHERE id = $1`, id))
}

// CurrentFor lê, sem travar, a recorrência que descreve o Pix Automático da assinatura:
// a viva, ou a mais nova quando nenhuma está viva (só para leitura).
func (Repository) CurrentFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM recurrences
		WHERE subscription_id = $1
		ORDER BY status IN ('pending','authorized') DESC, created_at DESC LIMIT 1`, subID))
}

// GetByBankIDForUpdate acha a recorrência de um aviso do banco.
func (Repository) GetByBankIDForUpdate(ctx context.Context, tx pgx.Tx, bankID string) (entities.Recurrence, error) {
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM recurrences WHERE bank_recurrence_id = $1 FOR UPDATE`, bankID))
}

// PendingExpiredBefore lista os QRs pendentes da aplicação que passaram da validade.
func (Repository) PendingExpiredBefore(ctx context.Context, tx pgx.Tx, appID string, t time.Time) ([]entities.Recurrence, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM recurrences
		WHERE application_id = $1 AND status = 'pending' AND expires_at <= $2`, appID, t))
}

// AllLive lista todas as recorrências vivas que o banco conhece (para a conferência diária).
func (Repository) AllLive(ctx context.Context, tx pgx.Tx) ([]entities.Recurrence, error) {
	return list(tx.Query(ctx, `SELECT `+columns+` FROM recurrences
		WHERE status IN ('pending','authorized') AND bank_recurrence_id IS NOT NULL`))
}
