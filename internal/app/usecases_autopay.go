package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Pix Automático use cases. The customer authorizes a fixed amount once; each period
// the gateway schedules the debit with the bank. Without a valid authorization, or too
// late for the minimum lead, a period falls back to a one-off invoice.

func payerOf(sub entities.Subscription) bank.Payer {
	return bank.Payer{Name: sub.Customer.Name, Document: sub.Customer.Document, Email: sub.Customer.Email}
}

// newRecurrence saves a pending recurrence and creates it at the bank. The bank uses
// our id, so repeating the call after a failed commit returns the same recurrence.
func (s *Service) newRecurrence(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription,
	plan utils.PlanCode, period utils.Period, amount utils.Cents, start entities.AutopayStart) (AutopayAuthorization, error) {
	now := s.now()
	rec := entities.Recurrence{
		ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: plan, Period: period, AmountCents: amount,
		FirstDueDate: start.FirstAutoDue, PayFirstNow: start.PayNow, Status: entities.RecurrencePending,
		ExpiresAt: now.AddDate(0, 0, utils.AutoAuthorizationValidDays),
	}
	if err := s.Repo.InsertRecurrence(ctx, tx, &rec); err != nil {
		return AutopayAuthorization{}, err
	}
	br, err := s.Bank.CreateRecurrence(ctx, bank.RecurrenceRequest{
		RecurrenceID: rec.ID, Amount: amount, Period: period, FirstDueDate: start.FirstAutoDue, PayFirstNow: start.PayNow,
		Description: fmt.Sprintf("%s - %s %s", a.Name, plan, period), Payer: payerOf(sub),
	})
	if err != nil {
		return AutopayAuthorization{}, fmt.Errorf("banco: criar recorrência: %w", err)
	}
	rec.BankRecurrenceID = br.ID
	if err := s.Repo.UpdateRecurrence(ctx, tx, rec); err != nil {
		return AutopayAuthorization{}, err
	}
	auth := AutopayAuthorization{Recurrence: rec, QR: br.AuthorizationQR, ExpiresAt: rec.ExpiresAt}

	if start.PayNow {
		today := utils.LocalDate(now)
		inv := entities.Invoice{
			ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: plan, Period: period, AmountCents: amount,
			Method: entities.MethodAutomatic, DueDate: today, PeriodStart: start.PeriodStart,
			PeriodEnd: utils.NextDueDate(start.PeriodStart, period, start.PeriodStart.Day()), Status: entities.InvoiceOpen,
			BankChargeID: br.FirstChargeID, PixCopyPaste: br.AuthorizationQR,
		}
		if err := s.Repo.InsertInvoice(ctx, tx, &inv); err != nil {
			return AutopayAuthorization{}, err
		}
		auth.FirstInvoice = &inv
		if err := s.publish(ctx, tx, a, "invoice.created", sub, &inv); err != nil {
			return AutopayAuthorization{}, err
		}
	}
	return auth, nil
}

// pendingAuthorization rebuilds the authorization of a recurrence still waiting.
func (s *Service) pendingAuthorization(ctx context.Context, tx pgx.Tx, rec entities.Recurrence) (AutopayAuthorization, error) {
	br, err := s.Bank.GetRecurrence(ctx, rec.BankRecurrenceID)
	if err != nil {
		return AutopayAuthorization{}, fmt.Errorf("banco: consultar recorrência: %w", err)
	}
	auth := AutopayAuthorization{Recurrence: rec, QR: br.AuthorizationQR, ExpiresAt: rec.ExpiresAt}
	if rec.PayFirstNow {
		if inv, err := s.Repo.OpenInvoiceFor(ctx, tx, rec.SubscriptionID); err == nil && inv.Method == entities.MethodAutomatic {
			auth.FirstInvoice = &inv
		}
	}
	return auth, nil
}

