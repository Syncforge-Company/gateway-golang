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
	// MaxBody is the largest body the API reads (1 MB).
	MaxBody         = 1 << 20
	signatureWindow = 5 * time.Minute
)

type ctxKey struct{}

// ApplicationFrom returns the application authenticated for this request.
func ApplicationFrom(ctx context.Context) entities.Application {
	a, _ := ctx.Value(ctxKey{}).(entities.Application)
	return a
}

// Authenticate finds the application by X-App, checks X-Signature with its secret and
// keeps the application in the context. Unknown, inactive or badly signed: the same
// 401, so the answer does not tell which.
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

// Authed registers a route behind Authenticate.
func (s *Server) Authed(mux *http.ServeMux, pattern string, h http.HandlerFunc) {
	mux.Handle(pattern, s.Authenticate(h))
}
