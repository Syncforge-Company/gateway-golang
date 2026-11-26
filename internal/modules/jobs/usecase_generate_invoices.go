package jobs

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// GenerateDueInvoices cria a fatura do próximo período das assinaturas ativas cujo
// período termina dentro da antecedência da política.
func (s *Service) GenerateDueInvoices(ctx context.Context) error {
	return s.Apps.ForEach(ctx, s.Defaults, func(a entities.Application, pol utils.Policy) error {
		limit := utils.AddDays(utils.LocalDate(s.now()), pol.InvoiceLeadDays)
		subs, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Subscriptions.ActiveDueWithin(ctx, tx, a.ID, limit)
		})
		if err != nil {
			return err
		}
		return s.eachSub(ctx, subs, func(tx pgx.Tx, sub *entities.Subscription) error {
			if sub.Status != entities.StatusActive || sub.CancelAtPeriodEnd || sub.CurrentPeriodEnd.After(limit) {
				return nil
			}
			if _, err := s.Invoices.Repo.OpenFor(ctx, tx, sub.ID); err == nil {
				return nil
			} else if !errors.Is(err, database.ErrNotFound) {
				return err
			}
			return s.createRenewal(ctx, tx, a, *sub)
		})
	})
}

// createRenewal cria a fatura do próximo período: automática quando há recorrência
// autorizada e ainda dá tempo da antecedência mínima; avulsa nos outros casos.
func (s *Service) createRenewal(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription) error {
	live, ok, err := s.Autopay.Live(ctx, tx, sub.ID)
	if err != nil {
		return err
	}
	if ok && live.Status == entities.RecurrenceAuthorized && utils.DaysBetween(s.now(), sub.CurrentPeriodEnd) >= utils.AutoLeadMinDays {
		scheduled, err := s.Autopay.ScheduleRenewal(ctx, tx, a, sub, live)
		if err != nil || scheduled {
			return err
		}
	}
	inv := invoice.Renewal(a, sub, entities.MethodPix)
	_, err = s.Invoices.CreateOneOff(ctx, tx, a, sub, &inv)
	return err
}
