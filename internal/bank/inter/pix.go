package inter

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
)

// validadeAposVencimento: quantos dias o Pix ainda pode ser pago depois do vencimento.
// O gateway cancela a cobrança quando cancela a fatura, então o limite do Inter só
// precisa ser maior que o prazo de tolerância das aplicações.
const validadeAposVencimento = 30

// A busca dos Pix recebidos vai da criação da cobrança (no máximo searchMax atrás) até um
// pouco depois de agora: o aviso pode chegar no mesmo segundo do pagamento, e o relógio do
// Inter não é o nosso.
const (
	searchMax   = 80 * 24 * time.Hour
	searchAhead = 5 * time.Minute
)

type cobvOut struct {
	TxID          string `json:"txid"`
	Status        string `json:"status"`
	PixCopiaECola string `json:"pixCopiaECola"`
	Calendario    struct {
		Criacao string `json:"criacao"`
	} `json:"calendario"`
	Valor struct {
		Original string `json:"original"`
	} `json:"valor"`
	Pix []pixOut `json:"pix"`
}

// pixOut é um Pix recebido.
type pixOut struct {
	TxID    string `json:"txid"`
	Horario string `json:"horario"`
	Valor   string `json:"valor"`
}

// statusPaid é a cobrança paga, como o Inter a chama.
const statusPaid = "CONCLUIDA"

// txidOf é o txid da fatura: o id dela sem hífens (32 caracteres, dentro dos 26 a 35 do
// Bacen). Sempre o mesmo para a mesma fatura: repetir o pedido não cria outra cobrança.
func txidOf(invoiceID string) string { return strings.ReplaceAll(invoiceID, "-", "") }

func (c *Client) createPix(ctx context.Context, req bank.ChargeRequest) (bank.Charge, error) {
	txid := txidOf(req.InvoiceID)
	devedor := map[string]any{"nome": req.Payer.Name}
	if doc := digits(req.Payer.Document); len(doc) == 11 {
		devedor["cpf"] = doc
	} else {
		devedor["cnpj"] = doc
	}
	body := map[string]any{
		"calendario": map[string]any{"dataDeVencimento": date(req.DueDate), "validadeAposVencimento": validadeAposVencimento},
		"devedor":    devedor,
		"valor":      map[string]any{"original": amount(req.Amount)},
		"chave":      c.cfg.PixKey,
	}
	if d := truncate(req.Description, 140); d != "" {
		body["solicitacaoPagador"] = d
	}
	var out cobvOut
	err := c.Do(ctx, "PUT", "/pix/v2/cobv/"+txid, body, &out)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status < 500 {
		// a cobrança pode já existir (um pedido repetido depois de uma resposta perdida):
		// se o Inter a conhece, é ela; se não, o erro do pedido vale
		if found, getErr := c.getCobv(ctx, txid); getErr == nil {
			if ch := pixCharge(found); ch.Status == bank.ChargePending {
				return ch, nil
			}
		}
		return bank.Charge{}, err
	}
	if err != nil {
		return bank.Charge{}, err
	}
	return pixCharge(out), nil
}

func (c *Client) getCobv(ctx context.Context, txid string) (cobvOut, error) {
	var out cobvOut
	err := c.Do(ctx, "GET", "/pix/v2/cobv/"+txid, nil, &out)
	return out, err
}

// getPix consulta a cobrança e, enquanto ela não consta como paga, os Pix recebidos com o
// txid dela: o Inter recebe o Pix e pode demorar a mudar a cobrança para CONCLUIDA (no
// sandbox, mais de 15 minutos), e dinheiro recebido não pode ficar sem baixa.
func (c *Client) getPix(ctx context.Context, txid string) (bank.Charge, error) {
	out, err := c.getCobv(ctx, txid)
	if err != nil {
		return bank.Charge{}, err
	}
	ch := pixCharge(out)
	if ch.Status == bank.ChargePaid {
		return ch, nil
	}
	got, ok, err := c.findReceived(ctx, out)
	if err != nil {
		// %v de propósito: um 404 da busca não é "cobrança não encontrada"
		return bank.Charge{}, fmt.Errorf("inter: buscar os Pix recebidos: %v", err)
	}
	if ok {
		out.Status, out.Pix = statusPaid, []pixOut{got}
		return pixCharge(out), nil
	}
	return ch, nil
}

// findReceived acha o primeiro Pix recebido com o txid da cobrança, de pelo menos o valor dela.
func (c *Client) findReceived(ctx context.Context, cobv cobvOut) (pixOut, bool, error) {
	from := c.now().Add(-searchMax)
	if t, err := time.Parse(time.RFC3339, cobv.Calendario.Criacao); err == nil && t.After(from) {
		from = t
	}
	q := url.Values{"txid": {cobv.TxID}, "inicio": {instant(from)}, "fim": {instant(c.now().Add(searchAhead))}}
	var out struct {
		Pix []pixOut `json:"pix"`
	}
	if err := c.Do(ctx, "GET", "/pix/v2/pix?"+q.Encode(), nil, &out); err != nil {
		return pixOut{}, false, err
	}
	var first pixOut
	var firstAt time.Time
	for _, p := range out.Pix {
		at, err := time.Parse(time.RFC3339, p.Horario)
		if err != nil || p.TxID != cobv.TxID || parseAmount(p.Valor) < parseAmount(cobv.Valor.Original) {
			continue
		}
		if first.TxID == "" || at.Before(firstAt) {
			first, firstAt = p, at
		}
	}
	return first, first.TxID != "", nil
}

// instant escreve um momento como o Pix pede: "2027-03-09T15:00:00Z".
func instant(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

func (c *Client) cancelPix(ctx context.Context, txid string) error {
	return c.Do(ctx, "PATCH", "/pix/v2/cobv/"+txid, map[string]any{"status": "REMOVIDA_PELO_USUARIO_RECEBEDOR"}, nil)
}

// pixCharge traduz a cobrança do Inter: ATIVA está em aberto, CONCLUIDA foi paga e
// REMOVIDA_* foi cancelada.
func pixCharge(out cobvOut) bank.Charge {
	ch := bank.Charge{ID: pixPrefix + out.TxID, PixCopyPaste: out.PixCopiaECola, Amount: parseAmount(out.Valor.Original)}
	switch {
	case out.Status == statusPaid:
		ch.Status = bank.ChargePaid
		if len(out.Pix) > 0 {
			if t, err := time.Parse(time.RFC3339, out.Pix[0].Horario); err == nil {
				ch.PaidAt = &t
			}
			if v := parseAmount(out.Pix[0].Valor); v > 0 {
				ch.Amount = v
			}
		}
	case strings.HasPrefix(out.Status, "REMOVIDA"):
		ch.Status = bank.ChargeCanceled
	default:
		ch.Status = bank.ChargePending
	}
	return ch
}

// truncate corta s em no máximo n letras.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
