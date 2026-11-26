// Package server is the base of the HTTP API: the JSON answers, the validation
// errors, the map from business errors to HTTP answers, the HMAC authentication of
// the applications and the health routes. Each module registers its own routes in
// its controller.go; internal/app puts them together.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Applications is what the authentication needs from the application registry.
type Applications interface {
	BySlug(ctx context.Context, slug string) (entities.Application, error)
	Secret(ctx context.Context, appID string) ([]byte, error)
}

// Server holds what every controller shares.
type Server struct {
	Apps   Applications
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Logger *slog.Logger
}

// RegisterRoutes adds the routes that belong to no module: "/" and the health check.
// Patterns carry the method and "{$}" means exactly "/".
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]string{"service": "syncforge-gateway", "status": "ok"})
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := database.Ping(r.Context(), s.Pool); err != nil {
			WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "degraded", "database": "down"})
			return
		}
		WriteJSON(w, http.StatusOK, map[string]string{"status": "ok", "database": "up"})
	})
}

// WriteJSON answers with status and body as JSON.
func WriteJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// WriteError answers {"error": code, "message": message}.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, map[string]string{"error": code, "message": message})
}

// BadRequest is a validation problem, answered with 400 and its message.
type BadRequest string

func (b BadRequest) Error() string { return string(b) }

// WrapBad turns a parse error into a BadRequest.
func WrapBad(err error) error {
	if err == nil {
		return nil
	}
	return BadRequest(err.Error())
}

// Decode reads the JSON body into v.
func Decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return BadRequest("corpo JSON inválido")
	}
	return nil
}

// Invalid answers err and returns true when there is one: 400 for a BadRequest, the
// business answer otherwise (Fail).
func (s *Server) Invalid(w http.ResponseWriter, r *http.Request, err error) bool {
	var br BadRequest
	if errors.As(err, &br) {
		WriteError(w, http.StatusBadRequest, "invalid_request", br.Error())
		return true
	}
	if err != nil {
		s.Fail(w, r, err)
		return true
	}
	return false
}

// Fail maps a use case error to the HTTP answer. Anything unexpected is a 500 without
// internal details; the details go to the log only.
func (s *Server) Fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, utils.ErrCustomerNotFound):
		WriteError(w, http.StatusNotFound, "not_found", "Cliente não encontrado.")
	case errors.Is(err, utils.ErrTrialUsed):
		WriteError(w, http.StatusConflict, "trial_used", "Este documento já usou o teste grátis.")
	case errors.Is(err, utils.ErrNoTrial):
		WriteError(w, http.StatusConflict, "no_trial", "Esta aplicação não tem teste grátis.")
	case errors.Is(err, utils.ErrAlreadySubscribed):
		WriteError(w, http.StatusConflict, "already_subscribed", "O cliente já tem assinatura.")
	case errors.Is(err, utils.ErrAlreadyAutomatic):
		WriteError(w, http.StatusConflict, "already_automatic", "A assinatura já está no Pix Automático.")
	case errors.Is(err, utils.ErrInvalidTransition):
		WriteError(w, http.StatusConflict, "invalid_transition", "A assinatura não permite esta operação agora.")
	default:
		if s.Logger != nil {
			s.Logger.Error("api: erro interno", "path", r.URL.Path, "err", err)
		}
		WriteError(w, http.StatusInternalServerError, "internal", "Erro interno.")
	}
}
