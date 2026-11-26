package unit

import (
	"strings"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/crypto/hmacsig"
)

var (
	secret = []byte("segredo-da-aplicacao")
	now    = time.Unix(1_800_000_000, 0)
)

func TestSignVerifyRoundTrip(t *testing.T) {
	body := []byte(`{"plan":"plus"}`)
	header := hmacsig.Sign(secret, now, body)
	if !strings.HasPrefix(header, "t=1800000000,v1=") {
		t.Fatalf("header = %q", header)
	}
	if err := hmacsig.Verify(secret, header, body, now.Add(time.Minute), 5*time.Minute); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyRejectsOldTimestamp(t *testing.T) {
	body := []byte(`{}`)
	header := hmacsig.Sign(secret, now, body)
	if err := hmacsig.Verify(secret, header, body, now.Add(6*time.Minute), 5*time.Minute); err == nil {
		t.Fatal("accepted a 6-minute-old signature")
	}
	if err := hmacsig.Verify(secret, hmacsig.Sign(secret, now.Add(6*time.Minute), body), body, now, 5*time.Minute); err == nil {
		t.Fatal("accepted a signature from the future")
	}
}

func TestVerifyRejectsTamperedBody(t *testing.T) {
	header := hmacsig.Sign(secret, now, []byte(`{"price_cents":6000}`))
	if err := hmacsig.Verify(secret, header, []byte(`{"price_cents":1}`), now, 5*time.Minute); err == nil {
		t.Fatal("accepted a changed body")
	}
	if err := hmacsig.Verify([]byte("outro"), header, []byte(`{"price_cents":6000}`), now, 5*time.Minute); err == nil {
		t.Fatal("accepted another secret")
	}
	for _, bad := range []string{"", "t=abc,v1=00", "v1=00", "t=1800000000"} {
		if err := hmacsig.Verify(secret, bad, nil, now, 5*time.Minute); err == nil {
			t.Errorf("accepted malformed header %q", bad)
		}
	}
}