// liveRecurrence returns the live recurrence, or ok=false when there is none.
func (s *Service) liveRecurrence(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, bool, error) {
	rec, err := s.Repo.LiveRecurrenceFor(ctx, tx, subID)
	if errors.Is(err, store.ErrNotFound) {
		return entities.Recurrence{}, false, nil
	}
	return rec, err == nil, err
}

// SubscribeAutomatic starts a Pix Automático subscription: the QR only authorizes
// (trial with 3 or more days left) or also pays the first period. A pending request
// is returned again instead of a second one.
func (s *Service) SubscribeAutomatic(ctx context.Context, a entities.Application, in SubscribeInput) (AutopayAuthorization, error) {
	var auth AutopayAuthorization
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadOrCreate(ctx, tx, a, in.Customer, in.Plan)
		if err != nil {
			return err
		}
		live, ok, err := s.liveRecurrence(ctx, tx, sub.ID)
		if err != nil {
			return err
		}
		if ok {
			if live.Status == entities.RecurrenceAuthorized {
				return ErrAlreadyAutomatic
			}
			auth, err = s.pendingAuthorization(ctx, tx, live)
			return err
		}
		// An active subscription changes its method instead; a past-due one pays the open
		// invoice (a second invoice would be paid without renewing anything).
		if sub.Status == entities.StatusActive || sub.Status == entities.StatusPastDue {
			return utils.ErrInvalidTransition
		}
		auth, err = s.newRecurrence(ctx, tx, a, sub, in.Plan, in.Period, in.Price, entities.PlanAutopay(sub, in.Period, s.now()))
		return err
	})
	return auth, err
}

// ChangePayMethod switches an active subscription between Pix Automático and one-off
// invoices, from the next period on.
func (s *Service) ChangePayMethod(ctx context.Context, a entities.Application, customerRef string, to entities.PayMethod) (*AutopayAuthorization, error) {
	var auth *AutopayAuthorization
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadForApp(ctx, tx, a, customerRef)
		if err != nil {
			return err
		}
		if sub.Status != entities.StatusActive {
			return utils.ErrInvalidTransition
		}
		switch to {
		case entities.PayAutomatic:
			live, ok, err := s.liveRecurrence(ctx, tx, sub.ID)
			if err != nil {
				return err
			}
			if ok && live.Status == entities.RecurrenceAuthorized {
				return ErrAlreadyAutomatic
			}
			var got AutopayAuthorization
			if ok {
				got, err = s.pendingAuthorization(ctx, tx, live)
			} else {
				got, err = s.newRecurrence(ctx, tx, a, sub, sub.Plan, sub.Period, sub.PriceCents, entities.PlanAutopay(sub, sub.Period, s.now()))
			}
			auth = &got
			return err
		case entities.PayInvoice:
			if err := s.cancelLiveRecurrence(ctx, tx, sub.ID); err != nil {
				return err
			}
			old := sub.Version
			sub.SetPayMethod(entities.PayInvoice)
			if err := s.save(ctx, tx, sub, old); err != nil {
				return err
			}
			return s.publish(ctx, tx, a, "subscription.payment_method_changed", sub, nil)
		}
		return fmt.Errorf("forma de pagamento inválida: %q", to)
	})
	return auth, err
}

// VerifyRecurrence checks a recurrence at the bank and applies what changed. A
// repeated notice changes nothing and publishes nothing.
func (s *Service) VerifyRecurrence(ctx context.Context, bankRecurrenceID string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		rec, err := s.Repo.GetRecurrenceByBankIDForUpdate(ctx, tx, bankRecurrenceID)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: %s", ErrUnknownRecurrence, bankRecurrenceID)
		}
		if err != nil {
			return err
		}
		br, err := s.Bank.GetRecurrence(ctx, bankRecurrenceID)
		if err != nil {
			return fmt.Errorf("banco: consultar recorrência: %w", err)
		}
		now := s.now()
		var changed bool
		switch br.Status {
		case bank.RecurrenceAuthorized:
			changed, err = rec.Authorize(now)
		case bank.RecurrenceDeclined:
			changed, err = rec.Decline(now)
		case bank.RecurrenceRevoked:
			changed, err = rec.Revoke(now)
		case bank.RecurrenceCanceled:
			if rec.Live() {
				changed, err = rec.Cancel(now)
			}
		}
		if errors.Is(err, utils.ErrInvalidTransition) {
			return nil // the bank is behind ours (we already ended it): nothing to apply
		}
		if err != nil || !changed {
			return err
		}
		if err := s.Repo.UpdateRecurrence(ctx, tx, rec); err != nil {
			return err
		}
		return s.applyRecurrence(ctx, tx, rec)
	})
}

