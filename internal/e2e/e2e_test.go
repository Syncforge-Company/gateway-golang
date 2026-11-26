// O pacote e2e roda o gateway inteiro num processo só: Postgres, RabbitMQ, o relay,
// os consumidores do worker, o banco simulado e duas aplicações recebendo eventos.
package e2e

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/crypto/hmacsig"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/delivery"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/notification"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var ctx = context.Background()

// receiver é o endereço de eventos de uma aplicação, que só aceita a própria assinatura.
type receiver struct {
	mu     sync.Mutex
	secret []byte
	events []event.Event
	bad    int
	srv    *httptest.Server
}

func newReceiver(t *testing.T) *receiver {
	r := &receiver{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		defer r.mu.Unlock()
		if hmacsig.Verify(r.secret, req.Header.Get("X-Signature"), body, time.Now(), 5*time.Minute) != nil {
			r.bad++
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var ev event.Event
		_ = json.Unmarshal(body, &ev)
		r.events = append(r.events, ev)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *receiver) types() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.events {
		out = append(out, e.Type)
	}
	return out
}

func (r *receiver) has(types ...string) bool {
	got := r.types()
	for _, t := range types {
		if !slices.Contains(got, t) {
			return false
		}
	}
	return true
}

type gateway struct {
	t      *testing.T
	pool   *pgxpool.Pool
	gw     *app.App
	sim    *simulated.Bank
	clk    *clock.Manual
	mail   *notification.MemorySender
	a, b   entities.Application
	ra, rb *receiver
}

func suffix() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func start(t *testing.T, now time.Time) *gateway {
	t.Helper()
	pool := testdb.Fresh(t)
	conn, err := amqp.Dial(testdb.AMQPURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	prefix := "e2e." + suffix() + "."
	topo := rabbitmq.PrefixedTopology(prefix, nil)
	ch, _ := conn.Channel()
	if err := topo.Declare(ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := conn.Channel()
		if err != nil {
			return
		}
		for q := range topo.Queues {
			for _, n := range []string{q, rabbitmq.DLQ(q), rabbitmq.RetryQueue(q, "1m"), rabbitmq.RetryQueue(q, "5m"), rabbitmq.RetryQueue(q, "30m"), rabbitmq.RetryQueue(q, "2h")} {
				_, _ = c.QueueDelete(n, false, false, false)
			}
		}
		_ = c.ExchangeDelete(topo.Exchange, false, false)
	})

	g := &gateway{t: t, pool: pool, clk: clock.NewManual(now), mail: &notification.MemorySender{}}
	g.ra, g.rb = newReceiver(t), newReceiver(t)
	// Os avisos do banco simulado chegam à fila do mesmo jeito que um webhook de verdade.
	g.sim = simulated.New(g.clk, func(n simulated.Notice) {
		key, field := "charge.verify", "charge_id"
		if n.Kind == "recurrence" {
			key, field = "recurrence.verify", "recurrence_id"
		}
		_ = database.WithTx(context.Background(), pool, func(tx pgx.Tx) error {
			_, err := outbox.Add(context.Background(), tx, key, map[string]string{field: n.ID})
			return err
		})
	})
	g.gw = app.New(app.Deps{Pool: pool, Bank: g.sim, Clock: g.clk, MasterKey: [32]byte{9}, Env: "prod",
		Defaults: utils.Policy{TrialDays: 14, InvoiceLeadDays: 5, GraceDays: 3, DueReminderDays: 3, TrialReminderDays: []int{3, 1}}})
	reg := g.gw.Applications
	mk := func(slug string, r *receiver) entities.Application {
		a, secret, err := reg.Create(ctx, entities.NewApplication{Slug: slug, Name: "Aplicação " + strings.ToUpper(slug[len(slug)-1:]),
			EventsURL: strings.Replace(r.srv.URL, "http://", "https://", 1), SenderName: "Equipe " + slug, ReplyTo: "c@" + slug + ".example",
			PanelURL: "https://" + slug + ".example", InvoiceDescription: "Licença"})
		if err != nil {
			t.Fatal(err)
		}
		r.secret = []byte(secret)
		// O receptor do teste fala http simples: aponta o endereço https cadastrado para ele.
		if _, err := pool.Exec(ctx, `UPDATE applications SET events_url = $2 WHERE id = $1`, a.ID, r.srv.URL); err != nil {
			t.Fatal(err)
		}
		a.EventsURL = r.srv.URL
		return a
	}
	g.a, g.b = mk("app-a", g.ra), mk("app-b", g.rb)

	pub, err := rabbitmq.NewPublisher(conn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close() })
	runCtx, cancel := context.WithCancel(context.Background())
	relay := &outbox.Relay{Pool: pool, Publisher: pub, Exchange: topo.Exchange, Interval: 50 * time.Millisecond}
	w := &app.Worker{App: g.gw, Conn: conn, Prefix: prefix,
		Deliverer: &delivery.Deliverer{Apps: reg, HTTP: &http.Client{Timeout: 5 * time.Second}, Clock: clock.Real{}},
		Notifier:  &notification.Notifier{Apps: reg, Customers: subscription.Repository{}, Sender: g.mail}}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _ = relay.Run(runCtx) }()
	go func() { defer wg.Done(); _ = w.Run(runCtx) }()
	t.Cleanup(func() { cancel(); wg.Wait() })
	return g
}

func (g *gateway) waitFor(what string, cond func() bool) {
	g.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	g.t.Fatalf("timeout waiting for %s (A got %v, B got %v)", what, g.ra.types(), g.rb.types())
}

