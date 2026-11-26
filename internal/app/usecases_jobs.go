package app

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Routines. Each one goes through every application with its own policy, and each
// subscription is handled in its own transaction: one failure does not stop the rest.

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
			sub, err := s.Repo.GetSubscriptionByIDForUpdate(ctx, tx, listed.ID)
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

// GenerateDueInvoices creates the next period's invoice for active subscriptions whose
// period ends within the policy's lead days.
func (s *Service) GenerateDueInvoices(ctx context.Context) error {
	return s.eachApp(ctx, func(a entities.Application, pol utils.Policy) error {
		limit := utils.AddDays(utils.LocalDate(s.now()), pol.InvoiceLeadDays)
		subs, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Repo.ActiveDueWithin(ctx, tx, a.ID, limit)
		})
		if err != nil {
			return err
		}
		return s.eachSub(ctx, subs, func(tx pgx.Tx, sub *entities.Subscription) error {
			if sub.Status != entities.StatusActive || sub.CancelAtPeriodEnd || sub.CurrentPeriodEnd.After(limit) {
				return nil
			}
			if _, err := s.Repo.OpenInvoiceFor(ctx, tx, sub.ID); err == nil {
				return nil
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			return s.createRenewal(ctx, tx, a, *sub)
		})
	})
}

// renewalInvoice is the invoice of the period that starts when the current one ends.
func renewalInvoice(a entities.Application, sub entities.Subscription, method entities.Method) entities.Invoice {
	start := utils.LocalDate(sub.CurrentPeriodEnd)
	return entities.Invoice{
		ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: sub.Plan, Period: sub.Period, AmountCents: sub.PriceCents,
		Method: method, DueDate: start, PeriodStart: start, PeriodEnd: utils.NextDueDate(start, sub.Period, sub.AnchorDay),
		Status: entities.InvoiceOpen,
	}
}

// SendReminders publishes subscription.trial_ending on the policy's days and
// invoice.due_soon DueReminderDays before the due date, each at most once a day.
func (s *Service) SendReminders(ctx context.Context) error {
	return s.eachApp(ctx, func(a entities.Application, pol utils.Policy) error {
		today := utils.LocalDate(s.now())
		maxDays := 0
		for _, d := range pol.TrialReminderDays {
			maxDays = max(maxDays, d)
		}
		trials, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Repo.TrialsEndingBefore(ctx, tx, a.ID, utils.AddDays(today, maxDays))
		})
		if err != nil {
			return err
		}
		errTrials := s.eachSub(ctx, trials, func(tx pgx.Tx, sub *entities.Subscription) error {
			if sub.Status != entities.StatusTrialing || !slices.Contains(pol.TrialReminderDays, utils.DaysBetween(today, sub.TrialEndsAt)) {
				return nil
			}
			first, err := s.Repo.MarkReminderSent(ctx, tx, sub.ID, "trial_ending", today)
			if err != nil || !first {
				return err
			}
			return s.publish(ctx, tx, a, "subscription.trial_ending", *sub, nil)
		})

		invs, err := s.listInvoices(ctx, func(tx pgx.Tx) ([]entities.Invoice, error) {
			return s.Repo.OpenInvoicesDueBefore(ctx, tx, a.ID, utils.AddDays(today, pol.DueReminderDays+1))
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
				sub, err := s.Repo.GetSubscriptionByIDForUpdate(ctx, tx, inv.SubscriptionID)
				if err != nil {
					return err
				}
				first, err := s.Repo.MarkReminderSent(ctx, tx, sub.ID, "due_soon", today)
				if err != nil || !first {
					return err
				}
				return s.publish(ctx, tx, a, "invoice.due_soon", sub, &inv)
			})
			errs = append(errs, err)
		}
		return errors.Join(append(errs, errTrials)...)
	})
}

