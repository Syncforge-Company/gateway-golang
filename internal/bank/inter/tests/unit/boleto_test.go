package unit

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/inter"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

const codigo = "183e982a-34e5-4bc0-9643-def5432a0001"

// fast faz a espera do boleto caber no teste.
var fast = inter.WithBoletoWait(5*time.Millisecond, 200*time.Millisecond)

func boletoRequest() bank.ChargeRequest {
	req := pixRequest()
	req.Method = entities.MethodBoleto
	req.Payer.Address = &entities.Address{Street: "Av. Djalma Batista", Number: "1200", Complement: "sala 3",
		District: "Chapada", City: "Manaus", State: "AM", ZIP: "69050010"}
	return req
}

func cobranca(situacao string) map[string]any {
	return cobrancaWithPix(situacao, "00020101021226...BOLETO")
}

func cobrancaWithPix(situacao, pix string) map[string]any {
	return map[string]any{
		"cobranca": map[string]any{"codigoSolicitacao": codigo, "seuNumero": "6f1c2a3b0000400", "situacao": situacao,
			"dataSituacao": "2027-03-09", "valorNominal": 450.00, "valorTotalRecebido": "450.00"},
		"boleto": map[string]any{"linhaDigitavel": "07790001000000000000000000000000000000000000000", "codigoBarras": "0779"},
		"pix":    map[string]any{"txid": "abc", "pixCopiaECola": pix},
	}
}

// emits responde à emissão com o código e à consulta com as situações em sequência
// (a última se repete).
func emits(f *fakeInter, situacoes ...string) {
	f.on("POST /cobranca/v3/cobrancas", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"codigoSolicitacao": codigo})
	})
	var n atomic.Int32
	f.on("GET /cobranca/v3/cobrancas/"+codigo, func(w http.ResponseWriter, _ *http.Request) {
		i := int(n.Add(1)) - 1
		if i >= len(situacoes) {
			i = len(situacoes) - 1
		}
		writeJSON(w, http.StatusOK, cobranca(situacoes[i]))
	})
}

func TestCreateBoleto(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	emits(f, "EM_PROCESSAMENTO", "EM_PROCESSAMENTO", "A_RECEBER")
	var sent map[string]any
	f.on("POST /cobranca/v3/cobrancas", func(w http.ResponseWriter, r *http.Request) {
		_, sent = f.last()
		writeJSON(w, http.StatusOK, map[string]any{"codigoSolicitacao": codigo})
	})

	ch, err := f.client(t, cfg, roots, fast).CreateCharge(ctx, boletoRequest())
	if err != nil {
		t.Fatal(err)
	}
	if ch.ID != "bol:"+codigo || ch.Status != bank.ChargePending || ch.BoletoLine == "" || ch.PixCopyPaste == "" ||
		ch.BoletoURL != "https://gateway.example/boletos/"+invoiceID+".pdf" || ch.Amount != 45000 {
		t.Fatalf("cobrança = %+v", ch)
	}

	pag := sent["pagador"].(map[string]any)
	if sent["seuNumero"] != "6f1c2a3b0000400" || sent["valorNominal"] != 450.0 || sent["dataVencimento"] != "2027-03-10" ||
		sent["numDiasAgenda"] != float64(30) {
		t.Fatalf("corpo = %v", sent)
	}
	if pag["cpfCnpj"] != "12345678000190" || pag["tipoPessoa"] != "JURIDICA" || pag["nome"] != "Loja Exemplo" ||
		pag["endereco"] != "Av. Djalma Batista" || pag["numero"] != "1200" || pag["bairro"] != "Chapada" ||
		pag["cidade"] != "Manaus" || pag["uf"] != "AM" || pag["cep"] != "69050010" || pag["email"] != "f@loja.example" {
		t.Fatalf("pagador = %v", pag)
	}
	if formas, _ := sent["formasRecebimento"].([]any); len(formas) != 2 {
		t.Fatalf("formasRecebimento = %v", sent["formasRecebimento"])
	}
}

func TestBoletoWithoutAddressNeverCallsInter(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	req := boletoRequest()
	req.Payer.Address = nil
	if _, err := f.client(t, cfg, roots, fast).CreateCharge(ctx, req); !errors.Is(err, utils.ErrAddressRequired) {
		t.Fatalf("sem endereço = %v", err)
	}
	if f.tokens.Load() != 0 {
		t.Fatal("chamou o Inter sem endereço")
	}
}

// Ponto de revisão 3: o boleto não sai do processamento dentro do prazo, ou o Inter
// falha a emissão.
func TestBoletoThatNeverGetsReady(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	emits(f, "EM_PROCESSAMENTO")
	if _, err := f.client(t, cfg, roots, fast).CreateCharge(ctx, boletoRequest()); err == nil || !strings.Contains(err.Error(), "processamento") {
		t.Fatalf("sempre em processamento = %v", err)
	}

	f2, cfg2, roots2 := newFakeInter(t)
	emits(f2, "FALHA_EMISSAO")
	if _, err := f2.client(t, cfg2, roots2, fast).CreateCharge(ctx, boletoRequest()); err == nil || !strings.Contains(err.Error(), "emissão") {
		t.Fatalf("falha na emissão = %v", err)
	}
}

