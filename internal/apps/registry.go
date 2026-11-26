package apps

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/crypto/secretbox"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

var (
	// ErrNotFound means no application with that slug or id.
	ErrNotFound = errors.New("aplicação não encontrada")
	// ErrSlugTaken means another application already uses the slug.
	ErrSlugTaken = errors.New("slug já usado por outra aplicação")
)

// Registry reads and writes the applications. Key seals their secrets; Env decides
// which event addresses are accepted.
type Registry struct {
	Pool *pgxpool.Pool
	Key  [32]byte
	Env  string
}

// Patch changes only the fields that are set.
type Patch struct {
	Name               *string
	EventsURL          *string
	SenderName         *string
	ReplyTo            *string
	PanelURL           *string
	InvoiceDescription *string
	Overrides          *entities.PolicyOverrides
}

const appColumns = `id, slug, name, events_url, sender_name, reply_to, panel_url, invoice_description, policy, active`

func scanApp(row pgx.Row) (entities.Application, error) {
	var a entities.Application
	var policy []byte
	err := row.Scan(&a.ID, &a.Slug, &a.Name, &a.EventsURL, &a.SenderName, &a.ReplyTo, &a.PanelURL,
		&a.InvoiceDescription, &policy, &a.Active)
	if errors.Is(err, pgx.ErrNoRows) {
		return entities.Application{}, ErrNotFound
	}
	if err != nil {
		return entities.Application{}, err
	}
	if err := json.Unmarshal(policy, &a.Overrides); err != nil {
		return entities.Application{}, fmt.Errorf("apps: política inválida no banco: %w", err)
	}
	return a, nil
}

// newSecret is 32 random bytes in base64url. The application uses this exact string
// as its HMAC key.
func newSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("apps: gerar segredo: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// Create registers an application and returns its secret, which is shown only now.
func (r *Registry) Create(ctx context.Context, n entities.NewApplication) (entities.Application, string, error) {
	if err := n.Validate(r.Env); err != nil {
		return entities.Application{}, "", err
	}
	secret, err := newSecret()
	if err != nil {
		return entities.Application{}, "", err
	}
	sealed, err := secretbox.Seal(r.Key, []byte(secret))
	if err != nil {
		return entities.Application{}, "", err
	}
	policy, err := json.Marshal(n.Overrides)
	if err != nil {
		return entities.Application{}, "", err
	}
	app, err := scanApp(r.Pool.QueryRow(ctx, `
		INSERT INTO applications (slug, name, secret_sealed, events_url, sender_name, reply_to, panel_url, invoice_description, policy)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+appColumns,
		n.Slug, n.Name, sealed, n.EventsURL, n.SenderName, n.ReplyTo, n.PanelURL, n.InvoiceDescription, policy))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return entities.Application{}, "", ErrSlugTaken
	}
	if err != nil {
		return entities.Application{}, "", fmt.Errorf("apps: criar: %w", err)
	}
	return app, secret, nil
}

// List returns every application, never with the secret.
func (r *Registry) List(ctx context.Context) ([]entities.Application, error) {
	rows, err := r.Pool.Query(ctx, `SELECT `+appColumns+` FROM applications ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entities.Application
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// BySlug finds an application by slug.
func (r *Registry) BySlug(ctx context.Context, slug string) (entities.Application, error) {
	return scanApp(r.Pool.QueryRow(ctx, `SELECT `+appColumns+` FROM applications WHERE slug = $1`, slug))
}

// ByID finds an application by id.
func (r *Registry) ByID(ctx context.Context, id string) (entities.Application, error) {
	return scanApp(r.Pool.QueryRow(ctx, `SELECT `+appColumns+` FROM applications WHERE id = $1`, id))
}

// Secret decrypts the application's HMAC secret.
func (r *Registry) Secret(ctx context.Context, appID string) ([]byte, error) {
	var sealed []byte
	err := r.Pool.QueryRow(ctx, `SELECT secret_sealed FROM applications WHERE id = $1`, appID).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return secretbox.Open(r.Key, sealed)
}

// RotateSecret replaces the secret and returns the new one, shown only now.
func (r *Registry) RotateSecret(ctx context.Context, slug string) (string, error) {
	secret, err := newSecret()
	if err != nil {
		return "", err
	}
	sealed, err := secretbox.Seal(r.Key, []byte(secret))
	if err != nil {
		return "", err
	}
	tag, err := r.Pool.Exec(ctx, `UPDATE applications SET secret_sealed = $2, updated_at = now() WHERE slug = $1`, slug, sealed)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", ErrNotFound
	}
	return secret, nil
}

// Update applies the patch, validating the result as a whole.
func (r *Registry) Update(ctx context.Context, slug string, p Patch) (entities.Application, error) {
	cur, err := r.BySlug(ctx, slug)
	if err != nil {
		return entities.Application{}, err
	}
	n := entities.NewApplication{Slug: cur.Slug, Name: cur.Name, EventsURL: cur.EventsURL, SenderName: cur.SenderName,
		ReplyTo: cur.ReplyTo, PanelURL: cur.PanelURL, InvoiceDescription: cur.InvoiceDescription, Overrides: cur.Overrides}
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	set(&n.Name, p.Name)
	set(&n.EventsURL, p.EventsURL)
	set(&n.SenderName, p.SenderName)
	set(&n.ReplyTo, p.ReplyTo)
	set(&n.PanelURL, p.PanelURL)
	set(&n.InvoiceDescription, p.InvoiceDescription)
	if p.Overrides != nil {
		n.Overrides = mergeOverrides(n.Overrides, *p.Overrides)
	}
	if err := n.Validate(r.Env); err != nil {
		return entities.Application{}, err
	}
	policy, err := json.Marshal(n.Overrides)
	if err != nil {
		return entities.Application{}, err
	}
	return scanApp(r.Pool.QueryRow(ctx, `
		UPDATE applications SET name=$2, events_url=$3, sender_name=$4, reply_to=$5, panel_url=$6,
			invoice_description=$7, policy=$8, updated_at=now()
		WHERE slug = $1 RETURNING `+appColumns,
		slug, n.Name, n.EventsURL, n.SenderName, n.ReplyTo, n.PanelURL, n.InvoiceDescription, policy))
}

func mergeOverrides(cur, p entities.PolicyOverrides) entities.PolicyOverrides {
	if p.TrialDays != nil {
		cur.TrialDays = p.TrialDays
	}
	if p.InvoiceLeadDays != nil {
		cur.InvoiceLeadDays = p.InvoiceLeadDays
	}
	if p.GraceDays != nil {
		cur.GraceDays = p.GraceDays
	}
	if p.DueReminderDays != nil {
		cur.DueReminderDays = p.DueReminderDays
	}
	if p.TrialReminderDays != nil {
		cur.TrialReminderDays = p.TrialReminderDays
	}
	return cur
}

// SetActive activates or deactivates an application.
func (r *Registry) SetActive(ctx context.Context, slug string, active bool) error {
	tag, err := r.Pool.Exec(ctx, `UPDATE applications SET active = $2, updated_at = now() WHERE slug = $1`, slug, active)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
