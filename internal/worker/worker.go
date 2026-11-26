package worker

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"
	"golang.org/x/sync/errgroup"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/notify"
	"github.com/Syncforge-Company/gateway-golang/internal/webhooks"
)

// Worker runs the four consumers.
type Worker struct {
	Conn      *amqp.Connection
	Pool      *pgxpool.Pool
	Service   *app.Service
	Deliverer *webhooks.Deliverer
	Notifier  *notify.Notifier
	Alert     func(ctx context.Context, msg rabbitmq.Message, err error)
	Logger    *slog.Logger
	Prefix    string               // queue name prefix (tests); empty in production
	Retry     []rabbitmq.RetryStep // nil means the default steps
}

// Run consumes until ctx ends. If one consumer dies, Run returns its error so the
// process stops and Docker restarts it.
func (w *Worker) Run(ctx context.Context) error {
	consumers := map[string]rabbitmq.Handler{
		"gateway.billing": BillingHandler(JobsOf(w.Service)),
		"gateway.charges": ChargeHandler(w.Service),
		"gateway.webhooks": func(ctx context.Context, _ pgx.Tx, m rabbitmq.Message) error {
			return w.Deliverer.Deliver(ctx, m)
		},
		"gateway.emails": w.Notifier.HandleEvent,
	}
	g, ctx := errgroup.WithContext(ctx)
	for queue, handler := range consumers {
		q := w.Prefix + queue
		c := &rabbitmq.Consumer{Conn: w.Conn, Pool: w.Pool, Queue: q, Name: q, Alert: w.Alert, Logger: w.Logger, Retry: w.Retry}
		g.Go(func() error { return c.Run(ctx, handler) })
	}
	return g.Wait()
}
