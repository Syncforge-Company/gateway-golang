// Command api is the gateway's HTTP entry point: the applications' API, the bank's
// webhook and, with the simulated bank, the development routes. main only wires the
// pieces: configuration, logger, connections, dependencies.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/httpapi"
	"github.com/Syncforge-Company/gateway-golang/internal/logging"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func main() {
	// "api healthcheck": the image has no shell nor curl, so the binary checks itself.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	logger := logging.New(os.Getenv("GATEWAY_LOG_LEVEL"))

	// Ctrl+C or a SIGTERM (Docker stopping the container) cancels the context: stop gracefully.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuração inválida (copie .env.example para .env e rode make up)", "err", err)
		os.Exit(1)
	}
	defaults := utils.Policy(cfg.Policy)
	if err := entities.ValidatePolicy(defaults); err != nil {
		logger.Error("política padrão inválida", "err", err)
		os.Exit(1)
	}

	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("banco indisponível", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, cfg.DatabaseURL); err != nil {
		logger.Error("migrations", "err", err)
		os.Exit(1)
	}

	if err := config.CheckBank(cfg); err != nil {
		logger.Error("banco", "err", err)
		os.Exit(1)
	}
	// The simulated bank's notices go to the same queue a real webhook would reach.
	sim := simulated.New(clock.Real{}, func(n simulated.Notice) {
		key, field := "charge.verify", "charge_id"
		if n.Kind == "recurrence" {
			key, field = "recurrence.verify", "recurrence_id"
		}
		err := database.WithTx(context.Background(), pool, func(tx pgx.Tx) error {
			_, err := outbox.Add(context.Background(), tx, key, map[string]string{field: n.ID})
			return err
		})
		if err != nil {
			logger.Error("banco simulado: aviso não enfileirado", "kind", n.Kind, "err", err)
		}
	})

	reg := &apps.Registry{Pool: pool, Key: cfg.MasterKey, Env: cfg.Env}
	svc := &app.Service{Pool: pool, Repo: store.Store{}, Apps: reg, Bank: sim, Clock: clock.Real{}, Defaults: defaults}
	api := &httpapi.Server{Registry: reg, Service: svc, Pool: pool, Sim: sim, WebhookSecret: cfg.BankWebhookSecret,
		Clock: clock.Real{}, Logger: logger}

	server := &http.Server{
		Addr:         cfg.HTTPAddr,
		Handler:      api.Handler(),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		logger.Info("api ouvindo", "addr", cfg.HTTPAddr, "bank", cfg.BankProvider)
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

// healthcheck asks this container's own api for /healthz: 0 when healthy, 1 otherwise.
func healthcheck() int {
	addr := os.Getenv("GATEWAY_HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
