package app

import (
	"net/http"

	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/checkout"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/payment"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/server"
)

// HTTPOptions são as configurações da API que não são dos módulos.
type HTTPOptions struct {
	WebhookSecret     string          // combinado com o banco, conferido em /webhooks/bank
	InterWebhookToken string          // segredo no caminho de /webhooks/inter/<token>; vazio, a rota não existe
	Sim               *simulated.Bank // só com o banco simulado: só então existe o /dev/bank
	Clock             clock.Clock     // confere o horário das assinaturas; nil quer dizer o relógio de verdade
}

// Handler junta as rotas de todos os módulos num mux só.
func (a *App) Handler(o HTTPOptions) http.Handler {
	clk := o.Clock
	if clk == nil {
		clk = clock.Real{}
	}
	srv := &server.Server{Apps: a.Applications, Pool: a.Pool, Clock: clk, Logger: a.Logger}
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)
	(&subscription.Controller{Service: a.Subscriptions, Server: srv}).RegisterRoutes(mux)
	(&payment.Controller{Server: srv, Service: a.Payments, WebhookSecret: o.WebhookSecret}).RegisterRoutes(mux)
	(&checkout.Controller{Service: a.Checkout, Server: srv}).RegisterRoutes(mux)
	(&payment.InterWebhook{Server: srv, Token: o.InterWebhookToken}).RegisterRoutes(mux)
	if o.Sim != nil {
		simulated.RegisterDevRoutes(mux, o.Sim, clk)
	}
	return mux
}
