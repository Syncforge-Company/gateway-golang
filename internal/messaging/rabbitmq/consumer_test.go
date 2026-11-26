package rabbitmq_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
)

var fastRetry = []rabbitmq.RetryStep{{Suffix: "1m", TTL: 100 * time.Millisecond}, {Suffix: "5m", TTL: 150 * time.Millisecond}}

type harness struct {
	t      *testing.T
	pool   *pgxpool.Pool
	conn   *amqp.Connection
	topo   rabbitmq.Topology
	queue  string
	alerts atomic.Int32
}

func newHarness(t *testing.T) (*harness, func(maxAttempts int, h rabbitmq.Handler)) {
	t.Helper()
	pool := testdb.Fresh(t)
	conn, err := amqp.Dial(testdb.AMQPURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	s := suffix()
	q := "test.consumer." + s
	hs := &harness{t: t, pool: pool, conn: conn, queue: q, topo: rabbitmq.Topology{Exchange: "test.cex." + s, Queues: map[string][]string{q: {"#"}}, Retry: fastRetry}}
	ch, _ := conn.Channel()
	if err := hs.topo.Declare(ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := conn.Channel()
		if err != nil {
			return
		}
		for _, n := range []string{q, q + ".retry.1m", q + ".retry.5m", q + ".dlq"} {
			_, _ = c.QueueDelete(n, false, false, false)
		}
		_ = c.ExchangeDelete(hs.topo.Exchange, false, false)
	})

	start := func(maxAttempts int, h rabbitmq.Handler) {
		ctx, cancel := context.WithCancel(context.Background())
		c := &rabbitmq.Consumer{Conn: conn, Pool: pool, Queue: q, Name: "test", Prefetch: 5, MaxAttempts: maxAttempts,
			Retry: fastRetry, Alert: func(context.Context, rabbitmq.Message, error) { hs.alerts.Add(1) }}
		done := make(chan struct{})
		go func() { _ = c.Run(ctx, h); close(done) }()
		t.Cleanup(func() { cancel(); <-done })
	}
	return hs, start
}

func (h *harness) publish(id string) {
	h.t.Helper()
	pub, err := rabbitmq.NewPublisher(h.conn)
	if err != nil {
		h.t.Fatal(err)
	}
	defer pub.Close()
	if err := pub.Publish(context.Background(), h.topo.Exchange, "thing.happened", id, []byte(`{}`), nil); err != nil {
		h.t.Fatal(err)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestConsumerSkipsSeenMessage(t *testing.T) {
	h, start := newHarness(t)
	var calls atomic.Int32
	start(5, func(ctx context.Context, tx pgx.Tx, m rabbitmq.Message) error { calls.Add(1); return nil })
	id := "11111111-1111-4111-8111-111111111111"
	h.publish(id)
	waitFor(t, "first delivery", func() bool { return calls.Load() == 1 })
	h.publish(id)
	time.Sleep(400 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Fatalf("handler ran %d times", n)
	}
}

func TestConsumerRetriesThenSucceeds(t *testing.T) {
	h, start := newHarness(t)
	var mu sync.Mutex
	var attempts []int
	start(5, func(ctx context.Context, tx pgx.Tx, m rabbitmq.Message) error {
		mu.Lock()
		defer mu.Unlock()
		attempts = append(attempts, m.Attempt)
		if len(attempts) == 1 {
			return errors.New("falha passageira")
		}
		if m.RoutingKey != "thing.happened" {
			return fmt.Errorf("routing key lost: %q", m.RoutingKey)
		}
		return nil
	})
	h.publish("22222222-2222-4222-8222-222222222222")
	waitFor(t, "second attempt", func() bool { mu.Lock(); defer mu.Unlock(); return len(attempts) == 2 })
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(attempts) != 2 || attempts[0] != 1 || attempts[1] != 2 {
		t.Fatalf("attempts = %v", attempts)
	}
}

func dlqCount(t *testing.T, conn *amqp.Connection, queue string) int {
	ch, _ := conn.Channel()
	defer ch.Close()
	q, err := ch.QueueDeclarePassive(rabbitmq.DLQ(queue), true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	return q.Messages
}

func TestConsumerSendsToDLQAfterMax(t *testing.T) {
	h, start := newHarness(t)
	var calls atomic.Int32
	start(2, func(ctx context.Context, tx pgx.Tx, m rabbitmq.Message) error {
		calls.Add(1)
		return errors.New("sempre falha")
	})
	h.publish("33333333-3333-4333-8333-333333333333")
	// The alert is called right after the message lands in the DLQ: wait for both.
	waitFor(t, "DLQ and alert", func() bool { return dlqCount(t, h.conn, h.queue) == 1 && h.alerts.Load() == 1 })
	if calls.Load() != 2 || h.alerts.Load() != 1 {
		t.Fatalf("calls=%d alerts=%d", calls.Load(), h.alerts.Load())
	}
}

func TestConsumerPermanentGoesStraightToDLQ(t *testing.T) {
	h, start := newHarness(t)
	var calls atomic.Int32
	start(5, func(ctx context.Context, tx pgx.Tx, m rabbitmq.Message) error {
		calls.Add(1)
		return fmt.Errorf("evento inválido: %w", rabbitmq.ErrPermanent)
	})
	h.publish("44444444-4444-4444-8444-444444444444")
	waitFor(t, "DLQ and alert", func() bool { return dlqCount(t, h.conn, h.queue) == 1 && h.alerts.Load() == 1 })
	if calls.Load() != 1 || h.alerts.Load() != 1 {
		t.Fatalf("calls=%d alerts=%d", calls.Load(), h.alerts.Load())
	}
}

func TestHandlerErrorRollsBackItsWrites(t *testing.T) {
	h, start := newHarness(t)
	pool := h.pool
	var calls atomic.Int32
	start(5, func(ctx context.Context, tx pgx.Tx, m rabbitmq.Message) error {
		calls.Add(1)
		if _, err := outbox.Add(ctx, tx, "should.vanish", map[string]int{"n": 1}); err != nil {
			return err
		}
		return fmt.Errorf("falhou depois de gravar: %w", rabbitmq.ErrPermanent)
	})
	h.publish("55555555-5555-4555-8555-555555555555")
	waitFor(t, "DLQ", func() bool { return dlqCount(t, h.conn, h.queue) == 1 })
	var n int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM outbox`).Scan(&n)
	if n != 0 {
		t.Fatalf("outbox rows = %d after rollback", n)
	}
}
