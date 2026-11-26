// O comando relay publica o outbox no RabbitMQ (outbox transacional).
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/health"
	"github.com/Syncforge-Company/gateway-golang/internal/logging"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
)

func main() {
	// "relay healthcheck": confere o batimento (a imagem não tem shell nem curl).
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(health.Command("relay", time.Minute))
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

	conn, err := rabbitmq.Dial(cfg.AMQPURL)
	if err != nil {
		logger.Error("rabbitmq indisponível", "err", err)
		os.Exit(1)
	}
	defer conn.Close()

	ch, err := conn.Channel()
	if err != nil {
		logger.Error("rabbitmq: canal", "err", err)
		os.Exit(1)
	}
	if err := rabbitmq.DeclareTopology(ch); err != nil {
		logger.Error("rabbitmq: topologia", "err", err)
		os.Exit(1)
	}
	_ = ch.Close()

	pub, err := rabbitmq.NewPublisher(conn)
	if err != nil {
		logger.Error("rabbitmq: publisher", "err", err)
		os.Exit(1)
	}
	defer pub.Close()

	relay := &outbox.Relay{Pool: pool, Publisher: pub, Exchange: rabbitmq.Exchange, Logger: logger,
		Heartbeat: func() { _ = health.Beat(health.Path("relay"), time.Now()) }}
	logger.Info("relay rodando")
	if err := relay.Run(ctx); err != nil {
		logger.Error("relay parou", "err", err)
		os.Exit(1)
	}
	logger.Info("relay encerrado")
}
