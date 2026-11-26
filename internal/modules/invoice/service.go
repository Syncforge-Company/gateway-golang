// Package invoice is the invoices and their charges at the bank: create a one-off
// charge, cancel the open automatic ones, and the invoice of the next period.
package invoice

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
)

// Service creates and cancels charges. It never opens a transaction: every method
// runs inside the caller's.
type Service struct {
	Repo   Repository
	Bank   bank.Provider
	Events *event.Publisher
}

// CreateOneOff saves a one-off invoice, creates its charge at the bank and publishes
// invoice.created. The bank call runs inside the transaction: if it fails, nothing is saved.
func (s *Service) CreateOneOff(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription, inv *entities.Invoice) (bank.Charge, error) {
	if err := s.Repo.Insert(ctx, tx, inv); err != nil {
		return bank.Charge{}, err
	}
	ch, err := s.Bank.CreateCharge(ctx, bank.ChargeRequest{
		InvoiceID: inv.ID, Amount: inv.AmountCents, DueDate: inv.DueDate, Method: inv.Method,
		Description: fmt.Sprintf("%s - %s %s", a.Name, inv.Plan, inv.Period),
		Payer:       PayerOf(sub),
	})
	if err != nil {
		return bank.Charge{}, fmt.Errorf("banco: criar cobrança: %w", err)
	}
	inv.BankChargeID, inv.PixCopyPaste, inv.BoletoLine, inv.BoletoURL = ch.ID, ch.PixCopyPaste, ch.BoletoLine, ch.BoletoURL
	if err := s.Repo.Update(ctx, tx, *inv); err != nil {
		return bank.Charge{}, err
	}
	return ch, s.Events.Publish(ctx, tx, a, "invoice.created", sub, inv)
}

// CancelOpenAutomatic cancels the subscription's open automatic invoices (and their
// charges at the bank, while still pending).
func (s *Service) CancelOpenAutomatic(ctx context.Context, tx pgx.Tx, subID string) error {
	for range 10 { // a subscription has at most one or two open invoices
		inv, err := s.Repo.OpenFor(ctx, tx, subID)
		if errors.Is(err, database.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if inv.Method != entities.MethodAutomatic {
			return nil
		}
		if inv.BankChargeID != "" {
			if ch, err := s.Bank.GetCharge(ctx, inv.BankChargeID); err == nil && ch.Status == bank.ChargePending {
				if err := s.Bank.CancelCharge(ctx, inv.BankChargeID); err != nil {
					return fmt.Errorf("banco: cancelar cobrança: %w", err)
				}
			}
		}
		inv.Status = entities.InvoiceCanceled
		if err := s.Repo.Update(ctx, tx, inv); err != nil {
			return err
		}
	}
	return nil
}
