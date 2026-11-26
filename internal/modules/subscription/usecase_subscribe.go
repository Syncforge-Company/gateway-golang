package subscription

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// SubscribeInput is a customer subscribing: the application sends the plan, the
// period and the price (the gateway has no price table).
type SubscribeInput struct {
	Customer entities.Customer
	Plan     utils.PlanCode
	Period   utils.Period
	Price    utils.Cents
	Method   entities.Method // pix or boleto (Pix Automático is autopay.SubscribeAutomatic)
}

// Subscribe creates a one-off invoice due today and its charge at the bank. If an
// invoice is already open, it is returned instead of a second one.
func (s *Service) Subscribe(ctx context.Context, a entities.Application, in SubscribeInput) (entities.Invoice, bank.Charge, error) {
	var inv entities.Invoice
	var ch bank.Charge
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadOrCreate(ctx, tx, a, in.Customer, in.Plan)
		if err != nil {
			return err
		}
		if sub.Status == entities.StatusActive {
			return utils.ErrInvalidTransition
		}
		if open, err := s.Invoices.Repo.OpenFor(ctx, tx, sub.ID); err == nil {
			inv, ch = open, invoice.ChargeOf(open)
			return nil
		} else if !errors.Is(err, database.ErrNotFound) {
			return err
		}
		today := utils.LocalDate(s.now())
		inv = entities.Invoice{
			ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: in.Plan, Period: in.Period, AmountCents: in.Price,
			Method: in.Method, DueDate: today, PeriodStart: today, PeriodEnd: utils.NextDueDate(today, in.Period, today.Day()),
			Status: entities.InvoiceOpen,
		}
		ch, err = s.Invoices.CreateOneOff(ctx, tx, a, sub, &inv)
		return err
	})
	return inv, ch, err
}
