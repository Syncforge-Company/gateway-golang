package app

import (
	"net/http"

	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/payment"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/server"
)

// HTTPOptions are the API's settings that are not the modules'.
type HTTPOptions struct {
	WebhookSecret string          // shared with the bank, checked on /webhooks/bank
	Sim           *simulated.Bank // set only with the simulated bank: only then /dev/bank exists
	Clock         clock.Clock     // checks the signatures' time; nil means the real clock
}

// Handler puts every module's routes on one mux.
func (a *App) Handler(o HTTPOptions) http.Handler {
	clk := o.Clock
	if clk == nil {
		clk = clock.Real{}
	}
	srv := &server.Server{Apps: a.Applications, Pool: a.Pool, Clock: clk, Logger: a.Logger}
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)
	(&subscription.Controller{Service: a.Subscriptions, Server: srv}).RegisterRoutes(mux)
	(&payment.Controller{Server: srv, WebhookSecret: o.WebhookSecret}).RegisterRoutes(mux)
	if o.Sim != nil {
		simulated.RegisterDevRoutes(mux, o.Sim, clk)
	}
	return mux
}
