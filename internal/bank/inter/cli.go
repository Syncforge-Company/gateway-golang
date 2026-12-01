package inter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

const usage = `uso: gatewayctl inter <comando>
  token                    confere as credenciais e o certificado (pede um token)
  webhooks <url-publica>   cadastra no Inter os webhooks do Pix e da Cobrança em <url>/webhooks/inter/<token>
  pagar <id> [pix|boleto]  só no sandbox: paga a cobrança (pix:... ou bol:...); o boleto é pago com Pix, ou boleto
`

// RunCLI roda os comandos "gatewayctl inter ..." com o cliente dado. Devolve o código de
// saída: 0 deu certo, 1 falhou, 2 uso errado.
func RunCLI(ctx context.Context, args []string, out, errOut io.Writer, c *Client) int {
	if len(args) == 0 {
		fmt.Fprint(errOut, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "token":
		if _, err = c.Token(ctx); err == nil {
			fmt.Fprintf(out, "Credenciais e certificado aceitos pelo Inter (%s).\n", c.cfg.Env)
		}
	case "webhooks":
		if len(args) != 2 {
			fmt.Fprint(errOut, usage)
			return 2
		}
		var hook string
		if hook, err = c.RegisterWebhooks(ctx, args[1]); err == nil {
			masked := strings.TrimSuffix(hook, c.cfg.WebhookToken) + "<GATEWAY_INTER_WEBHOOK_TOKEN>"
			fmt.Fprintf(out, "Webhooks do Pix (chave %s) e da Cobrança cadastrados em %s\n", c.cfg.PixKey, masked)
		}
	case "pagar":
		if len(args) < 2 || len(args) > 3 {
			fmt.Fprint(errOut, usage)
			return 2
		}
		via := "pix"
		if len(args) == 3 {
			via = args[2]
		}
		if err = c.PaySandbox(ctx, args[1], via); err == nil {
			fmt.Fprintf(out, "Pago no sandbox: %s. A conferência (ou o webhook) leva a fatura a paga.\n", args[1])
		}
	default:
		fmt.Fprint(errOut, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintf(errOut, "erro: %v\n", err)
		return 1
	}
	return 0
}

// RegisterWebhooks cadastra no Inter os webhooks do Pix (na chave configurada) e da
// Cobrança, os dois em <publicURL>/webhooks/inter/<token>. Devolve o endereço cadastrado.
func (c *Client) RegisterWebhooks(ctx context.Context, publicURL string) (string, error) {
	u, err := url.Parse(strings.TrimRight(publicURL, "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("o Inter só chama endereços https:// (o domínio do webhook, com o certificado do Inter no Caddy)")
	}
	hook := u.String() + "/webhooks/inter/" + c.cfg.WebhookToken
	body := map[string]any{"webhookUrl": hook}
	if err := c.Do(ctx, "PUT", "/pix/v2/webhook/"+url.PathEscape(c.cfg.PixKey), body, nil); err != nil {
		return "", fmt.Errorf("webhook do Pix: %w", err)
	}
	if err := c.Do(ctx, "PUT", "/cobranca/v3/cobrancas/webhook", body, nil); err != nil {
		return "", fmt.Errorf("webhook da Cobrança: %w", err)
	}
	return hook, nil
}

// PaySandbox paga uma cobrança no sandbox do Inter (as rotas de pagar só existem lá): o
// Pix com vencimento pelo valor dele; o boleto com Pix ou com boleto (via).
func (c *Client) PaySandbox(ctx context.Context, chargeID, via string) error {
	if c.cfg.Env != "sandbox" {
		return errors.New("pagar só existe no sandbox do Inter (GATEWAY_INTER_ENV=sandbox)")
	}
	switch {
	case strings.HasPrefix(chargeID, pixPrefix):
		txid := strings.TrimPrefix(chargeID, pixPrefix)
		out, err := c.getCobv(ctx, txid)
		if err != nil {
			return err
		}
		ch := pixCharge(out)
		// a rota cobv/pagar/{txid} da documentação responde 404 no sandbox; esta, que paga
		// pelo Copia e Cola, funciona para a cobrança com vencimento também
		return c.Do(ctx, "POST", "/pix/v2/sandbox/cob/pagamento",
			map[string]any{"qrCode": ch.PixCopyPaste, "valor": float64(ch.Amount) / 100}, nil)
	case strings.HasPrefix(chargeID, boletoPrefix):
		with := map[string]string{"pix": "PIX", "boleto": "BOLETO"}[via]
		if with == "" {
			return fmt.Errorf("pagar o boleto com %q: use pix ou boleto", via)
		}
		code := strings.TrimPrefix(chargeID, boletoPrefix)
		return c.Do(ctx, "POST", "/cobranca/v3/cobrancas/"+url.PathEscape(code)+"/pagar", map[string]any{"pagarCom": with}, nil)
	default:
		return fmt.Errorf("id de cobrança do Inter inválido: %q (pix:... ou bol:...)", chargeID)
	}
}
