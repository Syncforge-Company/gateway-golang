// O pacote invoice cuida das faturas e das cobranças delas no banco: criar uma cobrança
// avulsa, cancelar as automáticas em aberto e a fatura do próximo período.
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
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Service cria e cancela cobranças. Ele nunca abre transação: todo método roda dentro
// da transação de quem chama.
type Service struct {
	Repo   Repository
	Bank   bank.Provider
	Events *event.Publisher
}

// CreateOneOff grava uma fatura avulsa, cria a cobrança dela no banco e publica
// invoice.created. A chamada ao banco roda dentro da transação: se falhar, nada é gravado.
func (s *Service) CreateOneOff(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription, inv *entities.Invoice) (bank.Charge, error) {
	if inv.Method == entities.MethodBoleto && sub.Customer.Address == nil {
		return bank.Charge{}, utils.ErrAddressRequired // o banco imprime o endereço do pagador no boleto
	}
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

// CancelOpenAutomatic cancela as faturas automáticas em aberto da assinatura (e as
// cobranças delas no banco, enquanto ainda estão pendentes).
func (s *Service) CancelOpenAutomatic(ctx context.Context, tx pgx.Tx, subID string) error {
	for range 10 { // uma assinatura tem no máximo uma ou duas faturas em aberto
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