// applyRecurrence moves the subscription after the recurrence changed.
func (s *Service) applyRecurrence(ctx context.Context, tx pgx.Tx, rec entities.Recurrence) error {
	sub, err := s.Repo.GetSubscriptionByIDForUpdate(ctx, tx, rec.SubscriptionID)
	if err != nil {
		return err
	}
	a, err := s.Apps.ByID(ctx, rec.ApplicationID)
	if err != nil {
		return err
	}
	old := sub.Version
	var events []string

	switch rec.Status {
	case entities.RecurrenceAuthorized:
		events = append(events, "subscription.autopay_authorized")
		if sub.Status == entities.StatusTrialing && !rec.PayFirstNow {
			if err := sub.ActivateUntil(rec.FirstDueDate, rec.Plan, rec.Period, rec.AmountCents); err != nil {
				return err
			}
			events = append(events, "subscription.activated")
		}
		sub.SetPayMethod(entities.PayAutomatic)
	case entities.RecurrenceDeclined:
		events = append(events, "subscription.autopay_declined")
		if rec.PayFirstNow {
			if err := s.cancelOpenAutomaticInvoices(ctx, tx, sub.ID); err != nil {
				return err
			}
		}
	case entities.RecurrenceRevoked:
		events = append(events, "subscription.autopay_revoked")
		switch sub.Status {
		case entities.StatusActive:
			if !sub.CancelAtPeriodEnd {
				if err := sub.RequestCancel(); err != nil {
					return err
				}
				events = append(events, "subscription.cancel_requested")
			}
		case entities.StatusPastDue:
			if err := sub.CancelForNonPayment(s.now()); err != nil {
				return err
			}
			events = append(events, "subscription.canceled")
		}
		if err := s.cancelOpenAutomaticInvoices(ctx, tx, sub.ID); err != nil {
			return err
		}
	default:
		return nil
	}

	if err := s.save(ctx, tx, sub, old); err != nil {
		return err
	}
	for _, typ := range events {
		if err := s.publish(ctx, tx, a, typ, sub, nil); err != nil {
			return err
		}
	}
	return nil
}

// createRenewal creates the next period's invoice: automatic when there is an
// authorized recurrence and still time for the minimum lead, one-off otherwise.
func (s *Service) createRenewal(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription) error {
	live, ok, err := s.liveRecurrence(ctx, tx, sub.ID)
	if err != nil {
		return err
	}
	if ok && live.Status == entities.RecurrenceAuthorized && utils.DaysBetween(s.now(), sub.CurrentPeriodEnd) >= utils.AutoLeadMinDays {
		scheduled, err := s.scheduleRenewal(ctx, tx, a, sub, live)
		if err != nil || scheduled {
			return err
		}
	}
	inv := renewalInvoice(a, sub, entities.MethodPix)
	_, err = s.createOneOff(ctx, tx, a, sub, &inv)
	return err
}

