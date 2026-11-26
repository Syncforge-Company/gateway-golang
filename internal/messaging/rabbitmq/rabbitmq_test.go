package rabbitmq_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
)

func suffix() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// testTopology declares a throwaway topology with 100ms retry TTLs and removes it at the end.
func testTopology(t *testing.T) (*amqp.Connection, rabbitmq.Topology, string) {
	t.Helper()
	conn, err := amqp.Dial(testdb.AMQPURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	s := suffix()
	q := "test.q." + s
	topo := rabbitmq.Topology{
		Exchange: "test.ex." + s,
		Queues:   map[string][]string{q: {"thing.*"}},
		Retry:    []rabbitmq.RetryStep{{Suffix: "1m", TTL: 100 * time.Millisecond}},
	}
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	if err := topo.Declare(ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := conn.Channel()
		if err != nil {
			return
		}
		for _, name := range []string{q, q + ".retry.1m", q + ".dlq"} {
			_, _ = c.QueueDelete(name, false, false, false)
		}
		_ = c.ExchangeDelete(topo.Exchange, false, false)
	})
	return conn, topo, q
}

func getWithin(t *testing.T, conn *amqp.Connection, queue string, wait time.Duration) (amqp.Delivery, bool) {
	t.Helper()
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		d, ok, err := ch.Get(queue, true)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			return d, true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return amqp.Delivery{}, false
}

func TestTopologyRetryQueueReturnsToMain(t *testing.T) {
	conn, _, q := testTopology(t)
	ch, _ := conn.Channel()
	defer ch.Close()
	err := ch.PublishWithContext(context.Background(), "", q+".retry.1m", false, false, amqp.Publishing{Body: []byte("volta"), MessageId: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	d, ok := getWithin(t, conn, q, 3*time.Second)
	if !ok || string(d.Body) != "volta" {
		t.Fatalf("message did not come back to %s", q)
	}
}

func TestPublisherConfirmsAndRoutes(t *testing.T) {
	conn, topo, q := testTopology(t)
	pub, err := rabbitmq.NewPublisher(conn)
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	err = pub.Publish(context.Background(), topo.Exchange, "thing.created", "msg-1", []byte(`{"a":1}`), map[string]any{"x-attempt": int32(1)})
	if err != nil {
		t.Fatal(err)
	}
	d, ok := getWithin(t, conn, q, 2*time.Second)
	if !ok || d.MessageId != "msg-1" || d.ContentType != "application/json" {
		t.Fatalf("got %+v ok=%v", d, ok)
	}
}
