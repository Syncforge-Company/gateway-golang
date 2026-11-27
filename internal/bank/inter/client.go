// O pacote inter é o adaptador do Banco Inter: implementa o bank.Provider falando com a
// API do Inter (mTLS e OAuth). Os casos de uso não sabem que ele existe.
package inter

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
)

const (
	prodURL    = "https://cdpj.partners.bancointer.com.br"
	sandboxURL = "https://cdpj-sandbox.partners.uatinter.co"
	// scopes são as permissões da etapa 1 (Pix com vencimento, boleto com Pix e webhooks),
	// pedidas num token só. O sandbox ganha pix.write (a rota de pagar um Pix de teste);
	// em produção ele não é pedido, porque a integração não precisa ter.
	scopes        = "cobv.write cobv.read pix.read webhook.write webhook.read boleto-cobranca.write boleto-cobranca.read"
	sandboxScopes = scopes + " pix.write"
	// renewBefore: o token vale 1 h, e o Inter só deixa pedir 5 por minuto. Ele é guardado
	// e renovado só quando faltam menos de 5 minutos.
	renewBefore = 5 * time.Minute
)

// Client fala com a API do Inter. Um por processo: o token é guardado nele.
type Client struct {
	cfg       config.Inter
	base      string
	publicURL string // endereço público do gateway (o link do PDF do boleto)
	http      *http.Client
	now       func() time.Time

	// a emissão do boleto é assíncrona: consulta a cada boletoEvery, por até boletoWait
	boletoEvery, boletoWait time.Duration

	mu      sync.Mutex // um pedido de token por vez
	token   string
	expires time.Time
}

// Option ajusta o Client (os testes apontam para um Inter falso).
type Option func(*Client)

// WithBaseURL troca o endereço da API.
func WithBaseURL(u string) Option { return func(c *Client) { c.base = strings.TrimRight(u, "/") } }

// WithRootCAs troca as autoridades em que o cliente confia para o servidor.
func WithRootCAs(pool *x509.CertPool) Option {
	return func(c *Client) { c.http.Transport.(*http.Transport).TLSClientConfig.RootCAs = pool }
}

// WithBoletoWait troca o ritmo e o prazo da espera pela emissão do boleto.
func WithBoletoWait(every, wait time.Duration) Option {
	return func(c *Client) { c.boletoEvery, c.boletoWait = every, wait }
}

// WithClock troca o relógio (validade do token).
func WithClock(now func() time.Time) Option { return func(c *Client) { c.now = now } }

// New carrega o certificado e a chave da integração e monta o cliente.
func New(cfg config.Inter, publicURL string, opts ...Option) (*Client, error) {
	pair, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("inter: certificado ou chave inválidos (confira GATEWAY_INTER_CERT_FILE e GATEWAY_INTER_KEY_FILE): %w", err)
	}
	base := sandboxURL
	if cfg.Env == "prod" {
		base = prodURL
	}
	c := &Client{
		cfg: cfg, base: base, publicURL: strings.TrimRight(publicURL, "/"), now: time.Now,
		boletoEvery: time.Second, boletoWait: 15 * time.Second,
		http: &http.Client{
			Timeout: 20 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{
				Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12,
			}},
		},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

func (c *Client) scopes() string {
	if c.cfg.Env == "sandbox" {
		return sandboxScopes
	}
	return scopes
}

// BaseURL é o endereço da API em uso (sandbox ou produção).
func (c *Client) BaseURL() string { return c.base }

// APIError é a resposta de erro do Inter (application/problem+json).
type APIError struct {
	Status int
	Title  string
	Detail string
}

func (e *APIError) Error() string {
	msg := fmt.Sprintf("inter: %d %s", e.Status, e.Title)
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}

// Unwrap faz um 404 ser bank.ErrNotFound para quem chama.
func (e *APIError) Unwrap() error {
	if e.Status == http.StatusNotFound {
		return bank.ErrNotFound
	}
	return nil
}

// Token pede (ou reaproveita) o token de acesso. Serve também para conferir se as
// credenciais e o certificado funcionam.
func (c *Client) Token(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.now().Before(c.expires.Add(-renewBefore)) {
		return c.token, nil
	}
	form := url.Values{
		"client_id": {c.cfg.ClientID}, "client_secret": {c.cfg.ClientSecret},
		"grant_type": {"client_credentials"}, "scope": {c.scopes()},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/oauth/v2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := c.send(req, &out); err != nil {
		return "", fmt.Errorf("inter: token: %w", err)
	}
	if out.AccessToken == "" {
		return "", errors.New("inter: token: resposta sem access_token")
	}
	c.token, c.expires = out.AccessToken, c.now().Add(time.Duration(out.ExpiresIn)*time.Second)
	return c.token, nil
}

// forget descarta o token (o Inter recusou: pode ter sido revogado).
func (c *Client) forget() {
	c.mu.Lock()
	c.token = ""
	c.mu.Unlock()
}

// Do chama a API com o token: in vira o corpo JSON (nil para nenhum) e a resposta é lida
// em out (nil para ignorar). Um 401 descarta o token e tenta mais uma vez.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	for attempt := 0; ; attempt++ {
		tok, err := c.Token(ctx)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if in != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if c.cfg.Account != "" {
			req.Header.Set("x-conta-corrente", c.cfg.Account)
		}
		err = c.send(req, out)
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized && attempt == 0 {
			c.forget()
			continue
		}
		return err
	}
}

// send faz o pedido e lê a resposta. Erros de TLS viram uma mensagem sobre o
// certificado; o corpo de um erro nunca vai inteiro para a mensagem.
func (c *Client) send(req *http.Request, out any) error {
	res, err := c.http.Do(req)
	if err != nil {
		var certErr *tls.CertificateVerificationError
		if errors.As(err, &certErr) || strings.Contains(err.Error(), "tls:") || strings.Contains(err.Error(), "certificate") {
			return fmt.Errorf("inter: certificado recusado (confira a validade: o do sandbox vale 30 dias): %w", err)
		}
		return fmt.Errorf("inter: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 10<<20))
	if err != nil {
		return fmt.Errorf("inter: ler resposta: %w", err)
	}
	if res.StatusCode >= 400 {
		apiErr := &APIError{Status: res.StatusCode, Title: http.StatusText(res.StatusCode)}
		var p struct {
			Title  string `json:"title"`
			Detail string `json:"detail"`
		}
		if json.Unmarshal(raw, &p) == nil {
			if p.Title != "" {
				apiErr.Title = p.Title
			}
			apiErr.Detail = p.Detail
		}
		return apiErr
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("inter: resposta inesperada: %w", err)
	}
	return nil
}
