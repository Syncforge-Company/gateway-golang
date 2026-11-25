// Package httpapi is the gateway's HTTP API: the applications' routes (authenticated
// by HMAC), the bank's webhook and, with the simulated bank, the development routes.
// Handlers are thin: decode, validate, call the service, answer.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/billing"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/platform/postgres"
)

// Registry is what the API needs from the application registry.
type Registry interface {
	BySlug(ctx context.Context, slug string) (apps.Application, error)
	Secret(ctx context.Context, appID string) ([]byte, error)
}

// Server holds the API's dependencies. Sim is set only with GATEWAY_BANK=simulated,
// and only then the /dev/bank routes exist.
type Server struct {
	Registry      Registry
	Service       *app.Service
	Pool          *pgxpool.Pool
	Sim           *simulated.Bank
	WebhookSecret string
	Clock         clock.Clock
	Logger        *slog.Logger
}

// Handler builds the routes. Patterns carry the method and "{$}" means exactly "/".
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"service": "syncforge-gateway", "status": "ok"})
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := postgres.Ping(r.Context(), s.Pool); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "degraded", "database": "down"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "database": "up"})
	})

	authed := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.authenticate(h)) }
	authed("POST /v1/customers/{ref}/trial", s.trial)
	authed("POST /v1/customers/{ref}/subscribe", s.subscribe)
	authed("PUT /v1/customers/{ref}/pay-method", s.payMethod)
	authed("POST /v1/customers/{ref}/cancel", s.cancel)
	authed("GET /v1/customers/{ref}/subscription", s.subscription)
	authed("PUT /v1/customers/{ref}/price", s.price)
	authed("POST /v1/customers/{ref}/migrate", s.migrate)

	mux.HandleFunc("POST /webhooks/bank", s.bankWebhook)

	if s.Sim != nil {
		s.devRoutes(mux)
	}
	return mux
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": code, "message": message})
}

// fail maps a use case error to the HTTP answer. Anything unexpected is a 500 without
// internal details; the details go to the log only.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, app.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Cliente não encontrado.")
	case errors.Is(err, app.ErrTrialUsed):
		writeError(w, http.StatusConflict, "trial_used", "Este documento já usou o teste grátis.")
	case errors.Is(err, billing.ErrNoTrial):
		writeError(w, http.StatusConflict, "no_trial", "Esta aplicação não tem teste grátis.")
	case errors.Is(err, app.ErrAlreadySubscribed):
		writeError(w, http.StatusConflict, "already_subscribed", "O cliente já tem assinatura.")
	case errors.Is(err, app.ErrAlreadyAutomatic):
		writeError(w, http.StatusConflict, "already_automatic", "A assinatura já está no Pix Automático.")
	case errors.Is(err, billing.ErrInvalidTransition):
		writeError(w, http.StatusConflict, "invalid_transition", "A assinatura não permite esta operação agora.")
	default:
		if s.Logger != nil {
			s.Logger.Error("api: erro interno", "path", r.URL.Path, "err", err)
		}
		writeError(w, http.StatusInternalServerError, "internal", "Erro interno.")
	}
}
