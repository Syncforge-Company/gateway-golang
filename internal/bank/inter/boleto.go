package inter

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// numDiasAgenda: quantos dias depois do vencimento o Inter cancela o boleto sozinho. O
// gateway cancela antes, quando cancela a fatura.
const numDiasAgenda = 30

type cobrancaOut struct {
	Cobranca struct {
		CodigoSolicitacao  string  `json:"codigoSolicitacao"`
		Situacao           string  `json:"situacao"`
		DataSituacao       string  `json:"dataSituacao"`
		ValorNominal       float64 `json:"valorNominal"`
		ValorTotalRecebido string  `json:"valorTotalRecebido"`
	} `json:"cobranca"`
	Boleto struct {
		LinhaDigitavel string `json:"linhaDigitavel"`
	} `json:"boleto"`
	Pix struct {
		PixCopiaECola string `json:"pixCopiaECola"`
	} `json:"pix"`
}

// seuNumeroOf é o "seu número" do boleto: os 15 primeiros caracteres do id da fatura sem
// hífens (o Inter aceita no máximo 15). Junto com valor, vencimento e documento, é a
// chave com que o Inter recusa uma emissão repetida em 30 minutos.
func seuNumeroOf(invoiceID string) string { return txidOf(invoiceID)[:15] }

func (c *Client) createBoleto(ctx context.Context, req bank.ChargeRequest) (bank.Charge, error) {
	a := req.Payer.Address
	if a == nil {
		return bank.Charge{}, utils.ErrAddressRequired
	}
	doc := digits(req.Payer.Document)
	tipo := "JURIDICA"
	if len(doc) == 11 {
		tipo = "FISICA"
	}
	pagador := map[string]any{
		"cpfCnpj": doc, "tipoPessoa": tipo, "nome": truncate(req.Payer.Name, 100),
		"endereco": a.Street, "cidade": a.City, "uf": a.State, "cep": a.ZIP,
	}
	for k, v := range map[string]string{"numero": a.Number, "complemento": a.Complement, "bairro": a.District,
		"email": truncate(req.Payer.Email, 50)} {
		if v != "" {
			pagador[k] = v
		}
	}
	seuNumero := seuNumeroOf(req.InvoiceID)
	body := map[string]any{
		"seuNumero": seuNumero, "valorNominal": float64(req.Amount) / 100, "dataVencimento": date(req.DueDate),
		"numDiasAgenda": numDiasAgenda, "pagador": pagador, "formasRecebimento": []string{"BOLETO", "PIX"},
	}

	var created struct {
		CodigoSolicitacao string `json:"codigoSolicitacao"`
	}
	err := c.Do(ctx, "POST", "/cobranca/v3/cobrancas", body, &created)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status < 500 {
		// pode ser a mesma emissão repetida (o Inter recusa por 30 minutos): o boleto
		// que já existe é achado pelo seu número
		code, findErr := c.findBoleto(ctx, seuNumero, date(req.DueDate))
		if findErr != nil {
			return bank.Charge{}, err
		}
		created.CodigoSolicitacao = code
	} else if err != nil {
		return bank.Charge{}, err
	}
	ch, err := c.waitBoleto(ctx, created.CodigoSolicitacao)
	if err == nil {
		ch.BoletoURL = c.publicURL + "/boletos/" + req.InvoiceID + ".pdf"
	}
	return ch, err
}

// waitBoleto consulta o boleto até ele sair do processamento (a emissão é assíncrona).
func (c *Client) waitBoleto(ctx context.Context, code string) (bank.Charge, error) {
	deadline := c.now().Add(c.boletoWait)
	for {
		out, err := c.getCobranca(ctx, code)
		if err != nil && (!passing(err) || !c.now().Before(deadline)) {
			return bank.Charge{}, err
		}
		switch {
		case err != nil:
			// o boleto já foi emitido: espera o limite ou a falha do Inter passar
		case out.Cobranca.Situacao == "FALHA_EMISSAO":
			return bank.Charge{}, fmt.Errorf("inter: o Inter falhou a emissão do boleto %s", code)
		case out.Cobranca.Situacao == "EM_PROCESSAMENTO":
			if !c.now().Before(deadline) {
				return bank.Charge{}, fmt.Errorf("inter: boleto %s ainda em processamento depois de %s", code, c.boletoWait)
			}
		default:
			// o Pix do boleto chega um pouco depois da linha digitável: espera por ele no
			// mesmo prazo; sem ele, o boleto vale do mesmo jeito
			if out.Pix.PixCopiaECola != "" || out.Cobranca.Situacao != "A_RECEBER" || !c.now().Before(deadline) {
				return c.boletoCharge(out), nil
			}
		}
		select {
		case <-ctx.Done():
			return bank.Charge{}, ctx.Err()
		case <-time.After(c.boletoEvery):
		}
	}
}

