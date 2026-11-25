// Package hmacsig signs and verifies the calls between the gateway and the
// applications, in both directions: X-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret,
// "<t>.<body>")>. The timestamp inside the signature stops a captured request from
// being replayed after the window.
package hmacsig

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// ErrInvalid is any signature problem. The reason is not told to the caller.
var ErrInvalid = errors.New("assinatura inválida")

func mac(secret []byte, ts int64, body []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(strconv.FormatInt(ts, 10)))
	m.Write([]byte("."))
	m.Write(body)
	return m.Sum(nil)
}

// Sign returns the X-Signature header value for body at time t.
func Sign(secret []byte, t time.Time, body []byte) string {
	ts := t.Unix()
	return "t=" + strconv.FormatInt(ts, 10) + ",v1=" + hex.EncodeToString(mac(secret, ts, body))
}

// Verify checks the header against body, accepting timestamps within window of now
// (both ways). The comparison is constant-time.
func Verify(secret []byte, header string, body []byte, now time.Time, window time.Duration) error {
	var ts int64
	var sig []byte
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return ErrInvalid
		}
		switch k {
		case "t":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return ErrInvalid
			}
			ts = n
		case "v1":
			b, err := hex.DecodeString(v)
			if err != nil {
				return ErrInvalid
			}
			sig = b
		}
	}
	if ts == 0 || sig == nil {
		return ErrInvalid
	}
	age := now.Sub(time.Unix(ts, 0))
	if age > window || age < -window {
		return ErrInvalid
	}
	if !hmac.Equal(sig, mac(secret, ts, body)) {
		return ErrInvalid
	}
	return nil
}
