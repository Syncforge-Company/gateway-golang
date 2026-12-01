// O pacote jobs são as rotinas periódicas do gateway: o scheduler publica job.<nome>
// quando uma rotina vence (scheduler.go), o worker a consome (consumer.go) e a rotina
// roda aqui. Cada rotina passa por todas as aplicações com a política de cada uma, e
// cada assinatura é tratada na sua própria transação: uma falha não para o resto. As
// rotinas estão nos arquivos usecase_*.go; as do Pix Automático (retry_charges,
// expire_authorizations) moram no módulo autopay.
package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/application"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Service guarda as rotinas.
type Service struct {
	Pool          *pgxpool.Pool
	Subscriptions subscription.Repository
	Invoices      *invoice.Service
	Autopay       *autopay.Service
	Apps          *application.Service
	Bank          bank.Provider
	Events        *event.Publisher
	Clock         clock.Clock
	Defaults      utils.Policy
	Logger        *slog.Logger // pode ser nil (testes)
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, fn)
}

// listSubs lê uma lista numa transação curta.
func (s *Service) listSubs(ctx context.Context, fn func(pgx.Tx) ([]entities.Subscription, error)) ([]entities.Subscription, error) {
	var out []entities.Subscription
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = fn(tx)
		return err
	})
	return out, err
}

func (s *Service) listInvoices(ctx context.Context, fn func(pgx.Tx) ([]entities.Invoice, error)) ([]entities.Invoice, error) {
	var out []entities.Invoice
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = fn(tx)
		return err
	})
	return out, err
}

// eachSub trava cada assinatura de novo (o estado dela pode ter mudado desde a lista)
// e roda fn na sua própria transação.
func (s *Service) eachSub(ctx context.Context, subs []entities.Subscription, fn func(tx pgx.Tx, sub *entities.Subscription) error) error {
	var errs []error
	for _, listed := range subs {
		err := s.tx(ctx, func(tx pgx.Tx) error {
			sub, err := s.Subscriptions.GetByIDForUpdate(ctx, tx, listed.ID)
			if err != nil {
				return err
			}
			return fn(tx, &sub)
		})
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
