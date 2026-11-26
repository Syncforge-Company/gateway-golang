// Package jobs is the gateway's periodic routines: the scheduler publishes
// job.<name> when a routine is due (scheduler.go), the worker consumes it
// (consumer.go) and the routine runs here. Each routine goes through every application
// with its own policy, and each subscription is handled in its own transaction: one
// failure does not stop the rest. The routines are in the usecase_*.go files; the Pix
// Automático ones (retry_charges, expire_authorizations) live in the autopay module.
package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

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

// Service holds the routines.
type Service struct {
	Pool          *pgxpool.Pool
	Subscriptions subscription.Repository
	Invoices      *invoice.Service
	Autopay       *autopay.Service
	Apps          *application.Service
	Events        *event.Publisher
	Clock         clock.Clock
	Defaults      utils.Policy
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, fn)
}

// listSubs reads a list in a short transaction.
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

// eachSub locks each subscription again (its state may have changed since the list)
// and runs fn in its own transaction.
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
