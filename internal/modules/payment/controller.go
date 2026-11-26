package payment

import (
	"crypto/subtle"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/server"
)

// Controller recebe o webhook do banco. WebhookSecret é o segredo combinado que o banco
// manda em X-Webhook-Secret.
type Controller struct {
	Server        *server.Server
	WebhookSecret string
}

// RegisterRoutes adiciona POST /webhooks/bank.
func (ctl *Controller) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /webhooks/bank", ctl.bankWebhook)
}

// bankWebhook só enfileira uma conferência: nunca se confia no corpo para dar nada como pago.
func (ctl *Controller) bankWebhook(w http.ResponseWriter, r *http.Request) {
	given := r.Header.Get("X-Webhook-Secret")
	if ctl.WebhookSecret == "" || subtle.ConstantTimeCompare([]byte(given), []byte(ctl.WebhookSecret)) != 1 {
		server.WriteError(w, http.StatusUnauthorized, "unauthorized", "Não autorizado.")
		return
	}
	var in struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, server.MaxBody)
	if ctl.Server.Invalid(w, r, server.Decode(r, &in)) {
		return
	}
	if err := ctl.enqueueVerify(r, in.Kind, in.ID); ctl.Server.Invalid(w, r, err) {
		return
	}
	server.WriteJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
}

func (ctl *Controller) enqueueVerify(r *http.Request, kind, id string) error {
	if id == "" {
		return server.BadRequest("id obrigatório")
	}
	var key string
	var payload map[string]string
	switch kind {
	case "charge":
		key, payload = "charge.verify", map[string]string{"charge_id": id}
	case "recurrence":
		key, payload = "recurrence.verify", map[string]string{"recurrence_id": id}
	default:
		return server.BadRequest(fmt.Sprintf("kind inválido: %q (use charge ou recurrence)", kind))
	}
	return database.WithTx(r.Context(), ctl.Server.Pool, func(tx pgx.Tx) error {
		_, err := outbox.Add(r.Context(), tx, key, payload)
		return err
	})
}
