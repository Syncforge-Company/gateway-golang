package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/crypto/hmacsig"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/application"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var ctx = context.Background()

type fixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	srv     *httptest.Server
	reg     *application.Service
	gw      *app.App
	secrets map[string]string
}

// newFixture sobe a API com o banco simulado; wrap (opcional) embrulha o banco, para
// testar bancos que não fazem tudo.
func newFixture(t *testing.T, simulatedBank bool, wrap ...func(*simulated.Bank) bank.Provider) *fixture {
	t.Helper()
	pool := testdb.Fresh(t)
	clk := clock.NewManual(time.Now())
	sim := simulated.New(clk, nil)
	var provider bank.Provider = sim
	for _, w := range wrap {
		provider = w(sim)
	}
	gw := app.New(app.Deps{Pool: pool, Bank: provider, Clock: clk, MasterKey: [32]byte{5}, Env: "prod", CheckoutURL: checkoutURL,
		Defaults: utils.Policy{TrialDays: 14, InvoiceLeadDays: 5, GraceDays: 3, DueReminderDays: 3, TrialReminderDays: []int{3, 1}}})
	reg := gw.Applications
	f := &fixture{t: t, pool: pool, reg: reg, gw: gw, secrets: map[string]string{}}
	for _, slug := range []string{"app-a", "app-b"} {
		_, secret, err := reg.Create(ctx, entities.NewApplication{Slug: slug, Name: "App " + slug, EventsURL: "https://" + slug + ".example/e",
			SenderName: "Equipe", ReplyTo: "c@" + slug + ".example", PanelURL: "https://" + slug + ".example", InvoiceDescription: "Licença"})
		if err != nil {
			t.Fatal(err)
		}
		f.secrets[slug] = secret
	}
	opts := app.HTTPOptions{WebhookSecret: "segredo-webhook", InterWebhookToken: "token-inter", Clock: clock.Real{}}
	if simulatedBank {
		opts.Sim = sim
	}
	f.srv = httptest.NewServer(gw.Handler(opts))
	t.Cleanup(f.srv.Close)
	return f
}

