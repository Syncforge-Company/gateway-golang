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

// ErrPermanent marks an error that no retry will fix (wrap it: fmt.Errorf("...: %w",
// ErrPermanent)). The message goes straight to the DLQ.
var ErrPermanent = errors.New("erro permanente")

// Headers the consumer uses to carry a message across the waiting queues.
const (
	headerAttempt    = "x-attempt"     // 1 on the first delivery
	headerRoutingKey = "x-routing-key" // the original key (a waiting queue sends it back with the queue's name)
	headerError      = "x-error"       // why it ended in the DLQ
)

// Message is one delivery as the handler sees it.
type Message struct {
	ID         string
	RoutingKey string
	Body       []byte
	Attempt    int
}

// Handler processes one message inside a transaction opened by the consumer: its
// writes and the inbox record commit together, or not at all.
type Handler func(ctx context.Context, tx pgx.Tx, msg Message) error

// Consumer reads one queue at least once and makes the effect happen once.
type Consumer struct {
	Conn        *amqp.Connection
	Pool        *pgxpool.Pool
	Queue       string
	Name        string // the inbox's consumer name
	Prefetch    int    // 10 when zero
	MaxAttempts int    // 5 when zero
	Retry       []RetryStep
	Alert       func(ctx context.Context, msg Message, err error)
	Logger      *slog.Logger
}

// Run consumes until ctx is canceled. The message in progress is finished before it
// returns (graceful shutdown).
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
			// The delivery is finished even if ctx is canceled meanwhile.
			if err := c.handle(context.WithoutCancel(ctx), pub, d, handle); err != nil {
				_ = d.Nack(false, true) // could not even reroute it: back to the queue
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

// handle returns an error only when the message could not be processed nor rerouted.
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

// process runs the handler and the inbox record in one transaction.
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
