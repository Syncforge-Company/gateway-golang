package jobs

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
)

// JobNames are the routines the scheduler publishes as job.<name>.
var JobNames = []string{
	"generate_invoices", "send_reminders", "expire_trials", "mark_overdue", "cancel_overdue",
	"end_canceled_periods", "retry_charges", "expire_authorizations", "reconcile",
}

// JobsOf maps each job name to its use case (the Pix Automático ones are in autopay).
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

// BillingHandler is the consumer of the gateway.billing queue: it runs the routine
// named in the routing key (job.<name>). An unknown name will never work: permanent,
// straight to the DLQ.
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