// Ponto de revisão 3: o pedido repetido dentro dos 30 minutos do Inter é recusado como
// duplicado; o boleto que já existe é achado pelo seuNumero.
func TestBoletoAgainFindsTheExisting(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	emits(f, "A_RECEBER")
	f.on("POST /cobranca/v3/cobrancas", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"title": "Cobrança duplicada", "status": 400})
	})
	var query string
	f.on("GET /cobranca/v3/cobrancas", func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		writeJSON(w, http.StatusOK, map[string]any{"cobrancas": []any{cobranca("A_RECEBER")}})
	})

	ch, err := f.client(t, cfg, roots, fast).CreateCharge(ctx, boletoRequest())
	if err != nil || ch.ID != "bol:"+codigo || ch.BoletoLine == "" {
		t.Fatalf("repetição = %+v, %v", ch, err)
	}
	if !strings.Contains(query, "seuNumero=6f1c2a3b0000400") || !strings.Contains(query, "dataInicial=2027-03-10") {
		t.Fatalf("busca = %s", query)
	}
}

func TestGetBoleto(t *testing.T) {
	cases := map[string]bank.ChargeStatus{
		"A_RECEBER": bank.ChargePending, "ATRASADO": bank.ChargePending, "EM_PROCESSAMENTO": bank.ChargePending,
		"RECEBIDO": bank.ChargePaid, "MARCADO_RECEBIDO": bank.ChargePaid,
		"CANCELADO": bank.ChargeCanceled, "EXPIRADO": bank.ChargeCanceled,
	}
	for situacao, want := range cases {
		f, cfg, roots := newFakeInter(t)
		emits(f, situacao)
		ch, err := f.client(t, cfg, roots, fast).GetCharge(ctx, "bol:"+codigo)
		if err != nil || ch.Status != want {
			t.Fatalf("%s: %+v, %v", situacao, ch, err)
		}
		if want == bank.ChargePaid && ch.PaidAt == nil {
			t.Fatalf("%s sem data do pagamento", situacao)
		}
	}
}

func TestCancelBoleto(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("POST /cobranca/v3/cobrancas/"+codigo+"/cancelar", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	if err := f.client(t, cfg, roots).CancelCharge(ctx, "bol:"+codigo); err != nil {
		t.Fatal(err)
	}
	if _, body := f.last(); body["motivoCancelamento"] == "" || body["motivoCancelamento"] == nil {
		t.Fatalf("corpo = %v", body)
	}
}

func TestBoletoPDF(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	pdf := []byte("%PDF-1.4 boleto")
	f.on("GET /cobranca/v3/cobrancas/"+codigo+"/pdf", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"pdf": base64.StdEncoding.EncodeToString(pdf)})
	})
	c := f.client(t, cfg, roots)
	got, err := c.BoletoPDF(ctx, "bol:"+codigo)
	if err != nil || string(got) != string(pdf) {
		t.Fatalf("pdf = %q, %v", got, err)
	}
	if _, err := c.BoletoPDF(ctx, "pix:"+txid); !errors.Is(err, bank.ErrNotFound) {
		t.Fatalf("pdf de um Pix = %v", err)
	}
}

// No sandbox de verdade o Pix do boleto chega um pouco depois da linha digitável: a
// emissão espera por ele (dentro do mesmo prazo).
func TestBoletoWaitsForThePix(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	f.on("POST /cobranca/v3/cobrancas", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"codigoSolicitacao": codigo})
	})
	var n atomic.Int32
	f.on("GET /cobranca/v3/cobrancas/"+codigo, func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) < 3 {
			writeJSON(w, http.StatusOK, cobrancaWithPix("A_RECEBER", ""))
			return
		}
		writeJSON(w, http.StatusOK, cobranca("A_RECEBER"))
	})
	ch, err := f.client(t, cfg, roots, fast).CreateCharge(ctx, boletoRequest())
	if err != nil || ch.PixCopyPaste == "" || ch.BoletoLine == "" {
		t.Fatalf("boleto = %+v, %v", ch, err)
	}

	// sem o Pix até o fim do prazo, o boleto vale do mesmo jeito (a linha digitável paga)
	f2, cfg2, roots2 := newFakeInter(t)
	f2.on("POST /cobranca/v3/cobrancas", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"codigoSolicitacao": codigo})
	})
	f2.on("GET /cobranca/v3/cobrancas/"+codigo, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, cobrancaWithPix("A_RECEBER", ""))
	})
	ch, err = f2.client(t, cfg2, roots2, fast).CreateCharge(ctx, boletoRequest())
	if err != nil || ch.BoletoLine == "" || ch.PixCopyPaste != "" {
		t.Fatalf("boleto sem Pix = %+v, %v", ch, err)
	}
}

// O boleto já foi emitido: um limite de requisições (429) ou uma falha do Inter na consulta
// não pode virar erro para o cliente antes do fim da espera.
func TestBoletoWaitSurvivesAPassingFailure(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError} {
		f, cfg, roots := newFakeInter(t)
		emits(f, "A_RECEBER")
		var n atomic.Int32
		f.on("GET /cobranca/v3/cobrancas/"+codigo, func(w http.ResponseWriter, _ *http.Request) {
			if n.Add(1) <= 2 {
				writeJSON(w, status, map[string]any{"title": "x"})
				return
			}
			writeJSON(w, http.StatusOK, cobranca("A_RECEBER"))
		})
		ch, err := f.client(t, cfg, roots, fast).CreateCharge(ctx, boletoRequest())
		if err != nil || ch.BoletoLine == "" {
			t.Fatalf("%d na consulta: %+v, %v", status, ch, err)
		}
	}
}

func TestBoletoWaitGivesUpWhenTheFailureStays(t *testing.T) {
	f, cfg, roots := newFakeInter(t)
	emits(f, "A_RECEBER")
	f.on("GET /cobranca/v3/cobrancas/"+codigo, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"title": "x"})
	})
	if _, err := f.client(t, cfg, roots, fast).CreateCharge(ctx, boletoRequest()); err == nil {
		t.Fatal("devolveu um boleto que o Inter nunca confirmou")
	}
}
