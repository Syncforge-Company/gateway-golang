package unit

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/inter"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

const invoiceID = "6f1c2a3b-0000-4000-8000-000000000001"
const txid = "6f1c2a3b000040008000000000000001" // o InvoiceID sem hífens

func pixRequest() bank.ChargeRequest {
	return bank.ChargeRequest{
		InvoiceID: invoiceID, Amount: 45000, Method: entities.MethodPix, Description: "Exemplo - plus yearly",
		DueDate: time.Date(2027, 3, 10, 0, 0, 0, 0, utils.Manaus),
		Payer:   bank.Payer{Name: "Loja Exemplo", Document: "12345678000190", Email: "f@loja.example"},
	}
}

func cobv(status string) map[string]any {
	return map[string]any{"txid": txid, "status": status, "pixCopiaECola": "00020101021226...INTER", "valor": map[string]any{"original": "450.00"}}
}

func TestCreatePixCharge(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("PUT /pix/v2/cobv/"+txid, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusCreated, cobv("ATIVA")) })

	ch, err := f.client(t, cfg, roots).CreateCharge(ctx, pixRequest())
	if err != nil {
		t.Fatal(err)
	}
	if ch.ID != "pix:"+txid || ch.Status != bank.ChargePending || ch.PixCopyPaste != "00020101021226...INTER" || ch.Amount != 45000 {
		t.Fatalf("cobrança = %+v", ch)
	}

	_, body := f.last()
	cal := body["calendario"].(map[string]any)
	dev := body["devedor"].(map[string]any)
	val := body["valor"].(map[string]any)
	if cal["dataDeVencimento"] != "2027-03-10" || cal["validadeAposVencimento"] != float64(30) {
		t.Fatalf("calendario = %v", cal)
	}
	if dev["cnpj"] != "12345678000190" || dev["nome"] != "Loja Exemplo" || dev["cpf"] != nil {
		t.Fatalf("devedor = %v", dev)
	}
	if val["original"] != "450.00" || body["chave"] != "12345678000190" || body["solicitacaoPagador"] != "Exemplo - plus yearly" {
		t.Fatalf("corpo = %v", body)
	}
}

func TestPixPayerWithCPF(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("PUT /pix/v2/cobv/"+txid, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusCreated, cobv("ATIVA")) })
	req := pixRequest()
	req.Payer.Document = "123.456.789-09"
	if _, err := f.client(t, cfg, roots).CreateCharge(ctx, req); err != nil {
		t.Fatal(err)
	}
	_, body := f.last()
	if dev := body["devedor"].(map[string]any); dev["cpf"] != "12345678909" || dev["cnpj"] != nil {
		t.Fatalf("devedor = %v", dev)
	}
}

// Ponto de revisão 2: a cobrança foi criada, a resposta se perdeu e o gateway repete o
// pedido. O txid é o mesmo: a repetição devolve a cobrança que já existe.
func TestCreatePixChargeAgainReturnsTheSame(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("PUT /pix/v2/cobv/"+txid, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"title": "Cobrança já existe", "status": 400, "detail": "txid já utilizado"})
	})
	f.on("GET /pix/v2/cobv/"+txid, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, cobv("ATIVA")) })

	ch, err := f.client(t, cfg, roots).CreateCharge(ctx, pixRequest())
	if err != nil || ch.ID != "pix:"+txid || ch.PixCopyPaste == "" {
		t.Fatalf("repetição = %+v, %v", ch, err)
	}
}

func TestCreatePixChargeRefusedForReal(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("PUT /pix/v2/cobv/"+txid, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"title": "Requisição inválida", "status": 400, "detail": "chave não pertence ao recebedor"})
	})
	if _, err := f.client(t, cfg, roots).CreateCharge(ctx, pixRequest()); err == nil {
		t.Fatal("aceitou uma cobrança que o Inter recusou")
	}
}

// received responde à busca dos Pix recebidos.
func received(f *fakeInter, pix ...map[string]any) {
	f.on("GET /pix/v2/pix", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"pix": append([]map[string]any{}, pix...)})
	})
}

func TestGetPixCharge(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	received(f)
	c := f.client(t, cfg, roots)
	cases := map[string]bank.ChargeStatus{
		"ATIVA": bank.ChargePending, "CONCLUIDA": bank.ChargePaid,
		"REMOVIDA_PELO_USUARIO_RECEBEDOR": bank.ChargeCanceled, "REMOVIDA_PELO_PSP": bank.ChargeCanceled,
	}
	for status, want := range cases {
		body := cobv(status)
		if status == "CONCLUIDA" {
			body["pix"] = []map[string]any{{"endToEndId": "E1", "horario": "2027-03-09T14:30:00.00Z", "valor": "450.00"}}
		}
		f.on("GET /pix/v2/cobv/"+txid, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, body) })
		ch, err := c.GetCharge(ctx, "pix:"+txid)
		if err != nil || ch.Status != want {
			t.Fatalf("%s: %+v, %v", status, ch, err)
		}
		if want == bank.ChargePaid && (ch.PaidAt == nil || !ch.PaidAt.Equal(time.Date(2027, 3, 9, 14, 30, 0, 0, time.UTC))) {
			t.Fatalf("pago em = %v", ch.PaidAt)
		}
	}
}