// passing diz se o erro do Inter passa sozinho: limite de requisições ou falha dele.
func passing(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && (apiErr.Status == http.StatusTooManyRequests || apiErr.Status >= 500)
}

// findBoleto acha um boleto pelo seu número, nas emissões com o vencimento dado.
func (c *Client) findBoleto(ctx context.Context, seuNumero, due string) (string, error) {
	q := url.Values{"seuNumero": {seuNumero}, "dataInicial": {due}, "dataFinal": {due}, "filtrarDataPor": {"VENCIMENTO"}}
	var out struct {
		Cobrancas []cobrancaOut `json:"cobrancas"`
	}
	if err := c.Do(ctx, "GET", "/cobranca/v3/cobrancas?"+q.Encode(), nil, &out); err != nil {
		return "", err
	}
	for _, it := range out.Cobrancas {
		if code := it.Cobranca.CodigoSolicitacao; code != "" && it.Cobranca.Situacao != "CANCELADO" {
			return code, nil
		}
	}
	return "", bank.ErrNotFound
}

func (c *Client) getCobranca(ctx context.Context, code string) (cobrancaOut, error) {
	var out cobrancaOut
	err := c.Do(ctx, "GET", "/cobranca/v3/cobrancas/"+url.PathEscape(code), nil, &out)
	return out, err
}

func (c *Client) getBoleto(ctx context.Context, code string) (bank.Charge, error) {
	out, err := c.getCobranca(ctx, code)
	if err != nil {
		return bank.Charge{}, err
	}
	return c.boletoCharge(out), nil
}

func (c *Client) cancelBoleto(ctx context.Context, code string) error {
	return c.Do(ctx, "POST", "/cobranca/v3/cobrancas/"+url.PathEscape(code)+"/cancelar",
		map[string]any{"motivoCancelamento": "Fatura cancelada"}, nil)
}

// BoletoPDF baixa o PDF do boleto (o Inter o devolve em base64, não num link público;
// o gateway o serve em /boletos/<fatura>.pdf).
func (c *Client) BoletoPDF(ctx context.Context, chargeID string) ([]byte, error) {
	code, ok := strings.CutPrefix(chargeID, boletoPrefix)
	if !ok {
		return nil, bank.ErrNotFound
	}
	var out struct {
		PDF string `json:"pdf"`
	}
	if err := c.Do(ctx, "GET", "/cobranca/v3/cobrancas/"+url.PathEscape(code)+"/pdf", nil, &out); err != nil {
		return nil, err
	}
	pdf, err := base64.StdEncoding.DecodeString(out.PDF)
	if err != nil {
		return nil, fmt.Errorf("inter: PDF do boleto ilegível: %w", err)
	}
	return pdf, nil
}

// boletoCharge traduz o boleto do Inter: RECEBIDO e MARCADO_RECEBIDO foram pagos,
// CANCELADO e EXPIRADO foram cancelados, o resto está em aberto.
func (c *Client) boletoCharge(out cobrancaOut) bank.Charge {
	cb := out.Cobranca
	ch := bank.Charge{
		ID: boletoPrefix + cb.CodigoSolicitacao, BoletoLine: out.Boleto.LinhaDigitavel, PixCopyPaste: out.Pix.PixCopiaECola,
		Amount: utils.Cents(cb.ValorNominal*100 + 0.5),
	}
	switch cb.Situacao {
	case "RECEBIDO", "MARCADO_RECEBIDO":
		ch.Status = bank.ChargePaid
		if t, err := parseDate(cb.DataSituacao); err == nil {
			ch.PaidAt = &t
		}
		if v := parseAmount(cb.ValorTotalRecebido); v > 0 {
			ch.Amount = v
		}
	case "CANCELADO", "EXPIRADO":
		ch.Status = bank.ChargeCanceled
	default:
		ch.Status = bank.ChargePending
	}
	return ch
}

// parseDate lê a data do Inter, com ou sem horário.
func parseDate(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.ParseInLocation(time.DateOnly, s, utils.Manaus)
}
