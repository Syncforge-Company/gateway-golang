// Package app is the root module, like the AppModule of a NestJS project: it builds
// every module with its dependencies (New), puts their routes together (Handler) and
// runs the queue consumers (Worker). It is the only place that knows every module; the
// programs in cmd/ only read the configuration and call it.
package app

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/application"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/jobs"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/payment"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Deps is what the gateway needs from outside: the database, the bank, the clock,
// the default policy and the master key of the application secrets.
type Deps struct {
	Pool      *pgxpool.Pool
	Bank      bank.Provider
	Clock     clock.Clock
	Defaults  utils.Policy
	MasterKey [32]byte
	Env       string // "dev" accepts http:// event addresses on local hosts
	Logger    *slog.Logger
}

// App holds every module's service, already wired.
type App struct {
	Deps
	Applications  *application.Service
	Events        *event.Publisher
	Invoices      *invoice.Service
	Autopay       *autopay.Service
	Subscriptions *subscription.Service
	Payments      *payment.Service
	Jobs          *jobs.Service
}

// New builds the modules from the bottom up. The order is the import order: a module
// only receives the ones below it. Where a lower module needs something of a higher
// one (the publisher reads the recurrences; Pix Automático saves the subscription),
// it declares an interface and receives the repository here.
func New(d Deps) *App {
	apps := application.New(d.Pool, d.MasterKey, d.Env)
	subs := subscription.Repository{}
	events := &event.Publisher{Recurrences: autopay.Repository{}, Clock: d.Clock}
	invoices := &invoice.Service{Bank: d.Bank, Events: events}
	ap := &autopay.Service{
		Pool: d.Pool, Subscriptions: subs, Invoices: invoices, Apps: apps,
		Bank: d.Bank, Events: events, Clock: d.Clock, Defaults: d.Defaults,
	}
	return &App{
		Deps:         d,
		Applications: apps,
		Events:       events,
		Invoices:     invoices,
		Autopay:      ap,
		Subscriptions: &subscription.Service{
			Pool: d.Pool, Invoices: invoices, Autopay: ap, Events: events, Clock: d.Clock, Defaults: d.Defaults,
		},
		Payments: &payment.Service{
			Pool: d.Pool, Invoices: invoices, Subscriptions: subs, Autopay: ap, Apps: apps,
			Bank: d.Bank, Events: events, Clock: d.Clock,
		},
		Jobs: &jobs.Service{
			Pool: d.Pool, Subscriptions: subs, Invoices: invoices, Autopay: ap, Apps: apps,
			Events: events, Clock: d.Clock, Defaults: d.Defaults,
		},
	}
}
