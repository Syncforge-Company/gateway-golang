package inter

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
)

// validadeAposVencimento: quantos dias o Pix ainda pode ser pago depois do vencimento.
// O gateway cancela a cobrança quando cancela a fatura, então o limite do Inter só
// precisa ser maior que o prazo de tolerância das aplicações.
const validadeAposVencimento = 30

type cobvOut struct {
	TxID          string `json:"txid"`
	Status        string `json:"status"`
	PixCopiaECola string `json:"pixCopiaECola"`
	Valor         struct {
		Original string `json:"original"`
	} `json:"valor"`
	Pix []struct {
		Horario string `json:"horario"`
		Valor   string `json:"valor"`
	} `json:"pix"`
}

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
		if ch, getErr := c.getPix(ctx, txid); getErr == nil && ch.Status == bank.ChargePending {
			return ch, nil
		}
		return bank.Charge{}, err
	}
	if err != nil {
		return bank.Charge{}, err
	}
	return pixCharge(out), nil
}

func (c *Client) getPix(ctx context.Context, txid string) (bank.Charge, error) {
	var out cobvOut
	if err := c.Do(ctx, "GET", "/pix/v2/cobv/"+txid, nil, &out); err != nil {
		return bank.Charge{}, err
	}
	return pixCharge(out), nil
}

func (c *Client) cancelPix(ctx context.Context, txid string) error {
	return c.Do(ctx, "PATCH", "/pix/v2/cobv/"+txid, map[string]any{"status": "REMOVIDA_PELO_USUARIO_RECEBEDOR"}, nil)
}

// pixCharge traduz a cobrança do Inter: ATIVA está em aberto, CONCLUIDA foi paga e
// REMOVIDA_* foi cancelada.
func pixCharge(out cobvOut) bank.Charge {
	ch := bank.Charge{ID: pixPrefix + out.TxID, PixCopyPaste: out.PixCopiaECola, Amount: parseAmount(out.Valor.Original)}
	switch {
	case out.Status == "CONCLUIDA":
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
