// O comando scheduler dispara as rotinas periódicas do gateway (ele só publica; quem
// roda é o worker).
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/health"
	"github.com/Syncforge-Company/gateway-golang/internal/logging"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/jobs"
)

func main() {
	// "scheduler healthcheck": confere o batimento (a imagem não tem shell nem curl).
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(health.Command("scheduler", 3*time.Minute))
	}
	logger := logging.New(os.Getenv("GATEWAY_LOG_LEVEL"))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuração inválida", "err", err)
		os.Exit(1)
	}
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("banco indisponível", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	s := &jobs.Scheduler{Pool: pool, Clock: clock.Real{}, Jobs: jobs.Jobs, Logger: logger,
		Heartbeat: func() { _ = health.Beat(health.Path("scheduler"), time.Now()) }}
	logger.Info("scheduler rodando", "jobs", len(jobs.Jobs))
	_ = s.Run(ctx)
	logger.Info("scheduler encerrado")
}
