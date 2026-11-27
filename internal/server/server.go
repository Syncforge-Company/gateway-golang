// O pacote server é a base da API HTTP: as respostas em JSON, os erros de validação,
// o mapa dos erros de negócio para respostas HTTP, a autenticação HMAC das aplicações e
// as rotas de saúde. Cada módulo registra as próprias rotas no seu controller.go; o
// internal/app junta todas.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Applications é o que a autenticação precisa do cadastro de aplicações.
type Applications interface {
	BySlug(ctx context.Context, slug string) (entities.Application, error)
	Secret(ctx context.Context, appID string) ([]byte, error)
}

// Server guarda o que todos os controllers compartilham.
type Server struct {
	Apps   Applications
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Logger *slog.Logger
}

// RegisterRoutes adiciona as rotas que não são de nenhum módulo: "/" e o healthcheck.
// Os padrões levam o método, e "{$}" quer dizer exatamente "/".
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

// WriteJSON responde com o status e o corpo em JSON.
func WriteJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// WriteError responde {"error": code, "message": message}.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, map[string]string{"error": code, "message": message})
}

// BadRequest é um problema de validação, respondido com 400 e a sua mensagem.
type BadRequest string

func (b BadRequest) Error() string { return string(b) }

// WrapBad transforma um erro de leitura num BadRequest.
func WrapBad(err error) error {
	if err == nil {
		return nil
	}
	return BadRequest(err.Error())
}

// Decode lê o corpo JSON em v.
func Decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return BadRequest("corpo JSON inválido")
	}
	return nil
}

// Invalid responde err e devolve true quando há um: 400 para um BadRequest, a resposta
// de negócio nos outros casos (Fail).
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

// Fail traduz o erro de um caso de uso na resposta HTTP. Qualquer erro inesperado é um
// 500 sem detalhes internos; os detalhes vão só para o log.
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
	case errors.Is(err, utils.ErrCheckoutNotFound):
		WriteError(w, http.StatusNotFound, "not_found", "Checkout não encontrado.")
	case errors.Is(err, utils.ErrCheckoutExpired):
		WriteError(w, http.StatusGone, "expired", "Este checkout expirou. Volte à aplicação para começar de novo.")
	case errors.Is(err, utils.ErrMethodNotOffered):
		WriteError(w, http.StatusBadRequest, "method_not_offered", "Este checkout não oferece essa forma de pagamento.")
	case errors.Is(err, utils.ErrInvalidReturnURL):
		WriteError(w, http.StatusBadRequest, "invalid_return_url", "success_url e cancel_url precisam estar no domínio do painel da aplicação, em https.")
	case errors.Is(err, bank.ErrNotSupported):
		WriteError(w, http.StatusBadRequest, "method_not_offered", "Esta forma de pagamento ainda não está disponível.")
	case errors.Is(err, utils.ErrBoletoNotFound):
		WriteError(w, http.StatusNotFound, "not_found", "Boleto não encontrado.")
	case errors.Is(err, utils.ErrAddressRequired):
		WriteError(w, http.StatusBadRequest, "address_required", "O boleto precisa do endereço do cliente (customer.address).")
	default:
		if s.Logger != nil {
			s.Logger.Error("api: erro interno", "path", r.URL.Path, "err", err)
		}
		WriteError(w, http.StatusInternalServerError, "internal", "Erro interno.")
	}
}
