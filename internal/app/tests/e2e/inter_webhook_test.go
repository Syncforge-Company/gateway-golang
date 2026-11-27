package e2e

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
)

// verifies são os ids que o webhook mandou conferir (charge.verify), na ordem.
func (f *fixture) verifies() []string {
	rows, _ := f.pool.Query(ctx, `SELECT payload->>'charge_id' FROM outbox WHERE routing_key = 'charge.verify' ORDER BY seq`)
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	return ids
}

func (f *fixture) interWebhook(token, body string) int {
	f.t.Helper()
	res, _ := f.request("POST", "/webhooks/inter/"+token, "", body)
	return res.StatusCode
}

// O aviso do Inter só pede conferência: o gateway consulta o Inter antes de dar algo
// como pago. O Pix manda {"pix":[...]} e a Cobrança, uma lista.
func TestInterWebhookEnqueuesVerify(t *testing.T) {
	f := newFixture(t, false)
	if code := f.interWebhook("errado", `{"pix":[{"txid":"abc"}]}`); code != http.StatusUnauthorized {
		t.Fatalf("token errado = %d", code)
	}

	pix := `{"pix":[{"endToEndId":"E1","txid":"6f1c2a3b000040008000000000000001","valor":"450.00","horario":"2027-03-09T14:30:00Z"},
		{"endToEndId":"E2","txid":"6f1c2a3b000040008000000000000002","valor":"60.00"}]}`
	if code := f.interWebhook("token-inter", pix); code != http.StatusOK {
		t.Fatalf("Pix = %d", code)
	}
	boleto := `[{"codigoSolicitacao":"183e982a-34e5-4bc0-9643-def5432a0001","situacao":"RECEBIDO","seuNumero":"6f1c2a3b0000400"}]`
	if code := f.interWebhook("token-inter", boleto); code != http.StatusOK {
		t.Fatalf("Cobrança = %d", code)
	}
	want := []string{"pix:6f1c2a3b000040008000000000000001", "pix:6f1c2a3b000040008000000000000002",
		"bol:183e982a-34e5-4bc0-9643-def5432a0001"}
	if got := f.verifies(); !slices.Equal(got, want) {
		t.Fatalf("conferências = %v, want %v", got, want)
	}
}

func TestInterWebhookRejectsOtherBodies(t *testing.T) {
	f := newFixture(t, false)
	for name, body := range map[string]string{
		"sem nada que conferir": `{"outra":"coisa"}`,
		"lista vazia":           `[]`,
		"não é JSON":            `pix=1`,
		"Pix sem txid":          `{"pix":[{"endToEndId":"E1"}]}`,
		"grande demais":         `{"pix":[{"txid":"` + strings.Repeat("a", 2<<20) + `"}]}`,
	} {
		if code := f.interWebhook("token-inter", body); code < 400 || code >= 500 {
			t.Errorf("%s = %d", name, code)
		}
	}
	if ids := f.verifies(); len(ids) != 0 {
		t.Fatalf("enfileirou %v", ids)
	}
}

func TestInterWebhookOffWithoutToken(t *testing.T) {
	f := newFixture(t, false)
	srv := httptest.NewServer(f.gw.Handler(app.HTTPOptions{Clock: clock.Real{}})) // sem o Inter configurado
	defer srv.Close()
	res, err := http.Post(srv.URL+"/webhooks/inter/", "application/json", strings.NewReader(`{"pix":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("sem token = %d", res.StatusCode)
	}
}
