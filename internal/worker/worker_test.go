package worker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
	"github.com/Syncforge-Company/gateway-golang/internal/webhooks"
)

type fakeJobs struct{ ran []string }

func (f *fakeJobs) job(name string) func(context.Context) error {
	return func(context.Context) error { f.ran = append(f.ran, name); return nil }
}

func (f *fakeJobs) table() map[string]func(context.Context) error {
	t := map[string]func(context.Context) error{}
	for _, n := range JobNames {
		t[n] = f.job(n)
	}
	return t
}

func TestUnknownJobIsPermanent(t *testing.T) {
	f := &fakeJobs{}
	h := BillingHandler(f.table())
	err := h(context.Background(), nil, rabbitmq.Message{RoutingKey: "job.voar"})
	if !errors.Is(err, rabbitmq.ErrPermanent) {
		t.Fatalf("err = %v", err)
	}
	if err := h(context.Background(), nil, rabbitmq.Message{RoutingKey: "job.retry_charges"}); err != nil || len(f.ran) != 1 || f.ran[0] != "retry_charges" {
		t.Fatalf("err=%v ran=%v", err, f.ran)
	}
}

func TestJobTableCoversEveryJob(t *testing.T) {
	table := JobsOf(&app.Service{})
	for _, n := range JobNames {
		if table[n] == nil {
			t.Errorf("job %s has no use case", n)
		}
	}
}

type fakeVerifier struct{ charges, recs []string }

func (f *fakeVerifier) VerifyCharge(_ context.Context, id string) error {
	f.charges = append(f.charges, id)
	if id == "unknown" {
		return app.ErrUnknownCharge
	}
	return nil
}
func (f *fakeVerifier) VerifyRecurrence(_ context.Context, id string) error {
	f.recs = append(f.recs, id)
	return nil
}

func TestChargesQueueRoutesRecurrenceVerify(t *testing.T) {
	f := &fakeVerifier{}
	h := ChargeHandler(f)
	_ = h(context.Background(), nil, rabbitmq.Message{RoutingKey: "charge.verify", Body: []byte(`{"charge_id":"c1"}`)})
	_ = h(context.Background(), nil, rabbitmq.Message{RoutingKey: "recurrence.verify", Body: []byte(`{"recurrence_id":"r1"}`)})
	if len(f.charges) != 1 || f.charges[0] != "c1" || len(f.recs) != 1 || f.recs[0] != "r1" {
		t.Fatalf("charges=%v recs=%v", f.charges, f.recs)
	}
	if err := h(context.Background(), nil, rabbitmq.Message{RoutingKey: "charge.verify", Body: []byte(`{"charge_id":"unknown"}`)}); !errors.Is(err, rabbitmq.ErrPermanent) {
		t.Fatalf("unknown charge err = %v", err)
	}
	if err := h(context.Background(), nil, rabbitmq.Message{RoutingKey: "charge.verify", Body: []byte(`{`)}); !errors.Is(err, rabbitmq.ErrPermanent) {
		t.Fatalf("broken body err = %v", err)
	}
}

type twoApps map[string]entities.Application

func (a twoApps) ByID(_ context.Context, id string) (entities.Application, error) { return a[id], nil }
func (a twoApps) Secret(context.Context, string) ([]byte, error)                  { return []byte("s"), nil }

// One application answering 503 must not delay another: its event goes to the waiting
// queue and the main queue keeps flowing.
func TestOneAppDownDoesNotBlockOthers(t *testing.T) {
	pool := testdb.Fresh(t)
	conn, err := amqp.Dial(testdb.AMQPURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer down.Close()
	var bGot atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { bGot.Add(1); w.WriteHeader(200) }))
	defer up.Close()

	q := "test.webhooks." + time.Now().Format("150405.000000")
	topo := rabbitmq.Topology{Exchange: q + ".ex", Queues: map[string][]string{q: {"#"}}, Retry: []rabbitmq.RetryStep{{Suffix: "1m", TTL: time.Minute}}}
	ch, _ := conn.Channel()
	if err := topo.Declare(ch); err != nil {
		t.Fatal(err)
	}
	defer func() {
		c, _ := conn.Channel()
		for _, n := range []string{q, q + ".retry.1m", q + ".dlq"} {
			_, _ = c.QueueDelete(n, false, false, false)
		}
		_ = c.ExchangeDelete(topo.Exchange, false, false)
	}()

	d := &webhooks.Deliverer{Apps: twoApps{
		"id-a": {ID: "id-a", Slug: "app-a", EventsURL: down.URL, Active: true},
		"id-b": {ID: "id-b", Slug: "app-b", EventsURL: up.URL, Active: true},
	}, HTTP: &http.Client{Timeout: 2 * time.Second}, Clock: clock.Real{}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &rabbitmq.Consumer{Conn: conn, Pool: pool, Queue: q, Name: "webhooks", Retry: topo.Retry}
	go func() {
		_ = c.Run(ctx, func(ctx context.Context, _ pgx.Tx, m rabbitmq.Message) error { return d.Deliver(ctx, m) })
	}()

	pub, _ := rabbitmq.NewPublisher(conn)
	defer pub.Close()
	_ = pub.Publish(context.Background(), topo.Exchange, "invoice.paid", "aaaaaaaa-0000-4000-8000-000000000001", []byte(`{"event_id":"e1","application_id":"id-a"}`), nil)
	_ = pub.Publish(context.Background(), topo.Exchange, "invoice.paid", "bbbbbbbb-0000-4000-8000-000000000002", []byte(`{"event_id":"e2","application_id":"id-b"}`), nil)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && bGot.Load() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if bGot.Load() != 1 {
		t.Fatal("B did not receive its event")
	}
	var waiting int
	for time.Now().Before(deadline) {
		qi, _ := ch.QueueDeclarePassive(q+".retry.1m", true, false, false, false, nil)
		if waiting = qi.Messages; waiting == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if waiting != 1 {
		t.Fatalf("A's event is not in the waiting queue (%d)", waiting)
	}
}
