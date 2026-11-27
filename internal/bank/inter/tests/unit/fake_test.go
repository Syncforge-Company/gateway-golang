package unit

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank/inter"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
)

// fakeInter é um Inter de mentira em TLS que exige certificado do cliente (mTLS), como o
// de verdade. routes responde às rotas da API; o token é dele.
type fakeInter struct {
	t       *testing.T
	srv     *httptest.Server
	tokens  atomic.Int32 // quantos tokens foram pedidos
	expires int          // expires_in dos tokens, em segundos
	mu      sync.Mutex
	routes  map[string]http.HandlerFunc // "METHOD /caminho"
	seen    []*http.Request
	bodies  []string
	scope   string // o escopo do último token pedido
}

func (f *fakeInter) lastScope() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.scope
}

// keyPair cria um certificado autoassinado e devolve o PEM do certificado e da chave.
func keyPair(t *testing.T, cn string, hosts ...string) (certPEM, keyPEM []byte, cert *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: hosts,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ = x509.ParseCertificate(der)
	kder, _ := x509.MarshalECPrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), cert
}

// newFakeInter sobe o Inter falso e devolve a configuração de um cliente com um
// certificado que ele aceita.
func newFakeInter(t *testing.T) (*fakeInter, config.Inter, *x509.CertPool) {
	t.Helper()
	f := &fakeInter{t: t, expires: 3600, routes: map[string]http.HandlerFunc{}}

	clientCert, clientKey, client := keyPair(t, "syncforge")
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "inter.crt"), filepath.Join(dir, "inter.key")
	if err := os.WriteFile(certFile, clientCert, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, clientKey, 0o600); err != nil {
		t.Fatal(err)
	}

	serverCert, serverKey, server := keyPair(t, "inter", "localhost")
	pair, err := tls.X509KeyPair(serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	clients := x509.NewCertPool()
	clients.AddCert(client)

	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(f.serve))
	f.srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clients}
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)

	roots := x509.NewCertPool()
	roots.AddCert(server)
	cfg := config.Inter{Env: "sandbox", ClientID: "id", ClientSecret: "segredo", CertFile: certFile, KeyFile: keyFile,
		PixKey: "12345678000190", WebhookToken: "token"}
	return f, cfg, roots
}

func (f *fakeInter) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/oauth/v2/token" {
		_ = r.ParseForm()
		if r.PostForm.Get("client_id") != "id" || r.PostForm.Get("client_secret") != "segredo" ||
			r.PostForm.Get("grant_type") != "client_credentials" || r.PostForm.Get("scope") == "" {
			http.Error(w, `{"title":"Credenciais inválidas"}`, http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.scope = r.PostForm.Get("scope")
		f.mu.Unlock()
		n := f.tokens.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{"access_token": "tok-" + string(rune('0'+n)), "token_type": "Bearer",
			"expires_in": f.expires, "scope": r.PostForm.Get("scope")})
		return
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer tok-") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var body strings.Builder
	if r.Body != nil {
		buf := make([]byte, 1<<16)
		n, _ := r.Body.Read(buf)
		body.Write(buf[:n])
	}
	f.mu.Lock()
	f.seen = append(f.seen, r)
	f.bodies = append(f.bodies, body.String())
	h := f.routes[r.Method+" "+r.URL.Path]
	f.mu.Unlock()
	if h == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"title": "Não encontrado", "status": 404, "detail": "rota " + r.URL.Path})
		return
	}
	h(w, r)
}

// on registra a resposta de uma rota ("PUT /pix/v2/cobv/abc").
func (f *fakeInter) on(route string, h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[route] = h
}

// last é o último pedido que chegou às rotas da API (fora o token) e o corpo dele.
func (f *fakeInter) last() (*http.Request, map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.seen) == 0 {
		f.t.Fatal("nenhum pedido chegou ao Inter falso")
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(f.bodies[len(f.bodies)-1]), &body)
	return f.seen[len(f.seen)-1], body
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// client monta o cliente do Inter apontado para o falso.
func (f *fakeInter) client(t *testing.T, cfg config.Inter, roots *x509.CertPool, opts ...inter.Option) *inter.Client {
	t.Helper()
	opts = append([]inter.Option{inter.WithBaseURL(f.srv.URL), inter.WithRootCAs(roots)}, opts...)
	c, err := inter.New(cfg, "https://gateway.example", opts...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
