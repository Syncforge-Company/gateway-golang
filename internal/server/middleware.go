package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/crypto/hmacsig"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

const (
	// MaxBody é o maior corpo que a API lê (1 MB).
	MaxBody         = 1 << 20
	signatureWindow = 5 * time.Minute
)

type ctxKey struct{}

// ApplicationFrom devolve a aplicação autenticada nesta requisição.
func ApplicationFrom(ctx context.Context) entities.Application {
	a, _ := ctx.Value(ctxKey{}).(entities.Application)
	return a
}

// Authenticate acha a aplicação pelo X-App, confere o X-Signature com o segredo dela e
// guarda a aplicação no contexto. Desconhecida, desativada ou mal assinada: o mesmo
// 401, para a resposta não dizer qual.
func (s *Server) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unauthorized := func() { WriteError(w, http.StatusUnauthorized, "unauthorized", "Não autorizado.") }

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
		if err != nil {
			WriteError(w, http.StatusRequestEntityTooLarge, "body_too_large", "Corpo grande demais.")
			return
		}
		slug, header := r.Header.Get("X-App"), r.Header.Get("X-Signature")
		if slug == "" || header == "" {
			unauthorized()
			return
		}
		a, err := s.Apps.BySlug(r.Context(), slug)
		if errors.Is(err, utils.ErrApplicationNotFound) {
			unauthorized()
			return
		}
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		if !a.Active {
			unauthorized()
			return
		}
		secret, err := s.Apps.Secret(r.Context(), a.ID)
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		if hmacsig.Verify(secret, header, body, s.Clock.Now(), signatureWindow) != nil {
			unauthorized()
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, a)))
	})
}

// Authed registra uma rota atrás do Authenticate.
func (s *Server) Authed(mux *http.ServeMux, pattern string, h http.HandlerFunc) {
	mux.Handle(pattern, s.Authenticate(h))
}