// O Inter recebe o Pix e às vezes demora a mudar a cobrança de ATIVA para CONCLUIDA (no
// sandbox, mais de 15 minutos): quem diz que foi pago é o Pix recebido com o txid dela.
func TestPixReceivedBeforeTheChargeChanges(t *testing.T) {
	now := time.Date(2027, 3, 9, 15, 0, 0, 0, time.UTC)
	at := func(clock, valor, id string) map[string]any {
		return map[string]any{"txid": id, "horario": "2027-03-09T" + clock + "Z", "valor": valor}
	}
	cases := map[string]struct {
		status string
		pix    []map[string]any
		want   bank.ChargeStatus
	}{
		"nada recebido":            {"ATIVA", nil, bank.ChargePending},
		"pago":                     {"ATIVA", []map[string]any{at("14:30:00.27", "450.00", txid)}, bank.ChargePaid},
		"pago mais de uma vez":     {"ATIVA", []map[string]any{at("14:40:00", "450.00", txid), at("14:30:00.27", "450.00", txid)}, bank.ChargePaid},
		"valor menor":              {"ATIVA", []map[string]any{at("14:30:00", "1.00", txid)}, bank.ChargePending},
		"Pix de outra cobrança":    {"ATIVA", []map[string]any{at("14:30:00", "450.00", "outro")}, bank.ChargePending},
		"cancelada depois de paga": {"REMOVIDA_PELO_USUARIO_RECEBEDOR", []map[string]any{at("14:30:00.27", "450.00", txid)}, bank.ChargePaid},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f, cfg, roots := newFakeInter(t)
			body := cobv(tc.status)
			body["calendario"] = map[string]any{"criacao": "2027-03-01T12:00:00.09Z"}
			f.on("GET /pix/v2/cobv/"+txid, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, body) })
			received(f, tc.pix...)
			ch, err := f.client(t, cfg, roots, inter.WithClock(func() time.Time { return now })).GetCharge(ctx, "pix:"+txid)
			if err != nil || ch.Status != tc.want {
				t.Fatalf("cobrança = %+v, %v", ch, err)
			}
			if tc.want == bank.ChargePaid && (ch.Amount != 45000 || ch.PaidAt == nil || !ch.PaidAt.Equal(time.Date(2027, 3, 9, 14, 30, 0, 270e6, time.UTC))) {
				t.Fatalf("pago = %d em %v", ch.Amount, ch.PaidAt)
			}
			q, _ := f.last()
			if v := q.URL.Query(); v.Get("txid") != txid || v.Get("inicio") != "2027-03-01T12:00:00Z" || v.Get("fim") != "2027-03-09T15:05:00Z" {
				t.Fatalf("busca = %v", v)
			}
		})
	}
}

// Se a busca falha, a conferência falha (e a fila tenta de novo): responder "em aberto"
// esconderia um pagamento. O erro não pode parecer "cobrança não encontrada".
func TestPixReceivedSearchFailing(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusNotFound, http.StatusInternalServerError} {
		f, cfg, roots := newFakeInter(t)
		f.on("GET /pix/v2/cobv/"+txid, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, cobv("ATIVA")) })
		f.on("GET /pix/v2/pix", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, status, map[string]any{"title": "x"}) })
		if _, err := f.client(t, cfg, roots).GetCharge(ctx, "pix:"+txid); err == nil || errors.Is(err, bank.ErrNotFound) {
			t.Fatalf("busca com %d: %v", status, err)
		}
	}
}

func TestInterOwnsOnlyItsCharges(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	c := f.client(t, cfg, roots)
	for id, want := range map[string]bool{"pix:" + txid: true, "bol:abc": true, "sim-ch-1": false, "sim-rec-1": false, "": false} {
		if bank.Owns(c, id) != want {
			t.Errorf("Owns(%q) = %v", id, !want)
		}
	}
}

func TestGetChargeUnknownID(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	c := f.client(t, cfg, roots)
	if _, err := c.GetCharge(ctx, "sim-ch-1"); !errors.Is(err, bank.ErrNotFound) {
		t.Fatalf("id de outro banco = %v", err)
	}
	if _, err := c.GetCharge(ctx, "pix:naoexiste00000000000000000000"); !errors.Is(err, bank.ErrNotFound) {
		t.Fatalf("txid que o Inter não conhece = %v", err)
	}
}

func TestCancelPixCharge(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("PATCH /pix/v2/cobv/"+txid, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, cobv("REMOVIDA_PELO_USUARIO_RECEBEDOR"))
	})
	if err := f.client(t, cfg, roots).CancelCharge(ctx, "pix:"+txid); err != nil {
		t.Fatal(err)
	}
	if _, body := f.last(); body["status"] != "REMOVIDA_PELO_USUARIO_RECEBEDOR" {
		t.Fatalf("corpo = %v", body)
	}
}