// scheduleRenewal tries the automatic invoice inside a savepoint: if the bank refuses
// the window or the authorization, the savepoint is undone and the caller falls back
// to a one-off invoice.
func (s *Service) scheduleRenewal(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription, live entities.Recurrence) (bool, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = sp.Rollback(ctx) }()

	inv := renewalInvoice(a, sub, entities.MethodAutomatic)
	if err := s.Repo.InsertInvoice(ctx, sp, &inv); err != nil {
		return false, err
	}
	ch, err := s.Bank.ScheduleCharge(ctx, bank.ScheduleRequest{
		RecurrenceID: live.BankRecurrenceID, InvoiceID: inv.ID, Amount: inv.AmountCents, DueDate: inv.DueDate,
	})
	if errors.Is(err, bank.ErrOutsideWindow) || errors.Is(err, bank.ErrNotAuthorized) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("banco: agendar cobrança: %w", err)
	}
	inv.BankChargeID = ch.ID
	if err := s.Repo.UpdateInvoice(ctx, sp, inv); err != nil {
		return false, err
	}
	if err := s.publish(ctx, sp, a, "invoice.created", sub, &inv); err != nil {
		return false, err
	}
	return true, sp.Commit(ctx)
}

// applyFailure handles a failed Pix Automático debit: the subscription becomes past
// due, and the retries take over.
func (s *Service) applyFailure(ctx context.Context, tx pgx.Tx, inv entities.Invoice) error {
	if !inv.MarkFailed(s.now()) {
		return nil
	}
	if err := s.Repo.UpdateInvoice(ctx, tx, inv); err != nil {
		return err
	}
	sub, err := s.Repo.GetSubscriptionByIDForUpdate(ctx, tx, inv.SubscriptionID)
	if err != nil {
		return err
	}
	a, err := s.Apps.ByID(ctx, inv.ApplicationID)
	if err != nil {
		return err
	}
	old := sub.Version
	pastDue := sub.MarkPastDue(s.now()) == nil
	if err := s.save(ctx, tx, sub, old); err != nil {
		return err
	}
	if err := s.publish(ctx, tx, a, "invoice.payment_failed", sub, &inv); err != nil {
		return err
	}
	if pastDue {
		return s.publish(ctx, tx, a, "subscription.past_due", sub, &inv)
	}
	return nil
}

// RetryCharges asks the bank for a new attempt of each failed debit when allowed, and
// cancels the subscriptions whose attempts are over.
func (s *Service) RetryCharges(ctx context.Context) error {
	return s.eachApp(ctx, func(a entities.Application, _ utils.Policy) error {
		invs, err := s.listInvoices(ctx, func(tx pgx.Tx) ([]entities.Invoice, error) {
			return s.Repo.FailedAutomaticInvoices(ctx, tx, a.ID)
		})
		if err != nil {
			return err
		}
		var errs []error
		for _, listed := range invs {
			errs = append(errs, s.tx(ctx, func(tx pgx.Tx) error {
				inv, err := s.Repo.GetInvoiceForUpdate(ctx, tx, listed.ID)
				if err != nil {
					return err
				}
				now := s.now()
				switch {
				case inv.CanRetry(now):
					if err := s.Bank.RetryCharge(ctx, inv.BankChargeID); err != nil {
						return fmt.Errorf("banco: nova tentativa: %w", err)
					}
					if err := inv.StartRetry(now); err != nil {
						return err
					}
					return s.Repo.UpdateInvoice(ctx, tx, inv)
				case inv.RetriesExhausted(now):
					return s.cancelForFailedDebits(ctx, tx, a, inv)
				}
				return nil
			}))
		}
		return errors.Join(errs...)
	})
}

// cancelForFailedDebits ends the subscription after the last attempt failed.
func (s *Service) cancelForFailedDebits(ctx context.Context, tx pgx.Tx, a entities.Application, inv entities.Invoice) error {
	inv.Status = entities.InvoiceCanceled
	if err := s.Repo.UpdateInvoice(ctx, tx, inv); err != nil {
		return err
	}
	sub, err := s.Repo.GetSubscriptionByIDForUpdate(ctx, tx, inv.SubscriptionID)
	if err != nil {
		return err
	}
	old := sub.Version
	if sub.Status == entities.StatusActive {
		_ = sub.MarkPastDue(s.now())
	}
	if err := sub.CancelForNonPayment(s.now()); err != nil {
		return nil // already canceled
	}
	if err := s.cancelLiveRecurrence(ctx, tx, sub.ID); err != nil {
		return err
	}
	if err := s.save(ctx, tx, sub, old); err != nil {
		return err
	}
	return s.publish(ctx, tx, a, "subscription.canceled", sub, &inv)
}

