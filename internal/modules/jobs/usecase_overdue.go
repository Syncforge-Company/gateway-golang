package jobs

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// MarkOverdue marca como em atraso as assinaturas ativas cuja fatura avulsa passou do
// vencimento (as falhas do Pix Automático são tratadas pelas novas tentativas).
func (s *Service) MarkOverdue(ctx context.Context) error {
	return s.Apps.ForEach(ctx, s.Defaults, func(a entities.Application, _ utils.Policy) error {
		now := s.now()
		invs, err := s.listInvoices(ctx, func(tx pgx.Tx) ([]entities.Invoice, error) {
			return s.Invoices.Repo.OpenDueBefore(ctx, tx, a.ID, utils.LocalDate(now))
		})
		if err != nil {
			return err
		}
		var errs []error
		for _, inv := range invs {
			if inv.Method == entities.MethodAutomatic {
				continue
			}
			errs = append(errs, s.tx(ctx, func(tx pgx.Tx) error {
				sub, err := s.Subscriptions.GetByIDForUpdate(ctx, tx, inv.SubscriptionID)
				if err != nil {
					return err
				}
				old := sub.Version
				if sub.MarkPastDue(now) != nil {
					return nil // não está ativa: nada a marcar
				}
				if err := s.Subscriptions.Save(ctx, tx, sub, old); err != nil {
					return err
				}
				return s.Events.Publish(ctx, tx, a, "subscription.past_due", sub, &inv)
			}))
		}
		return errors.Join(errs...)
	})
}

// CancelOverdue cancela as assinaturas em atraso depois dos dias de tolerância. A fatura
// em aberto continua pagável: pagá-la atrasado reativa a assinatura (especificação:
// "pagou atrasado").
func (s *Service) CancelOverdue(ctx context.Context) error {
	return s.Apps.ForEach(ctx, s.Defaults, func(a entities.Application, pol utils.Policy) error {
		now := s.now()
		subs, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Subscriptions.PastDueBefore(ctx, tx, a.ID, utils.AddDays(utils.LocalDate(now), -pol.GraceDays))
		})
		if err != nil {
			return err
		}
		return s.eachSub(ctx, subs, func(tx pgx.Tx, sub *entities.Subscription) error {
			old := sub.Version
			if sub.CancelForNonPayment(now) != nil {
				return nil
			}
			if err := s.Autopay.CancelLive(ctx, tx, sub.ID); err != nil {
				return err
			}
			if err := s.Subscriptions.Save(ctx, tx, *sub, old); err != nil {
				return err
			}
			return s.Events.Publish(ctx, tx, a, "subscription.canceled", *sub, nil)
		})
	})
}
