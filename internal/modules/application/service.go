// O pacote application é o cadastro das aplicações da SyncForge que o gateway atende:
// cada uma é um inquilino com o seu segredo, endereço de eventos, marca nos e-mails e
// política. Os comandos da gatewayctl também moram aqui (cli.go).
package application

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/crypto/secretbox"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Service cadastra e lê as aplicações. Key cifra os segredos delas; Env decide quais
// endereços de eventos são aceitos.
type Service struct {
	Repo *Repository
	Key  [32]byte
	Env  string
}

// New monta o service sobre o pool.
func New(pool *pgxpool.Pool, key [32]byte, env string) *Service {
	return &Service{Repo: &Repository{Pool: pool}, Key: key, Env: env}
}

// Patch muda só os campos preenchidos.
type Patch struct {
	Name               *string
	EventsURL          *string
	SenderName         *string
	ReplyTo            *string
	PanelURL           *string
	InvoiceDescription *string
	Overrides          *entities.PolicyOverrides
}

// newSecret são 32 bytes aleatórios em base64url. A aplicação usa exatamente essa
// string como chave do HMAC.
func newSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("aplicação: gerar segredo: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// Create cadastra uma aplicação e devolve o segredo dela, mostrado só agora.
func (s *Service) Create(ctx context.Context, n entities.NewApplication) (entities.Application, string, error) {
	if err := n.Validate(s.Env); err != nil {
		return entities.Application{}, "", err
	}
	secret, err := newSecret()
	if err != nil {
		return entities.Application{}, "", err
	}
	sealed, err := secretbox.Seal(s.Key, []byte(secret))
	if err != nil {
		return entities.Application{}, "", err
	}
	a, err := s.Repo.Insert(ctx, n, sealed)
	if err != nil {
		return entities.Application{}, "", err
	}
	return a, secret, nil
}

// List devolve todas as aplicações, nunca com o segredo.
func (s *Service) List(ctx context.Context) ([]entities.Application, error) {
	return s.Repo.List(ctx)
}

// BySlug acha uma aplicação pelo slug.
func (s *Service) BySlug(ctx context.Context, slug string) (entities.Application, error) {
	return s.Repo.BySlug(ctx, slug)
}

// ByID acha uma aplicação pelo id.
func (s *Service) ByID(ctx context.Context, id string) (entities.Application, error) {
	return s.Repo.ByID(ctx, id)
}

// Secret decifra o segredo HMAC da aplicação.
func (s *Service) Secret(ctx context.Context, appID string) ([]byte, error) {
	sealed, err := s.Repo.SealedSecret(ctx, appID)
	if err != nil {
		return nil, err
	}
	return secretbox.Open(s.Key, sealed)
}

// RotateSecret troca o segredo e devolve o novo, mostrado só agora.
func (s *Service) RotateSecret(ctx context.Context, slug string) (string, error) {
	secret, err := newSecret()
	if err != nil {
		return "", err
	}
	sealed, err := secretbox.Seal(s.Key, []byte(secret))
	if err != nil {
		return "", err
	}
	if err := s.Repo.SetSecret(ctx, slug, sealed); err != nil {
		return "", err
	}
	return secret, nil
}

// Update aplica o patch e valida o resultado como um todo.
func (s *Service) Update(ctx context.Context, slug string, p Patch) (entities.Application, error) {
	cur, err := s.Repo.BySlug(ctx, slug)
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
	if err := n.Validate(s.Env); err != nil {
		return entities.Application{}, err
	}
	return s.Repo.Update(ctx, n)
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

// SetActive ativa ou desativa uma aplicação.
func (s *Service) SetActive(ctx context.Context, slug string, active bool) error {
	return s.Repo.SetActive(ctx, slug, active)
}

// ForEach roda fn para cada aplicação com a sua política efetiva e junta os erros, para
// a falha de uma aplicação não parar as outras.
func (s *Service) ForEach(ctx context.Context, defaults utils.Policy, fn func(entities.Application, utils.Policy) error) error {
	all, err := s.Repo.List(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range all {
		if err := fn(a, a.Policy(defaults)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a.Slug, err))
		}
	}
	return errors.Join(errs...)
}
