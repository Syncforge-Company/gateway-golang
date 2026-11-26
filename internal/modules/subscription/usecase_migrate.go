package subscription

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// MigrateInput brings a customer who already pays outside the gateway: an active
// subscription, no trial, nothing charged until NextDueDate.
type MigrateInput struct {
	Customer    entities.Customer
	Plan        utils.PlanCode
	Period      utils.Period
	Price       utils.Cents
	Custom      bool
	NextDueDate time.Time
}

// Migrate creates the active subscription of an existing customer.
func (s *Service) Migrate(ctx context.Context, a entities.Application, in MigrateInput) error {
	due := utils.LocalDate(in.NextDueDate)
	sub := entities.Subscription{
		ApplicationID: a.ID, Customer: in.Customer, Plan: in.Plan, Period: in.Period, PriceCents: in.Price,
		CustomPrice: in.Custom, Status: entities.StatusActive, PayMethod: entities.PayInvoice,
		CurrentPeriodEnd: due, AnchorDay: due.Day(), Version: 1,
	}
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := s.Repo.GetForUpdate(ctx, tx, a.ID, in.Customer.Ref); err == nil {
			return utils.ErrAlreadySubscribed
		} else if !errors.Is(err, database.ErrNotFound) {
			return err
		}
		if err := s.Repo.Insert(ctx, tx, &sub); err != nil {
			return err
		}
		return s.Events.Publish(ctx, tx, a, "subscription.activated", sub, nil)
	})
}
