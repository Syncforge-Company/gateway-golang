package e2e

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// checkoutURL é o endereço da tela de checkout na montagem dos testes.
const checkoutURL = "https://pagamento.example"

func checkoutBody(success string) map[string]any {
	return map[string]any{
		"customer": map[string]any{"ref": "42", "name": "Loja", "document": "12345678000190", "email": "financeiro@loja.example"},
		"plan":     "plus", "period": "yearly", "price_cents": 45000,
		"success_url": success, "cancel_url": "https://app-a.example/plano",
	}
}

// request faz uma chamada pública (sem assinatura), como a tela de checkout no navegador.
func (f *fixture) request(method, path, origin string, body string) (*http.Response, string) {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.srv.URL+path, strings.NewReader(body))
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw)
}

func TestCheckoutOverHTTP(t *testing.T) {
	f := newFixture(t, true)
	status, out, text := f.as("app-a")("POST", "/v1/checkout/sessions", checkoutBody("https://app-a.example/plano?ok=1"))
	if status != http.StatusCreated {
		t.Fatalf("criar = %d %s", status, text)
	}
	id, _ := out["id"].(string)
	if url, _ := out["url"].(string); url != checkoutURL+"/c/"+id {
		t.Fatalf("url = %q", out["url"])
	}

	res, body := f.request("GET", "/checkout/sessions/"+id, "", "")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `"status":"open"`) || !strings.Contains(body, `"price":"R$ 450,00"`) {
		t.Fatalf("ler = %d %s", res.StatusCode, body)
	}
	if !strings.Contains(body, `"email":"fi********@loja.example"`) || strings.Contains(body, "financeiro@") || strings.Contains(body, "12345678000190") {
		t.Fatalf("a sessão pública expôs dados do cliente: %s", body)
	}

	res, body = f.request("POST", "/checkout/sessions/"+id+"/pay", "", `{"method":"pix"}`)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `"status":"pending"`) || !strings.Contains(body, `"pix_copy_paste":"SIMULADO-`) {
		t.Fatalf("pagar = %d %s", res.StatusCode, body)
	}
	res, body = f.request("POST", "/checkout/sessions/"+id+"/pay", "", `{"method":"cartao"}`)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("forma inválida = %d %s", res.StatusCode, body)
	}
}

func TestCheckoutCreateNeedsSignatureAndSameDomain(t *testing.T) {
	f := newFixture(t, false)
	if status, _, _ := f.call("POST", "/v1/checkout/sessions", "", "", checkoutBody("https://app-a.example/ok")); status != http.StatusUnauthorized {
		t.Fatalf("sem assinatura = %d", status)
	}
	status, out, text := f.as("app-a")("POST", "/v1/checkout/sessions", checkoutBody("https://golpe.example/ok"))
	if status != http.StatusBadRequest || out["error"] != "invalid_return_url" {
		t.Fatalf("URL de outro domínio = %d %s", status, text)
	}
}

func TestCheckoutUnknownIs404(t *testing.T) {
	f := newFixture(t, false)
	for _, id := range []string{"nao-existe", "6f1c2a3b-0000-4000-8000-000000000000"} {
		if res, body := f.request("GET", "/checkout/sessions/"+id, "", ""); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d %s", id, res.StatusCode, body)
		}
		if res, body := f.request("POST", "/checkout/sessions/"+id+"/pay", "", `{"method":"pix"}`); res.StatusCode != http.StatusNotFound {
			t.Errorf("pay %s = %d %s", id, res.StatusCode, body)
		}
	}
}

// As rotas públicas só liberam o navegador que vem do endereço da tela.
func TestCheckoutCORS(t *testing.T) {
	f := newFixture(t, false)
	_, out, _ := f.as("app-a")("POST", "/v1/checkout/sessions", checkoutBody("https://app-a.example/ok"))
	path := "/checkout/sessions/" + out["id"].(string)

	res, _ := f.request("GET", path, checkoutURL, "")
	if res.Header.Get("Access-Control-Allow-Origin") != checkoutURL {
		t.Fatalf("origem da tela sem CORS: %v", res.Header)
	}
	res, _ = f.request("GET", path, "https://golpe.example", "")
	if res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("outra origem recebeu CORS")
	}
	res, _ = f.request("OPTIONS", path+"/pay", checkoutURL, "")
	if res.StatusCode != http.StatusNoContent || !strings.Contains(res.Header.Get("Access-Control-Allow-Methods"), "POST") {
		t.Fatalf("preflight = %d %v", res.StatusCode, res.Header)
	}
}

// O boleto exige o endereço do cliente: a aplicação descobre na hora de abrir a sessão,
// com um código próprio, e um endereço inválido diz qual campo está errado.
func TestCheckoutBoletoNeedsAddressOverHTTP(t *testing.T) {
	f := newFixture(t, false)
	call := f.as("app-a")

	body := checkoutBody("https://app-a.example/ok")
	body["methods"] = []string{"pix", "boleto"}
	status, out, text := call("POST", "/v1/checkout/sessions", body)
	if status != http.StatusBadRequest || out["error"] != "address_required" {
		t.Fatalf("boleto sem endereço = %d %s", status, text)
	}

	addr := map[string]any{"street": "Av. Djalma Batista", "number": "1200", "city": "Manaus", "state": "XX", "zip": "69050-010"}
	body["customer"].(map[string]any)["address"] = addr
	status, out, text = call("POST", "/v1/checkout/sessions", body)
	if status != http.StatusBadRequest || out["error"] != "invalid_request" || !strings.Contains(text, "address.state") {
		t.Fatalf("UF inválida = %d %s", status, text)
	}

	addr["state"] = "am"
	status, out, text = call("POST", "/v1/checkout/sessions", body)
	if status != http.StatusCreated {
		t.Fatalf("com endereço = %d %s", status, text)
	}
	res, page := f.request("POST", "/checkout/sessions/"+out["id"].(string)+"/pay", "", `{"method":"boleto"}`)
	if res.StatusCode != http.StatusOK || !strings.Contains(page, `"boleto_line":"`) || strings.Contains(page, "Djalma") {
		t.Fatalf("pagar com boleto = %d %s", res.StatusCode, page)
	}
}