// ExpireTrials ends the trials whose last day passed.
func (s *Service) ExpireTrials(ctx context.Context) error {
	return s.eachApp(ctx, func(a entities.Application, _ utils.Policy) error {
		now := s.now()
		subs, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Repo.TrialsEndingBefore(ctx, tx, a.ID, now)
		})
		if err != nil {
			return err
		}
		return s.eachSub(ctx, subs, func(tx pgx.Tx, sub *entities.Subscription) error {
			old := sub.Version
			if err := sub.ExpireTrial(now); err != nil {
				return nil // no longer trialing: nothing to do
			}
			if err := s.save(ctx, tx, *sub, old); err != nil {
				return err
			}
			return s.publish(ctx, tx, a, "subscription.trial_expired", *sub, nil)
		})
	})
}

// MarkOverdue flags active subscriptions whose one-off invoice passed its due date
// (Pix Automático failures are handled by the retries).
func (s *Service) MarkOverdue(ctx context.Context) error {
	return s.eachApp(ctx, func(a entities.Application, _ utils.Policy) error {
		now := s.now()
		invs, err := s.listInvoices(ctx, func(tx pgx.Tx) ([]entities.Invoice, error) {
			return s.Repo.OpenInvoicesDueBefore(ctx, tx, a.ID, utils.LocalDate(now))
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
				sub, err := s.Repo.GetSubscriptionByIDForUpdate(ctx, tx, inv.SubscriptionID)
				if err != nil {
					return err
				}
				old := sub.Version
				if sub.MarkPastDue(now) != nil {
					return nil // not active: nothing to flag
				}
				if err := s.save(ctx, tx, sub, old); err != nil {
					return err
				}
				return s.publish(ctx, tx, a, "subscription.past_due", sub, &inv)
			}))
		}
		return errors.Join(errs...)
	})
}

// CancelOverdue cancels past-due subscriptions after the grace days. The open invoice
// stays payable: paying it late reactivates the subscription (spec: "pagou atrasado").
func (s *Service) CancelOverdue(ctx context.Context) error {
	return s.eachApp(ctx, func(a entities.Application, pol utils.Policy) error {
		now := s.now()
		subs, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Repo.PastDueBefore(ctx, tx, a.ID, utils.AddDays(utils.LocalDate(now), -pol.GraceDays))
		})
		if err != nil {
			return err
		}
		return s.eachSub(ctx, subs, func(tx pgx.Tx, sub *entities.Subscription) error {
			old := sub.Version
			if sub.CancelForNonPayment(now) != nil {
				return nil
			}
			if err := s.cancelLiveRecurrence(ctx, tx, sub.ID); err != nil {
				return err
			}
			if err := s.save(ctx, tx, *sub, old); err != nil {
				return err
			}
			return s.publish(ctx, tx, a, "subscription.canceled", *sub, nil)
		})
	})
}

// EndCanceledPeriods cancels the subscriptions that asked to cancel once their period ends.
func (s *Service) EndCanceledPeriods(ctx context.Context) error {
	return s.eachApp(ctx, func(a entities.Application, _ utils.Policy) error {
		now := s.now()
		subs, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Repo.EndingPeriodsBefore(ctx, tx, a.ID, now)
		})
		if err != nil {
			return err
		}
		return s.eachSub(ctx, subs, func(tx pgx.Tx, sub *entities.Subscription) error {
			old := sub.Version
			if sub.EndPeriod(now) != nil {
				return nil
			}
			if err := s.save(ctx, tx, *sub, old); err != nil {
				return err
			}
			return s.publish(ctx, tx, a, "subscription.canceled", *sub, nil)
		})
	})
}

// Reconcile asks the worker to check, at the bank, every open charge and live
// recurrence: a lost webhook is corrected the next day at the latest.
func (s *Service) Reconcile(ctx context.Context) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		invs, err := s.Repo.OpenInvoices(ctx, tx)
		if err != nil {
			return err
		}
		for _, inv := range invs {
			if _, err := outbox.Add(ctx, tx, "charge.verify", map[string]string{"charge_id": inv.BankChargeID}); err != nil {
				return err
			}
		}
		recs, err := s.Repo.LiveRecurrences(ctx, tx)
		if err != nil {
			return err
		}
		for _, r := range recs {
			if _, err := outbox.Add(ctx, tx, "recurrence.verify", map[string]string{"recurrence_id": r.BankRecurrenceID}); err != nil {
				return err
			}
		}
		return nil
	})
}