func (g *gateway) job(name string) {
	g.t.Helper()
	err := database.WithTx(ctx, g.pool, func(tx pgx.Tx) error {
		_, err := outbox.Add(ctx, tx, "job."+name, map[string]string{"name": name})
		return err
	})
	if err != nil {
		g.t.Fatal(err)
	}
}

func customer(ref string) entities.Customer {
	return entities.Customer{Ref: ref, Name: "Cliente " + ref, Document: "doc-" + ref, Email: ref + "@cliente.example"}
}

func TestTwoAppsNeverCrossEvents(t *testing.T) {
	g := start(t, time.Now())
	for _, a := range []entities.Application{g.a, g.b} {
		if _, err := g.gw.Subscriptions.StartTrial(ctx, a, subscription.StartTrialInput{Customer: customer("1"), Plan: "plus"}); err != nil {
			t.Fatal(err)
		}
	}
	inv, _, err := g.gw.Subscriptions.Subscribe(ctx, g.a, subscription.SubscribeInput{Customer: customer("1"), Plan: "plus", Period: utils.PeriodMonthly, Price: 6000, Method: entities.MethodPix})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.sim.Pay(inv.BankChargeID, g.clk.Now()); err != nil {
		t.Fatal(err)
	}
	g.waitFor("A's events", func() bool {
		return g.ra.has("subscription.trial_started", "invoice.created", "invoice.paid", "subscription.activated")
	})
	g.waitFor("B's trial", func() bool { return g.rb.has("subscription.trial_started") })
	time.Sleep(300 * time.Millisecond) // qualquer coisa entregue no lugar errado já teria chegado

	if got := g.rb.types(); len(got) != 1 {
		t.Fatalf("B received %v", got)
	}
	if g.ra.bad != 0 || g.rb.bad != 0 {
		t.Fatalf("bad signatures: A %d, B %d", g.ra.bad, g.rb.bad)
	}
	for _, ev := range g.ra.events {
		if ev.Application != "app-a" {
			t.Fatalf("A received an event of %s", ev.Application)
		}
	}
	va, _ := g.gw.Subscriptions.GetSubscription(ctx, g.a, "1")
	vb, _ := g.gw.Subscriptions.GetSubscription(ctx, g.b, "1")
	if va.Subscription.Status != entities.StatusActive || vb.Subscription.Status != entities.StatusTrialing {
		t.Fatalf("A %s, B %s", va.Subscription.Status, vb.Subscription.Status)
	}
	g.waitFor("payment e-mail", func() bool {
		for _, e := range g.mail.All() {
			if strings.HasPrefix(e.Subject, "Pagamento confirmado") && strings.Contains(e.Subject, "Aplicação A") {
				return true
			}
		}
		return false
	})
}

func at(m time.Month, d int) time.Time { return time.Date(2027, m, d, 12, 0, 0, 0, utils.Manaus) }

func TestAutomaticPixFullCycle(t *testing.T) {
	g := start(t, at(3, 1))
	if _, err := g.gw.Subscriptions.StartTrial(ctx, g.a, subscription.StartTrialInput{Customer: customer("1"), Plan: "plus"}); err != nil {
		t.Fatal(err)
	}
	g.clk.Set(at(3, 5))
	auth, err := g.gw.Autopay.SubscribeAutomatic(ctx, g.a, autopay.SubscribeInput{Customer: customer("1"), Plan: "plus", Period: utils.PeriodMonthly, Price: 6000})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.sim.Authorize(auth.Recurrence.BankRecurrenceID); err != nil {
		t.Fatal(err)
	}
	g.waitFor("authorization", func() bool { return g.ra.has("subscription.autopay_authorized", "subscription.activated") })

	g.clk.Set(at(3, 10))
	g.job("generate_invoices")
	g.waitFor("automatic invoice", func() bool { return g.ra.has("invoice.created") })
	v, _ := g.gw.Subscriptions.GetSubscription(ctx, g.a, "1")
	inv := v.Invoices[0]

	g.clk.Set(at(3, 15))
	if err := g.sim.FailInsufficientFunds(inv.BankChargeID); err != nil {
		t.Fatal(err)
	}
	g.waitFor("failure", func() bool { return g.ra.has("invoice.payment_failed", "subscription.past_due") })

	g.clk.Set(at(3, 16))
	g.job("retry_charges")
	g.waitFor("retry requested", func() bool {
		v, _ := g.gw.Subscriptions.GetSubscription(ctx, g.a, "1")
		return v.Invoices[0].Retries == 1
	})
	if err := g.sim.Pay(inv.BankChargeID, at(3, 16)); err != nil {
		t.Fatal(err)
	}
	g.waitFor("renewal", func() bool { return g.ra.has("invoice.paid", "subscription.renewed") })

	v, _ = g.gw.Subscriptions.GetSubscription(ctx, g.a, "1")
	end := time.Date(2027, 4, 15, 0, 0, 0, 0, utils.Manaus)
	if v.Subscription.Status != entities.StatusActive || !v.Subscription.CurrentPeriodEnd.Equal(end) {
		t.Fatalf("sub = %+v", v.Subscription)
	}
	g.waitFor("failure e-mail", func() bool {
		for _, e := range g.mail.All() {
			if strings.Contains(e.HTML, "16/03/2027") {
				return true
			}
		}
		return false
	})
	if len(g.rb.types()) != 0 {
		t.Fatalf("B received %v", g.rb.types())
	}
}
