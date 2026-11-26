package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/crypto/hmacsig"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

const (
	maxBody         = 1 << 20 // 1 MB
	signatureWindow = 5 * time.Minute
)

type ctxKey struct{}

// ApplicationFrom returns the application authenticated for this request.
func ApplicationFrom(ctx context.Context) entities.Application {
	a, _ := ctx.Value(ctxKey{}).(entities.Application)
	return a
}

// authenticate finds the application by X-App, checks X-Signature with its secret and
// keeps the application in the context. Unknown, inactive or badly signed: the same
// 401, so the answer does not tell which.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unauthorized := func() { writeError(w, http.StatusUnauthorized, "unauthorized", "Não autorizado.") }

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "Corpo grande demais.")
			return
		}
		slug, header := r.Header.Get("X-App"), r.Header.Get("X-Signature")
		if slug == "" || header == "" {
			unauthorized()
			return
		}
		a, err := s.Registry.BySlug(r.Context(), slug)
		if errors.Is(err, apps.ErrNotFound) {
			unauthorized()
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !a.Active {
			unauthorized()
			return
		}
		secret, err := s.Registry.Secret(r.Context(), a.ID)
		if err != nil {
			s.fail(w, r, err)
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
