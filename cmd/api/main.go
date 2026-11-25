// Command api is the gateway's HTTP entry point. For now it answers GET / and GET /healthz
// (which checks the database); the routes for the applications and the bank come next.
// main only wires the pieces: configuration, logger, connections.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/platform/logging"
	"github.com/Syncforge-Company/gateway-golang/internal/platform/postgres"
)

func main() {
	logger := logging.New(os.Getenv("GATEWAY_LOG_LEVEL"))

	// Ctrl+C or a SIGTERM (Docker stopping the container) cancels the context: stop gracefully.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuração inválida (copie .env.example para .env e rode make up)", "err", err)
		os.Exit(1)
	}
	addr := cfg.HTTPAddr

	pool, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("banco indisponível", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	server := &http.Server{
		Addr:         addr,
		Handler:      routes(pool),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		logger.Info("api ouvindo", "addr", addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("api parou com erro", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("encerramento com erro", "err", err)
	}
	logger.Info("api encerrada")
}

func routes(pool *pgxpool.Pool) http.Handler {
	mux := http.NewServeMux()
	// Route patterns: method + path; "{$}" means exactly "/", not every path.
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"service": "syncforge-gateway", "status": "ok"})
	})
	// 503 when the database does not answer, so Docker and the proxy stop sending traffic.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := postgres.Ping(r.Context(), pool); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "degraded", "database": "down"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "database": "up"})
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
