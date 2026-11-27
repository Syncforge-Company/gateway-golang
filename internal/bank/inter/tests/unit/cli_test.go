package unit

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/bank/inter"
)

func run(t *testing.T, c *inter.Client, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := inter.RunCLI(ctx, args, &out, &errOut, c)
	return code, out.String(), errOut.String()
}

func TestCLIToken(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	code, out, _ := run(t, f.client(t, cfg, roots), "token")
	if code != 0 || !strings.Contains(out, "sandbox") || strings.Contains(out, "tok-") {
		t.Fatalf("token = %d %q (não pode mostrar o token)", code, out)
	}
}

func TestCLIWebhooks(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	var pix, boleto map[string]any
	f.on("PUT /pix/v2/webhook/12345678000190", func(w http.ResponseWriter, _ *http.Request) {
		_, pix = f.last()
		w.WriteHeader(http.StatusNoContent)
	})
	f.on("PUT /cobranca/v3/cobrancas/webhook", func(w http.ResponseWriter, _ *http.Request) {
		_, boleto = f.last()
		w.WriteHeader(http.StatusNoContent)
	})
	code, out, errOut := run(t, f.client(t, cfg, roots), "webhooks", "https://inter.gateway.example/")
	want := "https://inter.gateway.example/webhooks/inter/token"
	if code != 0 || pix["webhookUrl"] != want || boleto["webhookUrl"] != want {
		t.Fatalf("webhooks = %d %s %s, pix %v, boleto %v", code, out, errOut, pix, boleto)
	}
	if strings.Contains(out, "/webhooks/inter/token") {
		t.Fatalf("a saída mostra o token do webhook: %s", out)
	}
	if code, _, _ := run(t, f.client(t, cfg, roots), "webhooks", "http://inter.gateway.example"); code == 0 {
		t.Fatal("aceitou webhook sem https")
	}
}

func TestCLIPaySandbox(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("GET /pix/v2/cobv/"+txid, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, cobv("ATIVA")) })
	var pixBody, bolBody map[string]any
	f.on("POST /pix/v2/sandbox/cob/pagamento", func(w http.ResponseWriter, _ *http.Request) {
		_, pixBody = f.last()
		writeJSON(w, http.StatusCreated, map[string]any{"e2e": "E1"})
	})
	f.on("POST /cobranca/v3/cobrancas/"+codigo+"/pagar", func(w http.ResponseWriter, _ *http.Request) {
		_, bolBody = f.last()
		w.WriteHeader(http.StatusNoContent)
	})
	c := f.client(t, cfg, roots)
	// a rota cobv/pagar/{txid} da documentação responde 404 no sandbox; o pagamento pelo
	// Copia e Cola funciona
	if code, out, errOut := run(t, c, "pagar", "pix:"+txid); code != 0 || pixBody["valor"] != 450.0 || pixBody["qrCode"] != "00020101021226...INTER" {
		t.Fatalf("pagar Pix = %d %s %s, corpo %v", code, out, errOut, pixBody)
	}
	if code, _, _ := run(t, c, "pagar", "bol:"+codigo); code != 0 || bolBody["pagarCom"] != "PIX" {
		t.Fatalf("pagar boleto (padrão: com Pix) = %d, corpo %v", code, bolBody)
	}
	if code, _, _ := run(t, c, "pagar", "bol:"+codigo, "boleto"); code != 0 || bolBody["pagarCom"] != "BOLETO" {
		t.Fatalf("pagar boleto com boleto = %d, corpo %v", code, bolBody)
	}

	cfg.Env = "prod"
	if code, _, errOut := run(t, f.client(t, cfg, roots), "pagar", "pix:"+txid); code == 0 || !strings.Contains(errOut, "sandbox") {
		t.Fatalf("pagar em produção = %d %s", code, errOut)
	}
}

func TestCLIUsage(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	if code, _, errOut := run(t, f.client(t, cfg, roots)); code != 2 || !strings.Contains(errOut, "webhooks") {
		t.Fatalf("sem comando = %d %s", code, errOut)
	}
}

func TestProductionTokenDoesNotAskSandboxScope(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("GET /ping", ok)
	cfg.Env = "prod"
	c := f.client(t, cfg, roots)
	if err := c.Do(ctx, "GET", "/ping", nil, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.lastScope(), "pix.write") {
		t.Fatalf("produção pediu pix.write: %s", f.lastScope())
	}
	cfg.Env = "sandbox"
	_ = f.client(t, cfg, roots).Do(ctx, "GET", "/ping", nil, nil)
	if !strings.Contains(f.lastScope(), "pix.write") {
		t.Fatalf("sandbox sem pix.write: %s", f.lastScope())
	}
}
