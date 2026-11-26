package unit

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/modules/delivery"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/crypto/hmacsig"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

type fakeApps map[string]entities.Application

func (f fakeApps) ByID(_ context.Context, id string) (entities.Application, error) {
	a, ok := f[id]
	if !ok {
		return entities.Application{}, utils.ErrApplicationNotFound
	}
	return a, nil
}
func (f fakeApps) Secret(_ context.Context, id string) ([]byte, error) {
	return []byte("segredo-" + id), nil
}

func event(appID string) rabbitmq.Message {
	return rabbitmq.Message{ID: "m1", RoutingKey: "invoice.paid", Attempt: 1,
		Body: []byte(`{"event_id":"ev-1","type":"invoice.paid","application_id":"` + appID + `","application":"demo","customer_ref":"1"}`)}
}

func deliverer(url string, active bool) *delivery.Deliverer {
	return &delivery.Deliverer{
		Apps:  fakeApps{"id-a": {ID: "id-a", Slug: "demo", EventsURL: url, Active: active}},
		HTTP:  &http.Client{Timeout: 2 * time.Second},
		Clock: clock.Real{},
	}
}

func receiver(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestDeliverer2xxOK(t *testing.T) {
	srv, calls := receiver(t, 204)
	if err := deliverer(srv.URL, true).Deliver(context.Background(), event("id-a")); err != nil || calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

func TestDeliverer4xxPermanent(t *testing.T) {
	srv, _ := receiver(t, 422)
	if err := deliverer(srv.URL, true).Deliver(context.Background(), event("id-a")); !errors.Is(err, rabbitmq.ErrPermanent) {
		t.Fatalf("err = %v", err)
	}
	for _, s := range []int{408, 429} {
		srv, _ := receiver(t, s)
		if err := deliverer(srv.URL, true).Deliver(context.Background(), event("id-a")); err == nil || errors.Is(err, rabbitmq.ErrPermanent) {
			t.Fatalf("%d: err = %v, want retryable", s, err)
		}
	}
}

func TestDeliverer5xxRetries(t *testing.T) {
	srv, _ := receiver(t, 503)
	err := deliverer(srv.URL, true).Deliver(context.Background(), event("id-a"))
	if err == nil || errors.Is(err, rabbitmq.ErrPermanent) {
		t.Fatalf("err = %v", err)
	}
}

func TestDelivererSignsWithAppSecret(t *testing.T) {
	var verified atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ok := hmacsig.Verify([]byte("segredo-id-a"), r.Header.Get("X-Signature"), body, time.Now(), 5*time.Minute) == nil
		verified.Store(ok && r.Header.Get("X-App") == "demo" && r.Header.Get("X-Event-Id") == "ev-1" && r.Header.Get("Content-Type") == "application/json")
		w.WriteHeader(200)
	}))
	defer srv.Close()
	if err := deliverer(srv.URL, true).Deliver(context.Background(), event("id-a")); err != nil || !verified.Load() {
		t.Fatalf("err=%v verified=%v", err, verified.Load())
	}
}

func TestDelivererSkipsInactiveApp(t *testing.T) {
	srv, calls := receiver(t, 200)
	if err := deliverer(srv.URL, false).Deliver(context.Background(), event("id-a")); err != nil || calls.Load() != 0 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

func TestDelivererBadEventIsPermanent(t *testing.T) {
	d := deliverer("http://127.0.0.1:1", true)
	if err := d.Deliver(context.Background(), rabbitmq.Message{Body: []byte("{")}); !errors.Is(err, rabbitmq.ErrPermanent) {
		t.Fatalf("broken JSON: %v", err)
	}
	if err := d.Deliver(context.Background(), event("unknown")); !errors.Is(err, rabbitmq.ErrPermanent) {
		t.Fatalf("unknown app: %v", err)
	}
}
