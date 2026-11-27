package checkout

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Repository é o SQL da tabela checkout_sessions. Todo método recebe a transação.
type Repository struct{}

const columns = `id, application_id, customer_ref, customer_name, document, email, plan, period, price_cents,
	methods, success_url, cancel_url, status, method, invoice_id, recurrence_id, authorization_qr,
	authorization_expires_at, expires_at, created_at, customer_address`

func scan(row pgx.Row) (entities.CheckoutSession, error) {
	var s entities.CheckoutSession
	var methods []string
	var method, invoiceID, recurrenceID, qr *string
	err := row.Scan(&s.ID, &s.ApplicationID, &s.Customer.Ref, &s.Customer.Name, &s.Customer.Document, &s.Customer.Email,
		&s.Plan, &s.Period, &s.PriceCents, &methods, &s.SuccessURL, &s.CancelURL, &s.Status, &method, &invoiceID,
		&recurrenceID, &qr, &s.AuthorizationExpiresAt, &s.ExpiresAt, &s.CreatedAt, &s.Customer.Address)
	if err != nil {
		if database.NotFound(err) == database.ErrNotFound {
			return s, utils.ErrCheckoutNotFound
		}
		return s, err
	}
	for _, m := range methods {
		s.Methods = append(s.Methods, entities.Method(m))
	}
	s.Method = entities.Method(database.FromNullString(method))
	s.InvoiceID, s.RecurrenceID = database.FromNullString(invoiceID), database.FromNullString(recurrenceID)
	s.AuthorizationQR = database.FromNullString(qr)
	return s, nil
}

// Insert cria a sessão e preenche s.ID.
func (Repository) Insert(ctx context.Context, tx pgx.Tx, s *entities.CheckoutSession) error {
	methods := make([]string, len(s.Methods))
	for i, m := range s.Methods {
		methods[i] = string(m)
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO checkout_sessions (application_id, customer_ref, customer_name, document, email, plan, period,
			price_cents, methods, success_url, cancel_url, status, expires_at, created_at, customer_address)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15) RETURNING id`,
		s.ApplicationID, s.Customer.Ref, s.Customer.Name, s.Customer.Document, s.Customer.Email, s.Plan, s.Period,
		s.PriceCents, methods, s.SuccessURL, s.CancelURL, s.Status, s.ExpiresAt, s.CreatedAt, s.Customer.Address).Scan(&s.ID)
	if err != nil {
		return fmt.Errorf("checkout: inserir: %w", err)
	}
	return nil
}

// Get lê a sessão sem travar (as consultas da tela). Um id que não é UUID é
// utils.ErrCheckoutNotFound, sem chegar ao banco.
func (Repository) Get(ctx context.Context, tx pgx.Tx, id string) (entities.CheckoutSession, error) {
	if !utils.IsUUID(id) {
		return entities.CheckoutSession{}, utils.ErrCheckoutNotFound
	}
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM checkout_sessions WHERE id = $1`, id))
}

// GetForUpdate trava a sessão: duas escolhas ao mesmo tempo esperam uma pela outra.
func (Repository) GetForUpdate(ctx context.Context, tx pgx.Tx, id string) (entities.CheckoutSession, error) {
	if !utils.IsUUID(id) {
		return entities.CheckoutSession{}, utils.ErrCheckoutNotFound
	}
	return scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM checkout_sessions WHERE id = $1 FOR UPDATE`, id))
}

// Update salva a forma escolhida e o pagamento.
func (Repository) Update(ctx context.Context, tx pgx.Tx, s entities.CheckoutSession) error {
	_, err := tx.Exec(ctx, `UPDATE checkout_sessions SET status=$2, method=$3, invoice_id=$4, recurrence_id=$5,
		authorization_qr=$6, authorization_expires_at=$7, updated_at=$8 WHERE id = $1`,
		s.ID, s.Status, database.EmptyNull(string(s.Method)), database.EmptyNull(s.InvoiceID),
		database.EmptyNull(s.RecurrenceID), database.EmptyNull(s.AuthorizationQR), s.AuthorizationExpiresAt, time.Now())
	if err != nil {
		return fmt.Errorf("checkout: atualizar: %w", err)
	}
	return nil
}
