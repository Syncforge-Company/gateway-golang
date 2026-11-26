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

// Worker roda um consumidor por fila: as rotinas, a conferência dos pagamentos, os
// eventos para as aplicações e os e-mails.
type Worker struct {
	App       *App
	Conn      *amqp.Connection
	Deliverer *delivery.Deliverer
	Notifier  *notification.Notifier
	Alert     func(ctx context.Context, msg rabbitmq.Message, err error)
	Prefix    string               // prefixo dos nomes das filas (testes); vazio em produção
	Retry     []rabbitmq.RetryStep // nil quer dizer os passos padrão
}

// verifier manda a conferência de cobrança para o payment e a de recorrência para o autopay.
type verifier struct{ a *App }

func (v verifier) VerifyCharge(ctx context.Context, id string) error {
	return v.a.Payments.VerifyCharge(ctx, id)
}

func (v verifier) VerifyRecurrence(ctx context.Context, id string) error {
	return v.a.Autopay.VerifyRecurrence(ctx, id)
}

// Run consome até ctx acabar. Se um consumidor morre, Run devolve o erro dele, o
// processo para e o Docker o reinicia.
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
