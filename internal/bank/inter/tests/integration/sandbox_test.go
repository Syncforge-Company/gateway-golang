// Testes contra o sandbox de verdade do Inter. Só rodam com GATEWAY_INTER_SANDBOX=1 e as
// variáveis do Inter no ambiente (make test-inter); a suíte normal e a CI os pulam. O
// sandbox só funciona das 8h às 20h, de segunda a sexta.
package integration

import (
	"context"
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

// paid espera a cobrança constar como paga (o Pix do sandbox leva cerca de um minuto).
func paid(t *testing.T, c *inter.Client, id string) bank.Charge {
	t.Helper()
	ctx := context.Background()
	for range 60 {
		ch, err := c.GetCharge(ctx, id)
		if err == nil && ch.Status == bank.ChargePaid {
			return ch
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("%s não ficou paga em 2 minutos", id)
	return bank.Charge{}
}

func TestSandboxPix(t *testing.T) {
	c := sandbox(t)
	ctx := context.Background()
	ch, err := c.CreateCharge(ctx, request(entities.MethodPix))
	if err != nil {
		t.Fatal(err)
	}
	if ch.Status != bank.ChargePending || ch.PixCopyPaste == "" {
		t.Fatalf("Pix criado = %+v", ch)
	}
	if err := c.PaySandbox(ctx, ch.ID, "pix"); err != nil {
		t.Fatal(err)
	}
	if got := paid(t, c, ch.ID); got.Amount != 1000 || got.PaidAt == nil {
		t.Fatalf("Pix pago = %+v", got)
	}
}

func TestSandboxBoleto(t *testing.T) {
	c := sandbox(t)
	ctx := context.Background()
	ch, err := c.CreateCharge(ctx, request(entities.MethodBoleto))
	if err != nil {
		t.Fatal(err)
	}
	if ch.BoletoLine == "" || ch.PixCopyPaste == "" {
		t.Fatalf("boleto criado = %+v", ch)
	}
	if pdf, err := c.BoletoPDF(ctx, ch.ID); err != nil || len(pdf) < 4 || string(pdf[:4]) != "%PDF" {
		t.Fatalf("PDF = %d bytes, %v", len(pdf), err)
	}
	if err := c.PaySandbox(ctx, ch.ID, "pix"); err != nil {
		t.Fatal(err)
	}
	paid(t, c, ch.ID)
}

func TestSandboxCancel(t *testing.T) {
	c := sandbox(t)
	ctx := context.Background()
	ch, err := c.CreateCharge(ctx, request(entities.MethodPix))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CancelCharge(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := c.GetCharge(ctx, ch.ID); err != nil || got.Status != bank.ChargeCanceled {
		t.Fatalf("cancelado = %+v, %v", got, err)
	}
}