// call manda uma requisição assinada como slug (com o segredo de signer quando é outro).
func (f *fixture) call(method, path, slug, signer string, body any) (int, map[string]any, string) {
	f.t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req, _ := http.NewRequest(method, f.srv.URL+path, bytes.NewReader(raw))
	if slug != "" {
		req.Header.Set("X-App", slug)
		req.Header.Set("X-Signature", hmacsig.Sign([]byte(f.secrets[signer]), time.Now(), raw))
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	text, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(text, &out)
	return res.StatusCode, out, string(text)
}

func (f *fixture) as(slug string) func(method, path string, body any) (int, map[string]any, string) {
	return func(method, path string, body any) (int, map[string]any, string) {
		return f.call(method, path, slug, slug, body)
	}
}

var trialBody = map[string]any{"customer": map[string]any{"name": "Loja", "document": "12345678000190", "email": "f@loja.example"}, "plan": "plus"}

func TestUnknownAppIs401(t *testing.T) {
	f := newFixture(t, false)
	code, body, _ := f.call("GET", "/v1/customers/1/subscription", "nope", "app-a", nil)
	if code != 401 || body["error"] != "unauthorized" {
		t.Fatalf("%d %v", code, body)
	}
	code, _, _ = f.call("GET", "/v1/customers/1/subscription", "", "", nil)
	if code != 401 {
		t.Fatalf("unsigned: %d", code)
	}
}

func TestInactiveAppIs401(t *testing.T) {
	f := newFixture(t, false)
	_ = f.reg.SetActive(ctx, "app-a", false)
	if code, body, _ := f.as("app-a")("GET", "/v1/customers/1/subscription", nil); code != 401 || body["error"] != "unauthorized" {
		t.Fatalf("%d %v", code, body)
	}
}

func TestSignatureWithOtherAppSecretIs401(t *testing.T) {
	f := newFixture(t, false)
	if code, _, _ := f.call("GET", "/v1/customers/1/subscription", "app-a", "app-b", nil); code != 401 {
		t.Fatalf("%d", code)
	}
}

func TestTrialEndpointCreates(t *testing.T) {
	f := newFixture(t, false)
	code, body, text := f.as("app-a")("POST", "/v1/customers/1/trial", trialBody)
	if code != 201 {
		t.Fatalf("%d %s", code, text)
	}
	sub, _ := body["subscription"].(map[string]any)
	if sub["status"] != "trialing" || sub["plan"] != "plus" {
		t.Fatalf("body = %s", text)
	}
	if code, body, _ := f.as("app-a")("POST", "/v1/customers/2/trial", trialBody); code != 409 || body["error"] != "trial_used" {
		t.Fatalf("second trial: %d %v", code, body)
	}
}

func TestOtherAppGets404(t *testing.T) {
	f := newFixture(t, false)
	f.as("app-a")("POST", "/v1/customers/1/trial", trialBody)
	code, body, _ := f.as("app-b")("GET", "/v1/customers/1/subscription", nil)
	if code != 404 || body["error"] != "not_found" {
		t.Fatalf("%d %v", code, body)
	}
	if code, _, text := f.as("app-a")("GET", "/v1/customers/1/subscription", nil); code != 200 || !strings.Contains(text, `"invoices"`) {
		t.Fatalf("A: %d %s", code, text)
	}
}

func subscribeBody(payMethod string) map[string]any {
	return map[string]any{"customer": map[string]any{"name": "Loja", "document": "12345678000190", "email": "f@loja.example"},
		"plan": "plus", "period": "monthly", "price_cents": 6000, "pay_method": payMethod, "method": "pix"}
}

func TestSubscribeInvoiceReturnsInvoice(t *testing.T) {
	f := newFixture(t, false)
	code, body, text := f.as("app-b")("POST", "/v1/customers/1/subscribe", subscribeBody("invoice"))
	inv, _ := body["invoice"].(map[string]any)
	if code != 201 || inv["method"] != "pix" || inv["pix_copy_paste"] == "" {
		t.Fatalf("%d %s", code, text)
	}
}

func TestSubscribeAutomaticReturnsAuthorization(t *testing.T) {
	f := newFixture(t, false)
	code, body, text := f.as("app-b")("POST", "/v1/customers/1/subscribe", subscribeBody("automatic"))
	auth, _ := body["authorization"].(map[string]any)
	qr, _ := auth["qr"].(string)
	if code != 201 || !strings.HasPrefix(qr, "SIMULADO-") || auth["pay_first_now"] != true || auth["first_invoice"] == nil {
		t.Fatalf("%d %s", code, text)
	}
}

func TestPayMethodInvalidIs400(t *testing.T) {
	f := newFixture(t, false)
	if code, body, _ := f.as("app-a")("POST", "/v1/customers/1/subscribe", subscribeBody("card")); code != 400 || body["error"] != "invalid_request" {
		t.Fatalf("subscribe card: %d %v", code, body)
	}
	if code, _, _ := f.as("app-a")("PUT", "/v1/customers/1/pay-method", map[string]any{"pay_method": "card"}); code != 400 {
		t.Fatalf("pay-method card: %d", code)
	}
	if code, body, _ := f.call("POST", "/v1/customers/1/trial", "app-a", "app-a", nil); code != 400 {
		t.Fatalf("empty body: %d %v", code, body)
	}
}

func webhook(f *fixture, secret, body string) int {
	req, _ := http.NewRequest("POST", f.srv.URL+"/webhooks/bank", strings.NewReader(body))
	req.Header.Set("X-Webhook-Secret", secret)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func (f *fixture) outboxKeys() []string {
	rows, _ := f.pool.Query(ctx, `SELECT routing_key FROM outbox ORDER BY seq`)
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		keys = append(keys, k)
	}
	return keys
}

func TestWebhookEnqueuesVerify(t *testing.T) {
	f := newFixture(t, false)
	if code := webhook(f, "errado", `{"kind":"charge","id":"sim-ch-1"}`); code != 401 {
		t.Fatalf("wrong secret: %d", code)
	}
	if code := webhook(f, "segredo-webhook", `{"kind":"charge","id":"sim-ch-1"}`); code != 202 {
		t.Fatalf("%d", code)
	}
	if keys := f.outboxKeys(); len(keys) != 1 || keys[0] != "charge.verify" {
		t.Fatalf("outbox = %v", keys)
	}
}

func TestWebhookRecurrenceEnqueuesVerify(t *testing.T) {
	f := newFixture(t, false)
	if code := webhook(f, "segredo-webhook", `{"kind":"recurrence","id":"sim-rec-1"}`); code != 202 {
		t.Fatalf("%d", code)
	}
	if keys := f.outboxKeys(); len(keys) != 1 || keys[0] != "recurrence.verify" {
		t.Fatalf("outbox = %v", keys)
	}
}

func TestWebhookUnknownKindIs400(t *testing.T) {
	f := newFixture(t, false)
	if code := webhook(f, "segredo-webhook", `{"kind":"boleto","id":"x"}`); code != 400 {
		t.Fatalf("%d", code)
	}
	if code := webhook(f, "segredo-webhook", `{"kind":"charge","id":""}`); code != 400 {
		t.Fatalf("empty id: %d", code)
	}
}

func TestDevBankRoutesOnlyWhenSimulated(t *testing.T) {
	off := newFixture(t, false)
	res, _ := http.Post(off.srv.URL+"/dev/bank/charges/x/pay", "application/json", nil)
	if res.StatusCode != 404 {
		t.Fatalf("without the simulated bank: %d", res.StatusCode)
	}
	res.Body.Close()

	on := newFixture(t, true)
	_, body, _ := on.as("app-b")("POST", "/v1/customers/1/subscribe", subscribeBody("invoice"))
	inv, _ := body["invoice"].(map[string]any)
	id, _ := inv["bank_charge_id"].(string)
	res, _ = http.Post(on.srv.URL+"/dev/bank/charges/"+id+"/pay", "application/json", nil)
	if res.StatusCode != 200 {
		t.Fatalf("pay: %d", res.StatusCode)
	}
	res.Body.Close()
}

func TestErrorsDoNotLeakInternals(t *testing.T) {
	f := newFixture(t, false)
	f.pool.Close()
	code, body, text := f.as("app-a")("GET", "/v1/customers/1/subscription", nil)
	if code != 500 || body["error"] != "internal" || strings.Contains(strings.ToLower(text), "pool") || strings.Contains(text, "closed") {
		t.Fatalf("%d %s", code, text)
	}
}

// O e-mail do cliente vai para os cabeçalhos do e-mail: qualquer coisa que não seja um
// endereço simples (quebra de linha, nome de exibição, lista) é recusada.
func TestInvalidCustomerEmailIs400(t *testing.T) {
	f := newFixture(t, false)
	for _, email := range []string{"f@loja.example\r\nBcc: alvo@example.com", "Fulano <f@loja.example>", "a@b.example, c@d.example", "sem-arroba"} {
		body := map[string]any{"customer": map[string]any{"name": "Loja", "document": "123", "email": email}, "plan": "plus"}
		if code, resp, _ := f.as("app-a")("POST", "/v1/customers/1/trial", body); code != 400 || resp["error"] != "invalid_request" {
			t.Errorf("%q: %d %v", email, code, resp)
		}
	}
}

func TestBoletoPDFOverHTTP(t *testing.T) {
	f := newFixture(t, false)
	body := subscribeBody("invoice")
	body["method"] = "boleto"
	body["customer"].(map[string]any)["address"] = map[string]any{"street": "Av. Djalma Batista", "city": "Manaus", "state": "AM", "zip": "69050010"}
	code, out, text := f.as("app-b")("POST", "/v1/customers/1/subscribe", body)
	inv, _ := out["invoice"].(map[string]any)
	if code != 201 || inv["method"] != "boleto" {
		t.Fatalf("assinar com boleto = %d %s", code, text)
	}

	res, pdf := f.request("GET", "/boletos/"+inv["id"].(string)+".pdf", "", "")
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/pdf" || !strings.HasPrefix(pdf, "%PDF") {
		t.Fatalf("PDF = %d %s %q", res.StatusCode, res.Header.Get("Content-Type"), pdf)
	}
	if res, _ := f.request("GET", "/boletos/6f1c2a3b-0000-4000-8000-000000000000.pdf", "", ""); res.StatusCode != 404 {
		t.Fatalf("fatura que não existe = %d", res.StatusCode)
	}
}
