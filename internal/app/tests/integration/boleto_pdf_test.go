package integration

import (
	"bytes"
	"errors"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// O PDF do boleto vem do banco que emitiu (o Inter não tem link público): o gateway o
// serve pela fatura, e só de boletos de faturas dele.
func TestBoletoPDFByInvoice(t *testing.T) {
	e := newEnv(t, 0)
	inv, _, err := e.gw.Subscriptions.Subscribe(ctx, e.b, boleto(withAddress(customer("1", "doc-1"))))
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := e.gw.Payments.BoletoPDF(ctx, inv.ID)
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatalf("PDF = %q, %v", pdf, err)
	}

	pix, _ := subscribe(t, e, e.a, "2")
	for name, id := range map[string]string{
		"fatura de Pix":         pix.ID,
		"fatura que não existe": "6f1c2a3b-0000-4000-8000-000000000000",
		"id que não é UUID":     "../../etc/passwd",
	} {
		if _, err := e.gw.Payments.BoletoPDF(ctx, id); !errors.Is(err, utils.ErrBoletoNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
