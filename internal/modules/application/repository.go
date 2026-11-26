package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Repository is the SQL of the applications table. It works on the pool: an
// application is never written together with a customer's data.
type Repository struct {
	Pool *pgxpool.Pool
}

const columns = `id, slug, name, events_url, sender_name, reply_to, panel_url, invoice_description, policy, active`

func scan(row pgx.Row) (entities.Application, error) {
	var a entities.Application
	var policy []byte
	err := row.Scan(&a.ID, &a.Slug, &a.Name, &a.EventsURL, &a.SenderName, &a.ReplyTo, &a.PanelURL,
		&a.InvoiceDescription, &policy, &a.Active)
	if errors.Is(err, pgx.ErrNoRows) {
		return entities.Application{}, utils.ErrApplicationNotFound
	}
	if err != nil {
		return entities.Application{}, err
	}
	if err := json.Unmarshal(policy, &a.Overrides); err != nil {
		return entities.Application{}, fmt.Errorf("aplicação: política inválida no banco: %w", err)
	}
	return a, nil
}

// Insert creates the application with its sealed secret.
func (r *Repository) Insert(ctx context.Context, n entities.NewApplication, sealed []byte) (entities.Application, error) {
	policy, err := json.Marshal(n.Overrides)
	if err != nil {
		return entities.Application{}, err
	}
	a, err := scan(r.Pool.QueryRow(ctx, `
		INSERT INTO applications (slug, name, secret_sealed, events_url, sender_name, reply_to, panel_url, invoice_description, policy)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+columns,
		n.Slug, n.Name, sealed, n.EventsURL, n.SenderName, n.ReplyTo, n.PanelURL, n.InvoiceDescription, policy))
	if database.IsUniqueViolation(err) {
		return entities.Application{}, utils.ErrSlugTaken
	}
	if err != nil {
		return entities.Application{}, fmt.Errorf("aplicação: criar: %w", err)
	}
	return a, nil
}

// List returns every application, never with the secret.
func (r *Repository) List(ctx context.Context) ([]entities.Application, error) {
	rows, err := r.Pool.Query(ctx, `SELECT `+columns+` FROM applications ORDER BY slug`)
	return database.Collect(rows, err, scan)
}

// BySlug finds an application by slug.
func (r *Repository) BySlug(ctx context.Context, slug string) (entities.Application, error) {
	return scan(r.Pool.QueryRow(ctx, `SELECT `+columns+` FROM applications WHERE slug = $1`, slug))
}

// ByID finds an application by id.
func (r *Repository) ByID(ctx context.Context, id string) (entities.Application, error) {
	return scan(r.Pool.QueryRow(ctx, `SELECT `+columns+` FROM applications WHERE id = $1`, id))
}

// SealedSecret reads the sealed HMAC secret.
func (r *Repository) SealedSecret(ctx context.Context, appID string) ([]byte, error) {
	var sealed []byte
	err := r.Pool.QueryRow(ctx, `SELECT secret_sealed FROM applications WHERE id = $1`, appID).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, utils.ErrApplicationNotFound
	}
	return sealed, err
}

// SetSecret replaces the sealed secret.
func (r *Repository) SetSecret(ctx context.Context, slug string, sealed []byte) error {
	tag, err := r.Pool.Exec(ctx, `UPDATE applications SET secret_sealed = $2, updated_at = now() WHERE slug = $1`, slug, sealed)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return utils.ErrApplicationNotFound
	}
	return nil
}

// Update saves the editable fields.
func (r *Repository) Update(ctx context.Context, n entities.NewApplication) (entities.Application, error) {
	policy, err := json.Marshal(n.Overrides)
	if err != nil {
		return entities.Application{}, err
	}
	return scan(r.Pool.QueryRow(ctx, `
		UPDATE applications SET name=$2, events_url=$3, sender_name=$4, reply_to=$5, panel_url=$6,
			invoice_description=$7, policy=$8, updated_at=now()
		WHERE slug = $1 RETURNING `+columns,
		n.Slug, n.Name, n.EventsURL, n.SenderName, n.ReplyTo, n.PanelURL, n.InvoiceDescription, policy))
}

// SetActive activates or deactivates an application.
func (r *Repository) SetActive(ctx context.Context, slug string, active bool) error {
	tag, err := r.Pool.Exec(ctx, `UPDATE applications SET active = $2, updated_at = now() WHERE slug = $1`, slug, active)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return utils.ErrApplicationNotFound
	}
	return nil
}
