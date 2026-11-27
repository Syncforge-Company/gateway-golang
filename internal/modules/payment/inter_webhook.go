package payment

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/server"
)

// InterWebhook recebe os avisos do Banco Inter em /webhooks/inter/<Token>. O Inter não
// assina o corpo: ele chama com o certificado dele (mTLS, conferido no Caddy) e o token
// no caminho é segredo nosso. Como no /webhooks/bank, o aviso só pede conferência: quem
// decide se algo foi pago é a consulta ao Inter.
type InterWebhook struct {
	Server *server.Server
	Token  string
}

// RegisterRoutes adiciona POST /webhooks/inter/{token}; sem token configurado, a rota
// não existe.
func (h *InterWebhook) RegisterRoutes(mux *http.ServeMux) {
	if h.Token == "" {
		return
	}
	mux.HandleFunc("POST /webhooks/inter/{token}", h.receive)
}

func (h *InterWebhook) receive(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.PathValue("token")), []byte(h.Token)) != 1 {
		server.WriteError(w, http.StatusUnauthorized, "unauthorized", "Não autorizado.")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, server.MaxBody))
	if err != nil {
		server.WriteError(w, http.StatusRequestEntityTooLarge, "too_large", "Corpo grande demais.")
		return
	}
	ids, err := interChargeIDs(raw)
	if h.Server.Invalid(w, r, err) {
		return
	}
	err = database.WithTx(r.Context(), h.Server.Pool, func(tx pgx.Tx) error {
		for _, id := range ids {
			if _, err := outbox.Add(r.Context(), tx, "charge.verify", map[string]string{"charge_id": id}); err != nil {
				return err
			}
		}
		return nil
	})
	if h.Server.Invalid(w, r, err) {
		return
	}
	server.WriteJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
}

// interChargeIDs tira do aviso os ids das cobranças, como o gateway os guarda: o Pix
// manda {"pix":[{"txid":...}]} ("pix:<txid>") e a Cobrança, uma lista de
// {"codigoSolicitacao":...} ("bol:<código>").
func interChargeIDs(raw []byte) ([]string, error) {
	raw = bytes.TrimSpace(raw)
	var ids []string
	if len(raw) > 0 && raw[0] == '[' {
		var list []struct {
			CodigoSolicitacao string `json:"codigoSolicitacao"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, server.BadRequest("aviso da Cobrança inválido")
		}
		for _, it := range list {
			if it.CodigoSolicitacao != "" {
				ids = append(ids, "bol:"+it.CodigoSolicitacao)
			}
		}
	} else {
		var pix struct {
			Pix []struct {
				TxID string `json:"txid"`
			} `json:"pix"`
		}
		if err := json.Unmarshal(raw, &pix); err != nil {
			return nil, server.BadRequest("aviso do Pix inválido")
		}
		for _, it := range pix.Pix {
			if it.TxID != "" {
				ids = append(ids, "pix:"+it.TxID)
			}
		}
	}
	if len(ids) == 0 {
		return nil, server.BadRequest("aviso sem cobrança para conferir")
	}
	return ids, nil
}
