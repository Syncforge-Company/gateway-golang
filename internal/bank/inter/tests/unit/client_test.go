package unit

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/inter"
)

var ctx = context.Background()

func ok(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func TestClientNeedsItsCertificate(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("GET /ping", ok)

	c := f.client(t, cfg, roots)
	if err := c.Do(ctx, "GET", "/ping", nil, nil); err != nil {
		t.Fatalf("com o certificado certo: %v", err)
	}
	// outro Inter, que só aceita o certificado da própria integração: o nosso é recusado
	// no TLS (o cliente confia no servidor dele, então a recusa é do nosso certificado)
	other, _, otherRoots := newFakeInter(t)
	bad := other.client(t, cfg, otherRoots)
	err := bad.Do(ctx, "GET", "/ping", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "certificado") {
		t.Fatalf("com o certificado errado: %v", err)
	}
}

func TestTokenIsReused(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("GET /ping", ok)
	c := f.client(t, cfg, roots)
	for range 10 {
		if err := c.Do(ctx, "GET", "/ping", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.tokens.Load(); n != 1 {
		t.Fatalf("tokens pedidos = %d, want 1 (o Inter só deixa 5 por minuto)", n)
	}
	req, _ := f.last()
	if req.Header.Get("Authorization") != "Bearer tok-1" {
		t.Fatalf("Authorization = %q", req.Header.Get("Authorization"))
	}
}

func TestTokenIsRenewedBeforeExpiring(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("GET /ping", ok)
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	c := f.client(t, cfg, roots, inter.WithClock(func() time.Time { return now }))
	_ = c.Do(ctx, "GET", "/ping", nil, nil)
	now = now.Add(54 * time.Minute) // ainda falta mais de 5 min
	_ = c.Do(ctx, "GET", "/ping", nil, nil)
	if n := f.tokens.Load(); n != 1 {
		t.Fatalf("aos 54 min: %d tokens", n)
	}
	now = now.Add(2 * time.Minute) // falta menos de 5 min: renova
	_ = c.Do(ctx, "GET", "/ping", nil, nil)
	if n := f.tokens.Load(); n != 2 {
		t.Fatalf("aos 56 min: %d tokens, want 2", n)
	}
}

func TestConcurrentCallsShareOneToken(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("GET /ping", ok)
	c := f.client(t, cfg, roots)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = c.Do(ctx, "GET", "/ping", nil, nil)
		}()
	}
	wg.Wait()
	if n := f.tokens.Load(); n != 1 {
		t.Fatalf("20 chamadas ao mesmo tempo pediram %d tokens", n)
	}
}

func TestErrorsFromInter(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("POST /recusa", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"title":"Requisição inválida","status":400,"detail":"valor.original inválido"}`))
	})
	c := f.client(t, cfg, roots)

	err := c.Do(ctx, "POST", "/recusa", map[string]any{"x": 1}, nil)
	var apiErr *inter.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 400 || apiErr.Detail != "valor.original inválido" {
		t.Fatalf("erro = %#v", err)
	}
	if err := c.Do(ctx, "GET", "/nao-existe", nil, nil); !errors.Is(err, bank.ErrNotFound) {
		t.Fatalf("404 = %v, want bank.ErrNotFound", err)
	}
}

func TestAccountHeaderOnlyWhenConfigured(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("GET /ping", ok)
	_ = f.client(t, cfg, roots).Do(ctx, "GET", "/ping", nil, nil)
	if req, _ := f.last(); req.Header.Get("x-conta-corrente") != "" {
		t.Fatal("x-conta-corrente sem conta configurada")
	}
	cfg.Account = "1234567"
	_ = f.client(t, cfg, roots).Do(ctx, "GET", "/ping", nil, nil)
	if req, _ := f.last(); req.Header.Get("x-conta-corrente") != "1234567" {
		t.Fatalf("x-conta-corrente = %q", req.Header.Get("x-conta-corrente"))
	}
}

func TestNewFailsWithBadCertificateFiles(t *testing.T) {
	_, cfg, _ := newFakeInter(t)
	cfg.KeyFile = cfg.CertFile // o certificado no lugar da chave
	if _, err := inter.New(cfg, "https://gateway.example"); err == nil || !strings.Contains(err.Error(), "certificado") {
		t.Fatalf("New com chave errada = %v", err)
	}
}

func TestBaseURLByEnvironment(t *testing.T) {
	_, cfg, _ := newFakeInter(t)
	c, err := inter.New(cfg, "https://gateway.example")
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseURL() != "https://cdpj-sandbox.partners.uatinter.co" {
		t.Fatalf("sandbox = %s", c.BaseURL())
	}
	cfg.Env = "prod"
	c, _ = inter.New(cfg, "https://gateway.example")
	if c.BaseURL() != "https://cdpj.partners.bancointer.com.br" {
		t.Fatalf("prod = %s", c.BaseURL())
	}
}