// ExpireAuthorizations declines the QRs nobody authorized in time.
func (s *Service) ExpireAuthorizations(ctx context.Context) error {
	return s.eachApp(ctx, func(a entities.Application, _ utils.Policy) error {
		now := s.now()
		var recs []entities.Recurrence
		err := s.tx(ctx, func(tx pgx.Tx) error {
			var err error
			recs, err = s.Repo.PendingRecurrencesExpiredBefore(ctx, tx, a.ID, now)
			return err
		})
		if err != nil {
			return err
		}
		var errs []error
		for _, listed := range recs {
			errs = append(errs, s.tx(ctx, func(tx pgx.Tx) error {
				rec, err := s.Repo.GetRecurrenceByBankIDForUpdate(ctx, tx, listed.BankRecurrenceID)
				if err != nil {
					return err
				}
				if !rec.ExpireIfDue(now) {
					return nil
				}
				if err := s.Bank.CancelRecurrence(ctx, rec.BankRecurrenceID); err != nil {
					return fmt.Errorf("banco: cancelar recorrência: %w", err)
				}
				if err := s.Repo.UpdateRecurrence(ctx, tx, rec); err != nil {
					return err
				}
				return s.applyRecurrence(ctx, tx, rec)
			}))
		}
		return errors.Join(errs...)
	})
}

// cancelLiveRecurrence cancels the subscription's live recurrence, at the bank first
// and then here, with any automatic invoice still open: nothing more is debited.
func (s *Service) cancelLiveRecurrence(ctx context.Context, tx pgx.Tx, subID string) error {
	rec, ok, err := s.liveRecurrence(ctx, tx, subID)
	if err != nil || !ok {
		return err
	}
	if rec.BankRecurrenceID != "" {
		if err := s.Bank.CancelRecurrence(ctx, rec.BankRecurrenceID); err != nil {
			return fmt.Errorf("banco: cancelar recorrência: %w", err)
		}
	}
	if _, err := rec.Cancel(s.now()); err != nil {
		return err
	}
	if err := s.Repo.UpdateRecurrence(ctx, tx, rec); err != nil {
		return err
	}
	return s.cancelOpenAutomaticInvoices(ctx, tx, subID)
}

// cancelOpenAutomaticInvoices cancels the open automatic invoices (and their charges).
func (s *Service) cancelOpenAutomaticInvoices(ctx context.Context, tx pgx.Tx, subID string) error {
	for range 10 { // a subscription has at most one or two open invoices
		inv, err := s.Repo.OpenInvoiceFor(ctx, tx, subID)
		if errors.Is(err, store.ErrNotFound) {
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
		if err := s.Repo.UpdateInvoice(ctx, tx, inv); err != nil {
			return err
		}
	}
	return nil
}

// replaceRecurrence swaps the authorized amount after a price change: the old
// recurrence is canceled at the bank first (never debit the old amount), then a new one
// waits for the customer. Without a live recurrence, nothing to do.
func (s *Service) replaceRecurrence(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription) (*AutopayAuthorization, error) {
	if _, ok, err := s.liveRecurrence(ctx, tx, sub.ID); err != nil || !ok {
		return nil, err
	}
	if err := s.cancelLiveRecurrence(ctx, tx, sub.ID); err != nil {
		return nil, err
	}
	start := entities.PlanAutopay(sub, sub.Period, s.now())
	start.PayNow = false // the period is already paid or invoiced: only authorize
	auth, err := s.newRecurrence(ctx, tx, a, sub, sub.Plan, sub.Period, sub.PriceCents, start)
	if err != nil {
		return nil, err
	}
	return &auth, nil
}
