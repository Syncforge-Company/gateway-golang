package jobs

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
)

// JobNames são as rotinas que o scheduler publica como job.<nome>.
var JobNames = []string{
	"generate_invoices", "send_reminders", "expire_trials", "mark_overdue", "cancel_overdue",
	"end_canceled_periods", "retry_charges", "expire_authorizations", "reconcile",
}

// JobsOf liga cada nome de rotina ao seu caso de uso (as do Pix Automático estão no autopay).
func JobsOf(s *Service, ap *autopay.Service) map[string]func(context.Context) error {
	return map[string]func(context.Context) error{
		"generate_invoices":     s.GenerateDueInvoices,
		"send_reminders":        s.SendReminders,
		"expire_trials":         s.ExpireTrials,
		"mark_overdue":          s.MarkOverdue,
		"cancel_overdue":        s.CancelOverdue,
		"end_canceled_periods":  s.EndCanceledPeriods,
		"retry_charges":         ap.RetryCharges,
		"expire_authorizations": ap.ExpireAuthorizations,
		"reconcile":             s.Reconcile,
	}
}

// BillingHandler é o consumidor da fila gateway.billing: roda a rotina com o nome da
// routing key (job.<nome>). Um nome desconhecido nunca vai funcionar: permanente, direto
// para a DLQ.
func BillingHandler(jobs map[string]func(context.Context) error) rabbitmq.Handler {
	return func(ctx context.Context, _ pgx.Tx, msg rabbitmq.Message) error {
		name := strings.TrimPrefix(msg.RoutingKey, "job.")
		run, ok := jobs[name]
		if !ok {
			return fmt.Errorf("rotina desconhecida %q: %w", name, rabbitmq.ErrPermanent)
		}
		return run(ctx)
	}
}
