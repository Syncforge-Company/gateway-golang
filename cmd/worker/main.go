// Command worker consumes the gateway's queues: billing routines, payment checks,
// events to the applications and e-mails.
package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/logging"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/notify"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
	"github.com/Syncforge-Company/gateway-golang/internal/webhooks"
	"github.com/Syncforge-Company/gateway-golang/internal/worker"
)

func main() {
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
	bank := &simulated.Client{BaseURL: cfg.SimBankURL}

	reg := &apps.Registry{Pool: pool, Key: cfg.MasterKey, Env: cfg.Env}
	svc := &app.Service{Pool: pool, Repo: store.Store{}, Apps: reg, Bank: bank, Clock: clock.Real{}, Defaults: defaults}

	var sender notify.Sender = notify.LogSender{Logger: logger}
	if cfg.SMTP.Host != "" {
		sender = notify.SMTPSender{Host: cfg.SMTP.Host, Port: cfg.SMTP.Port, User: cfg.SMTP.User, Pass: cfg.SMTP.Pass, From: cfg.SMTP.From}
	}

	w := &worker.Worker{
		Conn: conn, Pool: pool, Service: svc, Logger: logger,
		Deliverer: &webhooks.Deliverer{Apps: reg, HTTP: &http.Client{Timeout: 10 * time.Second}, Clock: clock.Real{}, Logger: logger},
		Notifier:  &notify.Notifier{Apps: reg, Customers: store.Store{}, Sender: sender},
		Alert:     notify.AlertFunc(sender, cfg.AlertEmail, "worker", logger),
	}
	logger.Info("worker rodando")
	if err := w.Run(ctx); err != nil && ctx.Err() == nil {
		fail("worker parou", err)
	}
	logger.Info("worker encerrado")
}
