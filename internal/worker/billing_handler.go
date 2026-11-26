// Package worker wires the queues to their owners: billing routines, payment checks,
// event delivery to the applications and the e-mails. One consumer per queue.
package worker

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
)

// JobNames are the routines the scheduler publishes as job.<name>.
var JobNames = []string{
	"generate_invoices", "send_reminders", "expire_trials", "mark_overdue", "cancel_overdue",
	"end_canceled_periods", "retry_charges", "expire_authorizations", "reconcile",
}

// JobsOf maps each job name to its use case.
func JobsOf(s *app.Service) map[string]func(context.Context) error {
	return map[string]func(context.Context) error{
		"generate_invoices":     s.GenerateDueInvoices,
		"send_reminders":        s.SendReminders,
		"expire_trials":         s.ExpireTrials,
		"mark_overdue":          s.MarkOverdue,
		"cancel_overdue":        s.CancelOverdue,
		"end_canceled_periods":  s.EndCanceledPeriods,
		"retry_charges":         s.RetryCharges,
		"expire_authorizations": s.ExpireAuthorizations,
		"reconcile":             s.Reconcile,
	}
}

// BillingHandler runs the routine named in the routing key (job.<name>). An unknown
// name will never work: permanent, straight to the DLQ.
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
