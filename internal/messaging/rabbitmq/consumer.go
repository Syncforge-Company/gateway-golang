package rabbitmq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/inbox"
)

// ErrPermanent marca um erro que nenhuma nova tentativa resolve (embrulhe-o:
// fmt.Errorf("...: %w", ErrPermanent)). A mensagem vai direto para a DLQ.
var ErrPermanent = errors.New("erro permanente")

// Cabeçalhos que o consumidor usa para levar uma mensagem pelas filas de espera.
const (
	headerAttempt    = "x-attempt"     // 1 na primeira entrega
	headerRoutingKey = "x-routing-key" // a routing key original (a fila de espera devolve com o nome da fila)
	headerError      = "x-error"       // por que terminou na DLQ
)

// Message é uma entrega como o handler a vê.
type Message struct {
	ID         string
	RoutingKey string
	Body       []byte
	Attempt    int
}

// Handler processa uma mensagem dentro de uma transação aberta pelo consumidor: as
// gravações dele e o registro no inbox são confirmados juntos, ou nenhum.
type Handler func(ctx context.Context, tx pgx.Tx, msg Message) error

// Consumer lê uma fila com entrega "pelo menos uma vez" e faz o efeito acontecer uma vez só.
type Consumer struct {
	Conn        *amqp.Connection
	Pool        *pgxpool.Pool
	Queue       string
	Name        string // o nome do consumidor no inbox
	Prefetch    int    // 10 quando zero
	MaxAttempts int    // 5 quando zero
	Retry       []RetryStep
	Alert       func(ctx context.Context, msg Message, err error)
	Logger      *slog.Logger
}

// Run consome até ctx ser cancelado. A mensagem em andamento termina antes de ele
// voltar (encerramento limpo).
func (c *Consumer) Run(ctx context.Context, handle Handler) error {
	if c.Prefetch == 0 {
		c.Prefetch = 10
	}
	if c.MaxAttempts == 0 {
		c.MaxAttempts = 5
	}
	if c.Retry == nil {
		c.Retry = DefaultRetrySteps
	}

	ch, err := c.Conn.Channel()
	if err != nil {
		return fmt.Errorf("consumidor %s: canal: %w", c.Queue, err)
	}
	defer ch.Close()
	if err := ch.Qos(c.Prefetch, 0, false); err != nil {
		return fmt.Errorf("consumidor %s: qos: %w", c.Queue, err)
	}
	pub, err := NewPublisher(c.Conn)
	if err != nil {
		return err
	}
	defer pub.Close()

	tag := c.Name + "-" + c.Queue
	deliveries, err := ch.Consume(c.Queue, tag, false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consumidor %s: consumir: %w", c.Queue, err)
	}

	for {
		select {
		case <-ctx.Done():
			_ = ch.Cancel(tag, false)
			return nil
		case d, ok := <-deliveries:
			if !ok {
				return fmt.Errorf("consumidor %s: o canal fechou", c.Queue)
			}
			// A entrega termina mesmo que ctx seja cancelado no meio.
			if err := c.handle(context.WithoutCancel(ctx), pub, d, handle); err != nil {
				_ = d.Nack(false, true) // nem deu para redirecionar: volta para a fila
				if c.Logger != nil {
					c.Logger.Error("consumidor: mensagem devolvida à fila", "queue", c.Queue, "id", d.MessageId, "err", err)
				}
				continue
			}
			_ = d.Ack(false)
		}
	}
}

func toMessage(d amqp.Delivery) Message {
	m := Message{ID: d.MessageId, RoutingKey: d.RoutingKey, Body: d.Body, Attempt: 1}
	if v, ok := d.Headers[headerAttempt].(int32); ok && v > 0 {
		m.Attempt = int(v)
	}
	if v, ok := d.Headers[headerRoutingKey].(string); ok && v != "" {
		m.RoutingKey = v
	}
	return m
}

// handle só devolve erro quando a mensagem não pôde ser processada nem redirecionada.
func (c *Consumer) handle(ctx context.Context, pub *Publisher, d amqp.Delivery, handle Handler) error {
	msg := toMessage(d)

	herr := c.process(ctx, msg, handle)
	if herr == nil {
		return nil
	}

	headers := map[string]any{headerRoutingKey: msg.RoutingKey}
	for k, v := range d.Headers {
		if k != headerAttempt && k != headerRoutingKey && k != headerError {
			headers[k] = v
		}
	}
	if errors.Is(herr, ErrPermanent) || msg.Attempt >= c.MaxAttempts {
		headers[headerAttempt] = int32(msg.Attempt)
		headers[headerError] = herr.Error()
		if err := pub.Publish(ctx, "", DLQ(c.Queue), msg.ID, d.Body, headers); err != nil {
			return err
		}
		if c.Alert != nil {
			c.Alert(ctx, msg, herr)
		}
		return nil
	}

	step := c.Retry[min(msg.Attempt-1, len(c.Retry)-1)]
	headers[headerAttempt] = int32(msg.Attempt + 1)
	if c.Logger != nil {
		c.Logger.Warn("consumidor: nova tentativa", "queue", c.Queue, "id", msg.ID, "attempt", msg.Attempt, "wait", step.Suffix, "err", herr)
	}
	return pub.Publish(ctx, "", RetryQueue(c.Queue, step.Suffix), msg.ID, d.Body, headers)
}

// process roda o handler e o registro no inbox numa transação só.
func (c *Consumer) process(ctx context.Context, msg Message, handle Handler) error {
	tx, err := c.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	seen, err := inbox.Seen(ctx, tx, c.Name, msg.ID)
	if err != nil {
		return err
	}
	if seen {
		return nil
	}
	if err := handle(ctx, tx, msg); err != nil {
		return err
	}
	if err := inbox.Mark(ctx, tx, c.Name, msg.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
