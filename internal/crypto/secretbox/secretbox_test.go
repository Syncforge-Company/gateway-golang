package secretbox

import (
	"bytes"
	"testing"
)

var key = [32]byte{1, 2, 3}

func TestSealOpenRoundTrip(t *testing.T) {
	sealed, err := Seal(key, []byte("segredo"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("segredo")) {
		t.Fatal("sealed value contains the plain text")
	}
	plain, err := Open(key, sealed)
	if err != nil || string(plain) != "segredo" {
		t.Fatalf("Open = %q, %v", plain, err)
	}
	again, _ := Seal(key, []byte("segredo"))
	if bytes.Equal(sealed, again) {
		t.Error("two seals of the same value should differ (random nonce)")
	}
}

func TestOpenFailsWithWrongKey(t *testing.T) {
	sealed, _ := Seal(key, []byte("segredo"))
	if _, err := Open([32]byte{9}, sealed); err == nil {
		t.Fatal("Open with the wrong key succeeded")
	}
}

func TestOpenFailsWhenTampered(t *testing.T) {
	sealed, _ := Seal(key, []byte("segredo"))
	sealed[len(sealed)-1] ^= 0xff
	if _, err := Open(key, sealed); err == nil {
		t.Fatal("Open of a tampered value succeeded")
	}
	if _, err := Open(key, []byte{1, 2}); err == nil {
		t.Fatal("Open of a too-short value succeeded")
	}
}
