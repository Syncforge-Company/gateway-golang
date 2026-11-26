package jobs

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// SendReminders publica subscription.trial_ending nos dias da política e
// invoice.due_soon DueReminderDays antes do vencimento, cada um no máximo uma vez por dia.
func (s *Service) SendReminders(ctx context.Context) error {
	return s.Apps.ForEach(ctx, s.Defaults, func(a entities.Application, pol utils.Policy) error {
		today := utils.LocalDate(s.now())
		maxDays := 0
		for _, d := range pol.TrialReminderDays {
			maxDays = max(maxDays, d)
		}
		trials, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Subscriptions.TrialsEndingBefore(ctx, tx, a.ID, utils.AddDays(today, maxDays))
		})
		if err != nil {
			return err
		}
		errTrials := s.eachSub(ctx, trials, func(tx pgx.Tx, sub *entities.Subscription) error {
			if sub.Status != entities.StatusTrialing || !slices.Contains(pol.TrialReminderDays, utils.DaysBetween(today, sub.TrialEndsAt)) {
				return nil
			}
			first, err := s.Subscriptions.MarkReminderSent(ctx, tx, sub.ID, "trial_ending", today)
			if err != nil || !first {
				return err
			}
			return s.Events.Publish(ctx, tx, a, "subscription.trial_ending", *sub, nil)
		})

		invs, err := s.listInvoices(ctx, func(tx pgx.Tx) ([]entities.Invoice, error) {
			return s.Invoices.Repo.OpenDueBefore(ctx, tx, a.ID, utils.AddDays(today, pol.DueReminderDays+1))
		})
		if err != nil {
			return errors.Join(errTrials, err)
		}
		var errs []error
		for _, inv := range invs {
			if utils.DaysBetween(today, inv.DueDate) != pol.DueReminderDays {
				continue
			}
			err := s.tx(ctx, func(tx pgx.Tx) error {
				sub, err := s.Subscriptions.GetByIDForUpdate(ctx, tx, inv.SubscriptionID)
				if err != nil {
					return err
				}
				first, err := s.Subscriptions.MarkReminderSent(ctx, tx, sub.ID, "due_soon", today)
				if err != nil || !first {
					return err
				}
				return s.Events.Publish(ctx, tx, a, "invoice.due_soon", sub, &inv)
			})
			errs = append(errs, err)
		}
		return errors.Join(append(errs, errTrials)...)
	})
}
