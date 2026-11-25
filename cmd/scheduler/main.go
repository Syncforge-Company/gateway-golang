// Command scheduler fires the gateway's periodic routines (it only publishes; the
// worker runs them).
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/platform/logging"
	"github.com/Syncforge-Company/gateway-golang/internal/platform/postgres"
	"github.com/Syncforge-Company/gateway-golang/internal/scheduler"
)

func main() {
	logger := logging.New(os.Getenv("GATEWAY_LOG_LEVEL"))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuração inválida", "err", err)
		os.Exit(1)
	}
	pool, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("banco indisponível", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	s := &scheduler.Scheduler{Pool: pool, Clock: clock.Real{}, Jobs: scheduler.Jobs, Logger: logger}
	logger.Info("scheduler rodando", "jobs", len(scheduler.Jobs))
	_ = s.Run(ctx)
	logger.Info("scheduler encerrado")
}
