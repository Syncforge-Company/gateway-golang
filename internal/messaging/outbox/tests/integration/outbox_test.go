package integration

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
)

var ctx = context.Background()

func add(t *testing.T, pool interface {
	Begin(context.Context) (pgx.Tx, error)
}, key string) string {
	t.Helper()
	var id string
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id, err = outbox.Add(ctx, tx, key, map[string]string{"hello": "world"})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAddWritesUnpublishedRow(t *testing.T) {
	pool := testdb.Fresh(t)
	id := add(t, pool, "invoice.paid")
	var key string
	var published *time.Time
	var payload map[string]string
	err := pool.QueryRow(ctx, `SELECT routing_key, published_at, payload FROM outbox WHERE id = $1`, id).Scan(&key, &published, &payload)
	if err != nil || key != "invoice.paid" || published != nil || payload["hello"] != "world" {
		t.Fatalf("row: %s %v %v %v", key, published, payload, err)
	}
}

func setup(t *testing.T) (*amqp.Connection, string, string) {
	t.Helper()
	conn, err := amqp.Dial(testdb.AMQPURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ch, _ := conn.Channel()
	ex := "test.outbox." + time.Now().Format("150405.000000")
	q := ex + ".q"
	topo := rabbitmq.Topology{Exchange: ex, Queues: map[string][]string{q: {"#"}}, Retry: []rabbitmq.RetryStep{{Suffix: "1m", TTL: time.Minute}}}
	if err := topo.Declare(ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, _ := conn.Channel()
		for _, n := range []string{q, q + ".retry.1m", q + ".dlq"} {
			_, _ = c.QueueDelete(n, false, false, false)
		}
		_ = c.ExchangeDelete(ex, false, false)
	})
	return conn, ex, q
}

func TestRelayPublishesAndMarks(t *testing.T) {
	pool := testdb.Fresh(t)
	conn, ex, q := setup(t)
	id := add(t, pool, "invoice.paid")

	pub, err := rabbitmq.NewPublisher(conn)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	relay := outbox.Relay{Pool: pool, Publisher: pub, Exchange: ex, Batch: 50}
	n, err := relay.PublishBatch(ctx)
	if err != nil || n != 1 {
		t.Fatalf("PublishBatch = %d, %v", n, err)
	}

	ch, _ := conn.Channel()
	var d amqp.Delivery
	var ok bool
	for i := 0; i < 100 && !ok; i++ {
		d, ok, _ = ch.Get(q, true)
		time.Sleep(10 * time.Millisecond)
	}
	if !ok || d.MessageId != id || d.RoutingKey != "invoice.paid" {
		t.Fatalf("delivery %+v ok=%v", d, ok)
	}
	var published *time.Time
	_ = pool.QueryRow(ctx, `SELECT published_at FROM outbox WHERE id = $1`, id).Scan(&published)
	if published == nil {
		t.Fatal("row not marked as published")
	}
	if n, _ := relay.PublishBatch(ctx); n != 0 {
		t.Fatalf("second batch published %d again", n)
	}
}

func TestRelayLeavesRowWhenBrokerDown(t *testing.T) {
	pool := testdb.Fresh(t)
	conn, ex, _ := setup(t)
	id := add(t, pool, "invoice.paid")

	pub, err := rabbitmq.NewPublisher(conn)
	if err != nil {
		t.Fatal(err)
	}
	_ = pub.Close()
	relay := outbox.Relay{Pool: pool, Publisher: pub, Exchange: ex, Batch: 50}
	if _, err := relay.PublishBatch(ctx); err == nil {
		t.Fatal("PublishBatch succeeded with a closed publisher")
	}
	var published *time.Time
	_ = pool.QueryRow(ctx, `SELECT published_at FROM outbox WHERE id = $1`, id).Scan(&published)
	if published != nil {
		t.Fatal("row marked as published although the broker never confirmed")
	}
}

// O relay marca o batimento a cada volta do laço que deu certo: é o que o healthcheck
// do container confere.
func TestRelayBeatsWhileRunning(t *testing.T) {
	pool := testdb.Fresh(t)
	var beats atomic.Int32
	r := &outbox.Relay{Pool: pool, Interval: 20 * time.Millisecond, Heartbeat: func() { beats.Add(1) }}
	run, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_ = r.Run(run)
	if beats.Load() < 2 {
		t.Fatalf("batimentos = %d", beats.Load())
	}
}
