package unit

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/modules/notification"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

type fakeApps map[string]entities.Application

func (f fakeApps) ByID(_ context.Context, id string) (entities.Application, error) { return f[id], nil }

type fakeCustomers struct{}

func (fakeCustomers) CustomerFor(_ context.Context, _ pgx.Tx, appID, ref string) (entities.Customer, error) {
	return entities.Customer{Ref: ref, Name: "Cliente " + ref, Email: ref + "@" + appID + ".example"}, nil
}

var appsByID = fakeApps{
	"id-a": {ID: "id-a", Slug: "app-a", Name: "Aplicação A", SenderName: "Equipe da A", ReplyTo: "ajuda@a.example", PanelURL: "https://a.example/painel"},
	"id-b": {ID: "id-b", Slug: "app-b", Name: "Aplicação B", SenderName: "Equipe da B", ReplyTo: "ajuda@b.example", PanelURL: "https://b.example"},
}

func newNotifier() (*notification.Notifier, *notification.MemorySender) {
	mem := &notification.MemorySender{}
	return &notification.Notifier{Apps: appsByID, Customers: fakeCustomers{}, Sender: mem}, mem
}

func msg(t *testing.T, appID, typ string, inv *event.InvoiceSnapshot, autopay *event.AutopaySnapshot) rabbitmq.Message {
	t.Helper()
	end := time.Date(2027, 4, 15, 0, 0, 0, 0, utils.Manaus)
	ev := event.Event{EventID: "ev", Type: typ, OccurredAt: time.Date(2027, 4, 12, 15, 0, 0, 0, time.UTC), ApplicationID: appID,
		Application: appsByID[appID].Slug, CustomerRef: "1", Version: 3,
		Subscription: event.SubscriptionSnapshot{Status: "active", Plan: "plus", Period: "monthly", PriceCents: 6000, CurrentPeriodEnd: &end, TrialEndsAt: &end, PayMethod: "automatic", Autopay: autopay},
		Invoice:      inv}
	body, _ := json.Marshal(ev)
	return rabbitmq.Message{ID: "m", RoutingKey: typ, Body: body, Attempt: 1}
}

func invoice(method string) *event.InvoiceSnapshot {
	return &event.InvoiceSnapshot{ID: "inv", AmountCents: 6000, DueDate: time.Date(2027, 4, 15, 0, 0, 0, 0, utils.Manaus), Method: method,
		Status: "open", PixCopyPaste: "PIX-COPIA-E-COLA", BoletoLine: "00190.00009 LINHA", BoletoURL: "https://banco.example/boleto"}
}

func TestEmailUsesAppBrand(t *testing.T) {
	n, mem := newNotifier()
	for _, id := range []string{"id-a", "id-b"} {
		if err := n.HandleEvent(context.Background(), nil, msg(t, id, "invoice.paid", invoice("pix"), nil)); err != nil {
			t.Fatal(err)
		}
	}
	if len(mem.Sent) != 2 {
		t.Fatalf("sent %d", len(mem.Sent))
	}
	a, b := mem.Sent[0], mem.Sent[1]
	if a.FromName != "Equipe da A" || a.ReplyTo != "ajuda@a.example" || !strings.Contains(a.Subject, "Aplicação A") || a.To != "1@id-a.example" {
		t.Errorf("A email = %+v", a)
	}
	if b.FromName != "Equipe da B" || b.ReplyTo != "ajuda@b.example" || !strings.Contains(b.HTML, "Aplicação B") || strings.Contains(b.HTML, "Aplicação A") {
		t.Errorf("B email = %+v", b)
	}
	if !strings.Contains(a.HTML, "R$ 60,00") {
		t.Errorf("amount missing: %s", a.HTML)
	}
}

func TestEmailForInvoiceCreatedHasPixAndBoleto(t *testing.T) {
	n, mem := newNotifier()
	_ = n.HandleEvent(context.Background(), nil, msg(t, "id-a", "invoice.created", invoice("boleto"), nil))
	html := mem.Sent[0].HTML
	for _, want := range []string{"PIX-COPIA-E-COLA", "00190.00009 LINHA", "https://banco.example/boleto", "15/04/2027", "https://a.example/painel"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
	mem.Sent = nil
	auto := invoice("automatic")
	auto.PixCopyPaste, auto.BoletoLine, auto.BoletoURL = "", "", ""
	_ = n.HandleEvent(context.Background(), nil, msg(t, "id-a", "invoice.created", auto, nil))
	if html := mem.Sent[0].HTML; !strings.Contains(html, "Pix Automático") || strings.Contains(html, "copia e cola") {
		t.Errorf("automatic invoice email:\n%s", html)
	}
}

func TestEmailPaymentFailedShowsNextRetry(t *testing.T) {
	n, mem := newNotifier()
	inv := invoice("automatic")
	next := time.Date(2027, 4, 16, 0, 0, 0, 0, utils.Manaus)
	inv.NextRetryDate = &next
	_ = n.HandleEvent(context.Background(), nil, msg(t, "id-a", "invoice.payment_failed", inv, nil))
	if !strings.Contains(mem.Sent[0].HTML, "16/04/2027") {
		t.Errorf("next retry missing:\n%s", mem.Sent[0].HTML)
	}
	inv.NextRetryDate = nil
	_ = n.HandleEvent(context.Background(), nil, msg(t, "id-a", "invoice.payment_failed", inv, nil))
	if !strings.Contains(mem.Sent[1].HTML, "não haverá nova tentativa") {
		t.Errorf("no-retry text missing:\n%s", mem.Sent[1].HTML)
	}
}

func TestEmailPendingAuthorizationOnlyWhenPending(t *testing.T) {
	n, mem := newNotifier()
	_ = n.HandleEvent(context.Background(), nil, msg(t, "id-a", "subscription.plan_changed", nil, &event.AutopaySnapshot{Status: "pending"}))
	_ = n.HandleEvent(context.Background(), nil, msg(t, "id-a", "subscription.plan_changed", nil, &event.AutopaySnapshot{Status: "authorized"}))
	_ = n.HandleEvent(context.Background(), nil, msg(t, "id-a", "subscription.plan_changed", nil, nil))
	if len(mem.Sent) != 1 || !strings.Contains(mem.Sent[0].HTML, "autoriz") {
		t.Fatalf("sent = %+v", mem.Sent)
	}
}

func TestEventsWithoutEmailSendNothing(t *testing.T) {
	n, mem := newNotifier()
	for _, typ := range []string{"subscription.renewed", "subscription.autopay_authorized", "subscription.trial_started"} {
		if err := n.HandleEvent(context.Background(), nil, msg(t, "id-a", typ, nil, nil)); err != nil {
			t.Fatal(err)
		}
	}
	if len(mem.Sent) != 0 {
		t.Fatalf("sent %d", len(mem.Sent))
	}
}

func TestEveryEmailEventRenders(t *testing.T) {
	n, mem := newNotifier()
	types := []string{"subscription.trial_ending", "invoice.created", "invoice.due_soon", "invoice.paid", "invoice.payment_failed",
		"subscription.past_due", "subscription.canceled", "subscription.reactivated", "subscription.autopay_revoked"}
	for _, typ := range types {
		if err := n.HandleEvent(context.Background(), nil, msg(t, "id-a", typ, invoice("pix"), nil)); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	if len(mem.Sent) != len(types) {
		t.Fatalf("sent %d of %d", len(mem.Sent), len(types))
	}
	for i, e := range mem.Sent {
		if e.Subject == "" || !strings.Contains(e.HTML, "Cliente 1") {
			t.Errorf("%s: %+v", types[i], e)
		}
	}
}
