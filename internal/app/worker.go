package app

import (
	"context"

	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"
	"golang.org/x/sync/errgroup"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/delivery"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/jobs"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/notification"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/payment"
)

// Worker runs one consumer per queue: the routines, the payment checks, the events to
// the applications and the e-mails.
type Worker struct {
	App       *App
	Conn      *amqp.Connection
	Deliverer *delivery.Deliverer
	Notifier  *notification.Notifier
	Alert     func(ctx context.Context, msg rabbitmq.Message, err error)
	Prefix    string               // queue name prefix (tests); empty in production
	Retry     []rabbitmq.RetryStep // nil means the default steps
}

// verifier routes charge checks to payment and recurrence checks to autopay.
type verifier struct{ a *App }

func (v verifier) VerifyCharge(ctx context.Context, id string) error {
	return v.a.Payments.VerifyCharge(ctx, id)
}

func (v verifier) VerifyRecurrence(ctx context.Context, id string) error {
	return v.a.Autopay.VerifyRecurrence(ctx, id)
}

// Run consumes until ctx ends. If one consumer dies, Run returns its error so the
// process stops and Docker restarts it.
func (w *Worker) Run(ctx context.Context) error {
	consumers := map[string]rabbitmq.Handler{
		"gateway.billing": jobs.BillingHandler(jobs.JobsOf(w.App.Jobs, w.App.Autopay)),
		"gateway.charges": payment.ChargeHandler(verifier{w.App}),
		"gateway.webhooks": func(ctx context.Context, _ pgx.Tx, m rabbitmq.Message) error {
			return w.Deliverer.Deliver(ctx, m)
		},
		"gateway.emails": w.Notifier.HandleEvent,
	}
	g, ctx := errgroup.WithContext(ctx)
	for queue, handler := range consumers {
		q := w.Prefix + queue
		c := &rabbitmq.Consumer{Conn: w.Conn, Pool: w.App.Pool, Queue: q, Name: q, Alert: w.Alert, Logger: w.App.Logger, Retry: w.Retry}
		g.Go(func() error { return c.Run(ctx, handler) })
	}
	return g.Wait()
}
