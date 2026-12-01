package inter

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// O id de uma cobrança no gateway diz de qual API do Inter ela é: "pix:<txid>" (Pix com
// vencimento) ou "bol:<codigoSolicitacao>" (boleto com Pix).
const (
	pixPrefix    = "pix:"
	boletoPrefix = "bol:"
)

// Owns diz se o id é de uma cobrança emitida pelo Inter.
func (c *Client) Owns(id string) bool {
	return strings.HasPrefix(id, pixPrefix) || strings.HasPrefix(id, boletoPrefix)
}

// CreateCharge cria a cobrança de uma fatura avulsa: Pix com vencimento ou boleto com Pix.
func (c *Client) CreateCharge(ctx context.Context, req bank.ChargeRequest) (bank.Charge, error) {
	switch req.Method {
	case entities.MethodPix:
		return c.createPix(ctx, req)
	case entities.MethodBoleto:
		return c.createBoleto(ctx, req)
	default:
		return bank.Charge{}, fmt.Errorf("%w: cobrança avulsa com %q", bank.ErrNotSupported, req.Method)
	}
}

// GetCharge consulta a cobrança no Inter. Um id que não é de nenhuma API do Inter é
// bank.ErrNotFound.
func (c *Client) GetCharge(ctx context.Context, id string) (bank.Charge, error) {
	switch {
	case strings.HasPrefix(id, pixPrefix):
		return c.getPix(ctx, strings.TrimPrefix(id, pixPrefix))
	case strings.HasPrefix(id, boletoPrefix):
		return c.getBoleto(ctx, strings.TrimPrefix(id, boletoPrefix))
	default:
		return bank.Charge{}, bank.ErrNotFound
	}
}

// CancelCharge cancela a cobrança no Inter.
func (c *Client) CancelCharge(ctx context.Context, id string) error {
	switch {
	case strings.HasPrefix(id, pixPrefix):
		return c.cancelPix(ctx, strings.TrimPrefix(id, pixPrefix))
	case strings.HasPrefix(id, boletoPrefix):
		return c.cancelBoleto(ctx, strings.TrimPrefix(id, boletoPrefix))
	default:
		return bank.ErrNotFound
	}
}

// amount escreve centavos como o Inter pede: "450.00".
func amount(c utils.Cents) string {
	return fmt.Sprintf("%d.%02d", int64(c)/100, int64(c)%100)
}

// parseAmount lê "450.00" (ou "450") como centavos.
func parseAmount(s string) utils.Cents {
	s = strings.TrimSpace(s)
	whole, frac, _ := strings.Cut(s, ".")
	frac = (frac + "00")[:2]
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return 0
	}
	return utils.Cents(n)
}

// date é o dia do vencimento em Manaus, como o Inter pede: "2027-03-10".
func date(t time.Time) string { return t.In(utils.Manaus).Format(time.DateOnly) }

// digits tira a pontuação de um CPF/CNPJ.
func digits(doc string) string {
	return strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') {
			return r
		}
		return -1
	}, strings.ToUpper(doc))
}
