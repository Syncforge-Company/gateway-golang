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

// SubscribeInput é um cliente assinando: a aplicação manda o plano, o período e o preço
// (o gateway não tem tabela de preços).
type SubscribeInput struct {
	Customer entities.Customer
	Plan     utils.PlanCode
	Period   utils.Period
	Price    utils.Cents
	Method   entities.Method // pix ou boleto (o Pix Automático é autopay.SubscribeAutomatic)
}

// Subscribe cria uma fatura avulsa que vence hoje e a cobrança dela no banco. No teste, o
// período dela começa no fim do teste: quem paga antes não perde os dias que faltam. Se já
// houver uma fatura avulsa em aberto, ela é devolvida em vez de uma segunda. Uma fatura
// automática em aberto nunca é devolvida: com um pedido de Pix Automático pendente, ele
// é cancelado e a avulsa é criada; em atraso no Pix Automático, o pedido é recusado.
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
		open, err := s.Invoices.Repo.OpenFor(ctx, tx, sub.ID)
		switch {
		case errors.Is(err, database.ErrNotFound):
			// nenhuma fatura em aberto: cria a avulsa abaixo
		case err != nil:
			return err
		case open.Method != entities.MethodAutomatic:
			inv, ch = open, invoice.ChargeOf(open)
			return nil
		case sub.Status == entities.StatusPastDue:
			// débito do Pix Automático que falhou: as novas tentativas estão rodando, e
			// uma fatura avulsa nova seria paga sem renovar o período
			return utils.ErrInvalidTransition
		default:
			// o cliente pediu o Pix Automático e desistiu antes de pagar: cancela o
			// pedido pendente e a fatura automática dele, e segue com a avulsa
			if err := s.Autopay.CancelLive(ctx, tx, sub.ID); err != nil {
				return err
			}
			if err := s.Invoices.CancelOpenAutomatic(ctx, tx, sub.ID); err != nil {
				return err
			}
		}
		today := utils.LocalDate(s.now())
		start := entities.PaidPeriodStart(sub, s.now())
		inv = entities.Invoice{
			ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: in.Plan, Period: in.Period, AmountCents: in.Price,
			Method: in.Method, DueDate: today, PeriodStart: start, PeriodEnd: utils.NextDueDate(start, in.Period, start.Day()),
			Status: entities.InvoiceOpen,
		}
		ch, err = s.Invoices.CreateOneOff(ctx, tx, a, sub, &inv)
		return err
	})
	return inv, ch, err
}
