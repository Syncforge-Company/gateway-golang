// Package subscription is the customer's subscription in an application: the free
// trial, subscribing with a one-off invoice, reading, canceling, the special price and
// bringing a customer who already pays. Its controller answers /v1/customers/{ref}/...
// and sends the Pix Automático requests to the autopay module. The use cases are in
// the usecase_*.go files.
package subscription

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Service holds the subscription use cases.
type Service struct {
	Pool     *pgxpool.Pool
	Repo     Repository
	Invoices *invoice.Service
	Autopay  *autopay.Service
	Events   *event.Publisher
	Clock    clock.Clock
	Defaults utils.Policy
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, fn)
}

func (s *Service) policy(a entities.Application) utils.Policy { return a.Policy(s.Defaults) }

func customerNotFound(err error) error {
	if errors.Is(err, database.ErrNotFound) {
		return utils.ErrCustomerNotFound
	}
	return err
}

// loadForApp locks the customer's subscription in the application of the call.
func (s *Service) loadForApp(ctx context.Context, tx pgx.Tx, a entities.Application, ref string) (entities.Subscription, error) {
	sub, err := s.Repo.GetForUpdate(ctx, tx, a.ID, ref)
	return sub, customerNotFound(err)
}

// loadOrCreate locks the customer's subscription, creating it (already past any
// trial) when the customer is new.
func (s *Service) loadOrCreate(ctx context.Context, tx pgx.Tx, a entities.Application, c entities.Customer, plan utils.PlanCode) (entities.Subscription, error) {
	sub, err := s.Repo.GetForUpdate(ctx, tx, a.ID, c.Ref)
	if errors.Is(err, database.ErrNotFound) {
		sub = entities.NewWithoutTrial(a.ID, c, plan, s.now())
		err = s.Repo.Insert(ctx, tx, &sub)
	}
	return sub, err
}
