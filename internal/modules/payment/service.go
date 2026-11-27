// O pacote payment é o que acontece quando o banco diz algo sobre uma cobrança: o
// webhook só enfileira uma conferência (controller.go), o worker pergunta à API do banco
// (consumer.go) e o service aplica o resultado. Nunca se confia no corpo do aviso.
package payment

import (
	"context"
	"errors"
	"fmt"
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

// Service aplica o que o banco diz sobre uma cobrança.
type Service struct {
	Pool          *pgxpool.Pool
	Invoices      *invoice.Service
	Subscriptions subscription.Repository
	Autopay       *autopay.Service
	Apps          *application.Service
	Bank          bank.Provider
	Events        *event.Publisher
	Clock         clock.Clock
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, fn)
}

// BoletoPDF devolve o PDF do boleto de uma fatura do gateway, pedido ao banco que o
// emitiu. Fatura que não existe, que não é de boleto, ou banco sem PDF:
// utils.ErrBoletoNotFound.
func (s *Service) BoletoPDF(ctx context.Context, invoiceID string) ([]byte, error) {
	pdfer, ok := s.Bank.(bank.BoletoPDFer)
	if !ok || !utils.IsUUID(invoiceID) {
		return nil, utils.ErrBoletoNotFound
	}
	var inv entities.Invoice
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var err error
		inv, err = s.Invoices.Repo.Get(ctx, tx, invoiceID)
		return err
	})
	if errors.Is(err, database.ErrNotFound) || (err == nil && (inv.Method != entities.MethodBoleto || inv.BankChargeID == "")) {
		return nil, utils.ErrBoletoNotFound
	}
	if err != nil {
		return nil, err
	}
	pdf, err := pdfer.BoletoPDF(ctx, inv.BankChargeID)
	if errors.Is(err, bank.ErrNotFound) {
		return nil, utils.ErrBoletoNotFound
	}
	return pdf, err
}

// VerifyCharge confere uma cobrança no banco e aplica o que mudou. É o que um aviso do
// banco dispara: nunca se confia no corpo do aviso, e sim na API do banco.
func (s *Service) VerifyCharge(ctx context.Context, chargeID string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		inv, err := s.Invoices.Repo.GetByChargeForUpdate(ctx, tx, chargeID)
		if errors.Is(err, database.ErrNotFound) {
			return fmt.Errorf("%w: %s", utils.ErrUnknownCharge, chargeID)
		}
		if err != nil {
			return err
		}
		ch, err := s.Bank.GetCharge(ctx, chargeID)
		if err != nil {
			return fmt.Errorf("banco: consultar cobrança: %w", err)
		}
		switch ch.Status {
		case bank.ChargePaid:
			return s.applyPayment(ctx, tx, inv, ch)
		case bank.ChargeFailed:
			return s.Autopay.ApplyFailure(ctx, tx, inv)
		}
		return nil
	})
}

// applyPayment marca a fatura como paga e move a assinatura. Um aviso repetido não muda
// nada nem publica nada.
func (s *Service) applyPayment(ctx context.Context, tx pgx.Tx, inv entities.Invoice, ch bank.Charge) error {
	paidAt := s.now()
	if ch.PaidAt != nil {
		paidAt = *ch.PaidAt
	}
	changed, err := inv.MarkPaid(paidAt)
	if err != nil || !changed {
		return err
	}
	if err := s.Invoices.Repo.Update(ctx, tx, inv); err != nil {
		return err
	}
	sub, err := s.Subscriptions.GetByIDForUpdate(ctx, tx, inv.SubscriptionID)
	if err != nil {
		return err
	}
	a, err := s.Apps.ByID(ctx, inv.ApplicationID)
	if err != nil {
		return err
	}
	old := sub.Version

	var typ string
	switch sub.Status {
	case entities.StatusTrialing, entities.StatusTrialExpired, entities.StatusCanceled:
		typ = "subscription.activated"
		if sub.Status == entities.StatusCanceled {
			typ = "subscription.reactivated"
		}
		// O período começa no início da fatura (o fim do teste, quando o primeiro pagamento do
		// Pix Automático veio antes) ou hoje, o que for mais tarde: um pagamento atrasado
		// começa um ciclo novo hoje.
		start := utils.LocalDate(inv.PeriodStart)
		if today := utils.LocalDate(paidAt); today.After(start) {
			start = today
		}
		if err := sub.Activate(paidAt, start, inv.Plan, inv.Period, inv.AmountCents); err != nil {
			return err
		}
	case entities.StatusActive, entities.StatusPastDue:
		// Só renova com a fatura do período atual; outra (paga duas vezes, ou muito atrasada)
		// fica registrada como paga e não move nada.
		if utils.LocalDate(inv.PeriodStart).Equal(utils.LocalDate(sub.CurrentPeriodEnd)) {
			if err := sub.Renew(paidAt); err != nil {
				return err
			}
			typ = "subscription.renewed"
		}
	}
	if err := s.Subscriptions.Save(ctx, tx, sub, old); err != nil {
		return err
	}
	if err := s.Events.Publish(ctx, tx, a, "invoice.paid", sub, &inv); err != nil {
		return err
	}
	if typ == "" {
		return nil
	}
	return s.Events.Publish(ctx, tx, a, typ, sub, nil)
}
