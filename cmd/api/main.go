// O comando api é a porta de entrada HTTP do gateway: a API das aplicações, o webhook
// do banco e, com o banco simulado, as rotas de desenvolvimento. O main só liga as
// peças: configuração, logger, conexões e dependências.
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
	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/inter"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/logging"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func main() {
	// "api healthcheck": a imagem não tem shell nem curl, então o próprio binário se confere.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	logger := logging.New(os.Getenv("GATEWAY_LOG_LEVEL"))

	// Ctrl+C ou um SIGTERM (o Docker parando o container) cancela o contexto: encerra com calma.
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
	// O banco: o Inter de verdade, ou o simulado (só em dev), que vive aqui na api e cujos
	// avisos vão para a mesma fila a que um webhook de verdade chegaria.
	var bankProvider bank.Provider
	var sim *simulated.Bank
	if cfg.BankProvider == "inter" {
		bankProvider, err = inter.New(cfg.Inter, cfg.PublicURL)
		if err != nil {
			logger.Error("banco", "err", err)
			os.Exit(1)
		}
	} else {
		sim = simulated.New(clock.Real{}, func(n simulated.Notice) {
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
		bankProvider = sim
	}

	gw := app.New(app.Deps{Pool: pool, Bank: bankProvider, Clock: clock.Real{}, Defaults: defaults,
		MasterKey: cfg.MasterKey, Env: cfg.Env, Logger: logger, CheckoutURL: cfg.CheckoutURL})
	handler := gw.Handler(app.HTTPOptions{WebhookSecret: cfg.BankWebhookSecret, Sim: sim,
		InterWebhookToken: cfg.Inter.WebhookToken})

	server := &http.Server{
		Addr:         cfg.HTTPAddr,
		Handler:      handler,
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

// healthcheck pede o /healthz à api deste mesmo container: 0 se está saudável, 1 se não.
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
