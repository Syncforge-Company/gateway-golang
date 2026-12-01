// Testes contra o sandbox de verdade do Inter. Só rodam com GATEWAY_INTER_SANDBOX=1 e as
// variáveis do Inter no ambiente (make test-inter); a suíte normal e a CI os pulam. O
// sandbox só funciona das 8h às 20h, de segunda a sexta.
package integration

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/inter"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func sandbox(t *testing.T) *inter.Client {
	t.Helper()
	if os.Getenv("GATEWAY_INTER_SANDBOX") != "1" {
		t.Skip("sandbox do Inter desligado (use make test-inter)")
	}
	cfg := config.Inter{Env: "sandbox", ClientID: os.Getenv("GATEWAY_INTER_CLIENT_ID"),
		ClientSecret: os.Getenv("GATEWAY_INTER_CLIENT_SECRET"), CertFile: os.Getenv("GATEWAY_INTER_CERT_FILE"),
		KeyFile: os.Getenv("GATEWAY_INTER_KEY_FILE"), PixKey: os.Getenv("GATEWAY_INTER_PIX_KEY"),
		Account: os.Getenv("GATEWAY_INTER_ACCOUNT"), WebhookToken: "nao-usado"}
	c, err := inter.New(cfg, "https://gateway.example")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func request(m entities.Method) bank.ChargeRequest {
	return bank.ChargeRequest{
		InvoiceID: utils.NewUUID(), Amount: 1000, Method: m, Description: "Teste do gateway - sandbox",
		DueDate: utils.AddDays(utils.LocalDate(time.Now()), 3),
		Payer: bank.Payer{Name: "Cliente de Teste", Document: "12345678909", Email: "teste@example.com",
			Address: &entities.Address{Street: "Av. Djalma Batista", Number: "1200", District: "Chapada",
				City: "Manaus", State: "AM", ZIP: "69050010"}},
	}
}

// O sandbox limita as requisições por minuto: consultar devagar, e esperar quando ele recusa.
const (
	pollEvery = 10 * time.Second
	pollMax   = 3 * time.Minute
	limitWait = 65 * time.Second
)

// limited roda fn de novo quando o sandbox responde que passou do limite.
func limited(t *testing.T, fn func() error) {
	t.Helper()
	err := fn()
	var apiErr *inter.APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests {
		time.Sleep(limitWait)
		err = fn()
	}
	if err != nil {
		t.Fatal(err)
	}
}

// paid espera a cobrança constar como paga.
func paid(t *testing.T, c *inter.Client, id string) bank.Charge {
	t.Helper()
	ctx := context.Background()
	var last bank.Charge
	var lastErr error
	for start := time.Now(); time.Since(start) < pollMax; time.Sleep(pollEvery) {
		if last, lastErr = c.GetCharge(ctx, id); lastErr == nil && last.Status == bank.ChargePaid {
			return last
		}
	}
	t.Fatalf("%s não ficou paga em %s (situação %q, erro %v)", id, pollMax, last.Status, lastErr)
	return bank.Charge{}
}

func TestSandboxPix(t *testing.T) {
	c := sandbox(t)
	ctx := context.Background()
	req := request(entities.MethodPix)
	var ch bank.Charge
	limited(t, func() (err error) { ch, err = c.CreateCharge(ctx, req); return err })
	if ch.Status != bank.ChargePending || ch.PixCopyPaste == "" {
		t.Fatalf("Pix criado = %+v", ch)
	}
	limited(t, func() error { return c.PaySandbox(ctx, ch.ID, "pix") })
	if got := paid(t, c, ch.ID); got.Amount != 1000 || got.PaidAt == nil {
		t.Fatalf("Pix pago = %+v", got)
	}
}

func TestSandboxBoleto(t *testing.T) {
	c := sandbox(t)
	ctx := context.Background()
	req := request(entities.MethodBoleto)
	var ch bank.Charge
	limited(t, func() (err error) { ch, err = c.CreateCharge(ctx, req); return err })
	if ch.BoletoLine == "" || ch.PixCopyPaste == "" {
		t.Fatalf("boleto criado = %+v", ch)
	}
	var pdf []byte
	limited(t, func() (err error) { pdf, err = c.BoletoPDF(ctx, ch.ID); return err })
	if len(pdf) < 4 || string(pdf[:4]) != "%PDF" {
		t.Fatalf("PDF = %d bytes", len(pdf))
	}
	limited(t, func() error { return c.PaySandbox(ctx, ch.ID, "pix") })
	paid(t, c, ch.ID)
}

func TestSandboxCancel(t *testing.T) {
	c := sandbox(t)
	ctx := context.Background()
	req := request(entities.MethodPix)
	var ch, got bank.Charge
	limited(t, func() (err error) { ch, err = c.CreateCharge(ctx, req); return err })
	limited(t, func() error { return c.CancelCharge(ctx, ch.ID) })
	limited(t, func() (err error) { got, err = c.GetCharge(ctx, ch.ID); return err })
	if got.Status != bank.ChargeCanceled {
		t.Fatalf("cancelado = %+v", got)
	}
}
