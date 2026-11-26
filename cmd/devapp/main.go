// O comando devapp faz o papel de uma aplicação em desenvolvimento: recebe os eventos
// do gateway, confere o HMAC com o segredo da aplicação e registra cada um no log.
package main

import (
	"encoding/json"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/crypto/hmacsig"
)

func main() {
	addr := flag.String("addr", ":8090", "endereço de escuta")
	secret := flag.String("secret", os.Getenv("DEVAPP_SECRET"), "segredo da aplicação (mostrado pela gatewayctl)")
	flag.Parse()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	http.HandleFunc("POST /events", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if hmacsig.Verify([]byte(*secret), r.Header.Get("X-Signature"), body, time.Now(), 5*time.Minute) != nil {
			logger.Warn("evento com assinatura inválida", "app", r.Header.Get("X-App"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var ev struct {
			Type         string `json:"type"`
			CustomerRef  string `json:"customer_ref"`
			Version      int64  `json:"version"`
			Subscription struct {
				Status string `json:"status"`
			} `json:"subscription"`
		}
		_ = json.Unmarshal(body, &ev)
		logger.Info("evento recebido", "app", r.Header.Get("X-App"), "event_id", r.Header.Get("X-Event-Id"),
			"type", ev.Type, "customer_ref", ev.CustomerRef, "version", ev.Version, "status", ev.Subscription.Status)
		w.WriteHeader(http.StatusNoContent)
	})
	logger.Info("devapp ouvindo", "addr", *addr)
	if err := http.ListenAndServe(*addr, nil); err != nil {
		logger.Error("devapp parou", "err", err)
		os.Exit(1)
	}
}
