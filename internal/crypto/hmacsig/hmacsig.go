// O pacote hmacsig assina e confere as chamadas entre o gateway e as aplicações, nos
// dois sentidos: X-Signature: t=<unix>,v1=<hex HMAC-SHA256(segredo, "<t>.<corpo>")>.
// O horário dentro da assinatura impede que uma requisição capturada seja reenviada
// depois da janela.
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

// ErrInvalid é qualquer problema na assinatura. O motivo não é contado a quem chamou.
var ErrInvalid = errors.New("assinatura inválida")

func mac(secret []byte, ts int64, body []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(strconv.FormatInt(ts, 10)))
	m.Write([]byte("."))
	m.Write(body)
	return m.Sum(nil)
}

// Sign devolve o valor do cabeçalho X-Signature para o corpo no instante t.
func Sign(secret []byte, t time.Time, body []byte) string {
	ts := t.Unix()
	return "t=" + strconv.FormatInt(ts, 10) + ",v1=" + hex.EncodeToString(mac(secret, ts, body))
}

// Verify confere o cabeçalho com o corpo, aceitando horários dentro da janela em volta
// de agora (para os dois lados). A comparação leva sempre o mesmo tempo.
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
