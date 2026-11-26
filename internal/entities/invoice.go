package entities

import (
	"fmt"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// InvoiceStatus is where an invoice is.
type InvoiceStatus string

const (
	InvoiceOpen     InvoiceStatus = "open"
	InvoicePaid     InvoiceStatus = "paid"
	InvoiceCanceled InvoiceStatus = "canceled"
)

// Method is how an invoice is paid. A boleto carries a Pix QR too, so either pays a
// one-off invoice; an automatic invoice is only paid by the recurrence's debit.
type Method string

const (
	MethodPix       Method = "pix"
	MethodBoleto    Method = "boleto"
	MethodAutomatic Method = "automatic"
)

// ParseInvoiceMethod accepts the one-off methods, "pix" or "boleto".
func ParseInvoiceMethod(s string) (Method, error) {
	switch Method(s) {
	case MethodPix, MethodBoleto:
		return Method(s), nil
	}
	return "", fmt.Errorf("método inválido: %q (use pix ou boleto)", s)
}

// Invoice is what one period costs. It records the plan and period it pays for, so
// a payment knows what to activate.
type Invoice struct {
	ID             string
	ApplicationID  string
	SubscriptionID string
	Plan           utils.PlanCode
	Period         utils.Period
	AmountCents    utils.Cents
	Method         Method
	DueDate        time.Time
	PeriodStart    time.Time
	PeriodEnd      time.Time
	Status         InvoiceStatus
	BankChargeID   string
	PixCopyPaste   string // what the customer pays with, kept so the application can show it again
	BoletoLine     string
	BoletoURL      string
	PaidAt         *time.Time
	Retries        int        // Pix Automático: new attempts already requested
	FailedAt       *time.Time // Pix Automático: the last attempt failed and no retry is running
}

// MarkPaid records the payment. It is idempotent (false, nil when already paid). A
// canceled invoice that the bank says was paid is recorded too: money received is
// never ignored.
func (i *Invoice) MarkPaid(at time.Time) (bool, error) {
	if i.Status == InvoicePaid {
		return false, nil
	}
	i.Status = InvoicePaid
	i.PaidAt = &at
	i.FailedAt = nil
	return true, nil
}

// MarkFailed records a failed Pix Automático debit. Only once per attempt.
func (i *Invoice) MarkFailed(at time.Time) bool {
	if i.Method != MethodAutomatic || i.Status != InvoiceOpen || i.FailedAt != nil {
		return false
	}
	i.FailedAt = &at
	return true
}

func (i Invoice) retryWindowEnd() time.Time {
	return utils.AddDays(utils.LocalDate(i.DueDate), utils.AutoRetryWindowDays)
}

// NextRetryDate is the day after the failure, while retries remain and that day is
// inside the window after the due date.
func (i Invoice) NextRetryDate() (time.Time, bool) {
	if i.FailedAt == nil || i.Retries >= utils.AutoMaxRetries {
		return time.Time{}, false
	}
	next := utils.AddDays(utils.LocalDate(*i.FailedAt), 1)
	if next.After(i.retryWindowEnd()) {
		return time.Time{}, false
	}
	return next, true
}

// CanRetry says whether a new attempt may be requested now.
func (i Invoice) CanRetry(now time.Time) bool {
	next, ok := i.NextRetryDate()
	today := utils.LocalDate(now)
	return ok && !today.Before(next) && !today.After(i.retryWindowEnd())
}

// StartRetry records that a new attempt was requested.
func (i *Invoice) StartRetry(now time.Time) error {
	if !i.CanRetry(now) {
		return utils.ErrInvalidTransition
	}
	i.Retries++
	i.FailedAt = nil
	return nil
}

// RetriesExhausted says the failure can no longer be retried: no attempts left, or
// the window is over.
func (i Invoice) RetriesExhausted(now time.Time) bool {
	if i.FailedAt == nil || i.CanRetry(now) {
		return false
	}
	_, ok := i.NextRetryDate()
	return !ok || utils.LocalDate(now).After(i.retryWindowEnd())
}
