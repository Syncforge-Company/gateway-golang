package hmacsig

import (
	"strings"
	"testing"
	"time"
)

var (
	secret = []byte("segredo-da-aplicacao")
	now    = time.Unix(1_800_000_000, 0)
)

func TestSignVerifyRoundTrip(t *testing.T) {
	body := []byte(`{"plan":"plus"}`)
	header := Sign(secret, now, body)
	if !strings.HasPrefix(header, "t=1800000000,v1=") {
		t.Fatalf("header = %q", header)
	}
	if err := Verify(secret, header, body, now.Add(time.Minute), 5*time.Minute); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyRejectsOldTimestamp(t *testing.T) {
	body := []byte(`{}`)
	header := Sign(secret, now, body)
	if err := Verify(secret, header, body, now.Add(6*time.Minute), 5*time.Minute); err == nil {
		t.Fatal("accepted a 6-minute-old signature")
	}
	if err := Verify(secret, Sign(secret, now.Add(6*time.Minute), body), body, now, 5*time.Minute); err == nil {
		t.Fatal("accepted a signature from the future")
	}
}

func TestVerifyRejectsTamperedBody(t *testing.T) {
	header := Sign(secret, now, []byte(`{"price_cents":6000}`))
	if err := Verify(secret, header, []byte(`{"price_cents":1}`), now, 5*time.Minute); err == nil {
		t.Fatal("accepted a changed body")
	}
	if err := Verify([]byte("outro"), header, []byte(`{"price_cents":6000}`), now, 5*time.Minute); err == nil {
		t.Fatal("accepted another secret")
	}
	for _, bad := range []string{"", "t=abc,v1=00", "v1=00", "t=1800000000"} {
		if err := Verify(secret, bad, nil, now, 5*time.Minute); err == nil {
			t.Errorf("accepted malformed header %q", bad)
		}
	}
}
