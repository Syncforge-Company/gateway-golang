// O comando worker consome as filas do gateway: rotinas de cobrança, conferência de
// pagamentos, eventos para as aplicações e e-mails.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/provider"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/health"
	"github.com/Syncforge-Company/gateway-golang/internal/logging"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/delivery"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/notification"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func main() {
	// "worker healthcheck": confere o batimento (a imagem não tem shell nem curl).
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(health.Command("worker", time.Minute))
	}
	logger := logging.New(os.Getenv("GATEWAY_LOG_LEVEL"))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fail := func(msg string, err error) {
		logger.Error(msg, "err", err)
		os.Exit(1)
	}
	cfg, err := config.Load()
	if err != nil {
		fail("configuração inválida", err)
	}
	defaults := utils.Policy(cfg.Policy)
	if err := entities.ValidatePolicy(defaults); err != nil {
		fail("política padrão inválida", err)
	}
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		fail("banco indisponível", err)
	}
	defer pool.Close()
	conn, err := rabbitmq.Dial(cfg.AMQPURL)
	if err != nil {
		fail("rabbitmq indisponível", err)
	}
	defer conn.Close()
	ch, err := conn.Channel()
	if err != nil {
		fail("rabbitmq: canal", err)
	}
	if err := rabbitmq.DeclareTopology(ch); err != nil {
		fail("rabbitmq: topologia", err)
	}
	_ = ch.Close()

	if err := config.CheckBank(cfg); err != nil {
		fail("banco", err)
	}
	bank, err := provider.Remote(cfg)
	if err != nil {
		fail("banco", err)
	}

	gw := app.New(app.Deps{Pool: pool, Bank: bank, Clock: clock.Real{}, Defaults: defaults,
		MasterKey: cfg.MasterKey, Env: cfg.Env, Logger: logger})

	var sender notification.Sender = notification.LogSender{Logger: logger}
	if cfg.SMTP.Host != "" {
		sender = notification.SMTPSender{Host: cfg.SMTP.Host, Port: cfg.SMTP.Port, User: cfg.SMTP.User, Pass: cfg.SMTP.Pass, From: cfg.SMTP.From}
	}

	w := &app.Worker{
		App: gw, Conn: conn,
		Deliverer: &delivery.Deliverer{Apps: gw.Applications, HTTP: &http.Client{Timeout: 10 * time.Second}, Clock: clock.Real{}, Logger: logger},
		Notifier:  &notification.Notifier{Apps: gw.Applications, Customers: subscription.Repository{}, Sender: sender},
		Alert:     notification.AlertFunc(sender, cfg.AlertEmail, "worker", logger),
	}
	// Batimento a cada 15 s enquanto a conexão com o RabbitMQ e o banco respondem. Os
	// consumidores não têm laço próprio para marcar; se um morre, o processo inteiro para.
	go health.Every(ctx, "worker", 15*time.Second, func(ctx context.Context) error {
		if conn.IsClosed() {
			return errors.New("rabbitmq: conexão fechada")
		}
		return database.Ping(ctx, pool)
	})
	logger.Info("worker rodando")
	if err := w.Run(ctx); err != nil && ctx.Err() == nil {
		fail("worker parou", err)
	}
	logger.Info("worker encerrado")
}
