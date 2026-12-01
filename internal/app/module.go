// O pacote app é o módulo raiz, como o AppModule de um projeto NestJS: monta cada
// módulo com as suas dependências (New), junta as rotas deles (Handler) e roda os
// consumidores das filas (Worker). É o único lugar que conhece todos os módulos; os
// programas em cmd/ só leem a configuração e o chamam.
package app

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/application"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/checkout"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/jobs"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/payment"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Deps é o que o gateway precisa de fora: o banco de dados, o banco de pagamento, o
// relógio, a política padrão e a chave mestra dos segredos das aplicações.
type Deps struct {
	Pool        *pgxpool.Pool
	Bank        bank.Provider
	Clock       clock.Clock
	Defaults    utils.Policy
	MasterKey   [32]byte
	Env         string // "dev" aceita endereços de eventos http:// em hosts locais
	Logger      *slog.Logger
	CheckoutURL string // endereço da tela de checkout (GATEWAY_CHECKOUT_URL)
}

// App guarda o service de cada módulo, já montado.
type App struct {
	Deps
	Applications  *application.Service
	Events        *event.Publisher
	Invoices      *invoice.Service
	Autopay       *autopay.Service
	Subscriptions *subscription.Service
	Payments      *payment.Service
	Jobs          *jobs.Service
	Checkout      *checkout.Service
}

// New monta os módulos de baixo para cima. A ordem é a dos imports: um módulo só
// recebe os que estão abaixo dele. Quando um módulo de baixo precisa de algo de um de
// cima (o publicador lê as recorrências; o Pix Automático salva a assinatura), ele
// declara uma interface e recebe o repositório aqui.
func New(d Deps) *App {
	apps := application.New(d.Pool, d.MasterKey, d.Env)
	subs := subscription.Repository{}
	events := &event.Publisher{Recurrences: autopay.Repository{}, Clock: d.Clock}
	invoices := &invoice.Service{Bank: d.Bank, Events: events}
	ap := &autopay.Service{
		Pool: d.Pool, Subscriptions: subs, Invoices: invoices, Apps: apps,
		Bank: d.Bank, Events: events, Clock: d.Clock, Defaults: d.Defaults,
	}
	subsService := &subscription.Service{
		Pool: d.Pool, Invoices: invoices, Autopay: ap, Events: events, Clock: d.Clock, Defaults: d.Defaults,
	}
	return &App{
		Deps:          d,
		Applications:  apps,
		Events:        events,
		Invoices:      invoices,
		Autopay:       ap,
		Subscriptions: subsService,
		Payments: &payment.Service{
			Pool: d.Pool, Invoices: invoices, Subscriptions: subs, Autopay: ap, Apps: apps,
			Bank: d.Bank, Events: events, Clock: d.Clock,
		},
		Jobs: &jobs.Service{
			Pool: d.Pool, Subscriptions: subs, Invoices: invoices, Autopay: ap, Apps: apps,
			Bank: d.Bank, Events: events, Clock: d.Clock, Defaults: d.Defaults, Logger: d.Logger,
		},
		Checkout: &checkout.Service{
			Pool: d.Pool, Subscriptions: subsService, Autopay: ap, Invoices: invoices, Apps: apps,
			Clock: d.Clock, BaseURL: d.CheckoutURL, Env: d.Env,
		},
	}
}
