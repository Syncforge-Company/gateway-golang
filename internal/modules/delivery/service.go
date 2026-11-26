// Package delivery delivers the gateway's events to each application's address,
// signed with that application's secret.
package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/crypto/hmacsig"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Apps is what delivery needs from the registry.
type Apps interface {
	ByID(ctx context.Context, id string) (entities.Application, error)
	Secret(ctx context.Context, appID string) ([]byte, error)
}

// Deliverer posts one event to its application.
type Deliverer struct {
	Apps   Apps
	HTTP   *http.Client // 10 s timeout
	Clock  clock.Clock
	Logger *slog.Logger
}

// Deliver sends the event. 2xx is done; 4xx (except 408 and 429) will never work, so
// it is permanent; anything else is retried through the waiting queues, which keeps a
// slow application from holding the others.
func (d *Deliverer) Deliver(ctx context.Context, msg rabbitmq.Message) error {
	var ev struct {
		EventID       string `json:"event_id"`
		ApplicationID string `json:"application_id"`
	}
	if err := json.Unmarshal(msg.Body, &ev); err != nil || ev.ApplicationID == "" {
		return fmt.Errorf("evento inválido: %w", rabbitmq.ErrPermanent)
	}
	a, err := d.Apps.ByID(ctx, ev.ApplicationID)
	if errors.Is(err, utils.ErrApplicationNotFound) {
		return fmt.Errorf("aplicação %s não existe: %w", ev.ApplicationID, rabbitmq.ErrPermanent)
	}
	if err != nil {
		return err
	}
	if !a.Active {
		if d.Logger != nil {
			d.Logger.Info("webhooks: aplicação desativada, evento não entregue", "app", a.Slug, "type", msg.RoutingKey)
		}
		return nil
	}
	secret, err := d.Apps.Secret(ctx, a.ID)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.EventsURL, bytes.NewReader(msg.Body))
	if err != nil {
		return fmt.Errorf("endereço de eventos inválido: %w", rabbitmq.ErrPermanent)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-App", a.Slug)
	req.Header.Set("X-Event-Id", ev.EventID)
	req.Header.Set("X-Signature", hmacsig.Sign(secret, d.Clock.Now(), msg.Body))

	res, err := d.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("webhooks: %s não respondeu: %w", a.Slug, err)
	}
	res.Body.Close()
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode >= 400 && res.StatusCode < 500 && res.StatusCode != http.StatusRequestTimeout && res.StatusCode != http.StatusTooManyRequests:
		return fmt.Errorf("webhooks: %s recusou com %d: %w", a.Slug, res.StatusCode, rabbitmq.ErrPermanent)
	default:
		return fmt.Errorf("webhooks: %s respondeu %d", a.Slug, res.StatusCode)
	}
}
