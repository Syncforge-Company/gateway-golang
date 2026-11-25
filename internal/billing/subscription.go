package billing

import (
	"errors"
	"fmt"
	"time"
)

// Status is where a subscription is in its life cycle.
type Status string

const (
	StatusTrialing     Status = "trialing"
	StatusTrialExpired Status = "trial_expired"
	StatusActive       Status = "active"
	StatusPastDue      Status = "past_due"
	StatusCanceled     Status = "canceled"
)

var (
	// ErrInvalidTransition is returned when a change is not allowed from the current state.
	ErrInvalidTransition = errors.New("transição inválida")
	// ErrNoTrial is returned when the application's policy has no free trial.
	ErrNoTrial = errors.New("aplicação sem teste grátis")
)

// PayMethod is how a subscription pays each period.
type PayMethod string

const (
	PayAutomatic PayMethod = "automatic" // Pix Automático
	PayInvoice   PayMethod = "invoice"   // one-off invoice: Pix with due date or boleto
)

// ParsePayMethod accepts "automatic" or "invoice".
func ParsePayMethod(s string) (PayMethod, error) {
	switch PayMethod(s) {
	case PayAutomatic, PayInvoice:
		return PayMethod(s), nil
	}
	return "", fmt.Errorf("forma de pagamento inválida: %q (use automatic ou invoice)", s)
}

// Customer is who pays a subscription in an application. Ref is the id the
// application uses for it.
type Customer struct {
	Ref      string
	Name     string
	Document string
	Email    string
}

// Subscription is one customer's subscription in one application. Every method that
// changes something bumps Version, which serves optimistic locking and lets the
// application discard an event older than the last one it stored.
type Subscription struct {
	ID                string
	ApplicationID     string
	Customer          Customer
	Plan              PlanCode
	Period            Period
	PriceCents        Cents
	CustomPrice       bool
	Status            Status
	PayMethod         PayMethod
	TrialEndsAt       time.Time
	CurrentPeriodEnd  time.Time
	AnchorDay         int
	CancelAtPeriodEnd bool
	CanceledAt        *time.Time
	Version           int64
}

// NewTrial starts a free trial with the application's number of days.
func NewTrial(appID string, c Customer, plan PlanCode, now time.Time, pol Policy) (Subscription, error) {
	if pol.TrialDays == 0 {
		return Subscription{}, ErrNoTrial
	}
	return Subscription{
		ApplicationID: appID,
		Customer:      c,
		Plan:          plan,
		Period:        PeriodMonthly,
		Status:        StatusTrialing,
		PayMethod:     PayInvoice,
		TrialEndsAt:   AddDays(LocalDate(now), pol.TrialDays),
		Version:       1,
	}, nil
}

// NewWithoutTrial creates a subscription that starts straight at the payment: a
// "0-day trial", already over.
func NewWithoutTrial(appID string, c Customer, plan PlanCode, now time.Time) Subscription {
	return Subscription{
		ApplicationID: appID,
		Customer:      c,
		Plan:          plan,
		Period:        PeriodMonthly,
		Status:        StatusTrialExpired,
		PayMethod:     PayInvoice,
		TrialEndsAt:   LocalDate(now),
		Version:       1,
	}
}

func (s *Subscription) bump() { s.Version++ }

// ExpireTrial ends a trial whose last day has passed.
func (s *Subscription) ExpireTrial(now time.Time) error {
	if s.Status != StatusTrialing || now.Before(s.TrialEndsAt) {
		return ErrInvalidTransition
	}
	s.Status = StatusTrialExpired
	s.bump()
	return nil
}

// Activate starts a paid cycle. The period begins at periodStart (the payment day,
// or the end of the trial when the first Pix Automático payment came early), and the
// anchor day restarts from it: reassinar starts a new cycle.
func (s *Subscription) Activate(paidAt, periodStart time.Time, plan PlanCode, period Period, price Cents) error {
	switch s.Status {
	case StatusTrialing, StatusTrialExpired, StatusPastDue, StatusCanceled:
	default:
		return ErrInvalidTransition
	}
	start := LocalDate(periodStart)
	s.Status = StatusActive
	s.Plan, s.Period, s.PriceCents = plan, period, price
	s.AnchorDay = start.Day()
	s.CurrentPeriodEnd = NextDueDate(start, period, s.AnchorDay)
	s.CancelAtPeriodEnd = false
	s.CanceledAt = nil
	s.bump()
	return nil
}

// ActivateUntil activates a trialing subscription without payment, because the
// customer authorized Pix Automático: the first charge is on firstDue.
func (s *Subscription) ActivateUntil(firstDue time.Time, plan PlanCode, period Period, price Cents) error {
	if s.Status != StatusTrialing {
		return ErrInvalidTransition
	}
	due := LocalDate(firstDue)
	s.Status = StatusActive
	s.Plan, s.Period, s.PriceCents = plan, period, price
	s.AnchorDay = due.Day()
	s.CurrentPeriodEnd = due
	s.PayMethod = PayAutomatic
	s.bump()
	return nil
}

// Renew moves the period forward one cycle from the previous end.
func (s *Subscription) Renew(paidAt time.Time) error {
	if s.Status != StatusActive && s.Status != StatusPastDue {
		return ErrInvalidTransition
	}
	s.Status = StatusActive
	s.CurrentPeriodEnd = NextDueDate(s.CurrentPeriodEnd, s.Period, s.AnchorDay)
	s.bump()
	return nil
}

// MarkPastDue flags an active subscription whose invoice was not paid on time.
func (s *Subscription) MarkPastDue(now time.Time) error {
	if s.Status != StatusActive {
		return ErrInvalidTransition
	}
	s.Status = StatusPastDue
	s.bump()
	return nil
}

// CancelForNonPayment ends a past-due subscription.
func (s *Subscription) CancelForNonPayment(now time.Time) error {
	if s.Status != StatusPastDue {
		return ErrInvalidTransition
	}
	s.Status = StatusCanceled
	s.CanceledAt = &now
	s.bump()
	return nil
}

// RequestCancel ends the subscription at the end of the paid period.
func (s *Subscription) RequestCancel() error {
	if s.Status != StatusActive {
		return ErrInvalidTransition
	}
	if s.CancelAtPeriodEnd {
		return nil
	}
	s.CancelAtPeriodEnd = true
	s.bump()
	return nil
}

// EndPeriod cancels a subscription that asked to cancel once its period is over.
func (s *Subscription) EndPeriod(now time.Time) error {
	if !s.CancelAtPeriodEnd || s.Status == StatusCanceled || now.Before(s.CurrentPeriodEnd) {
		return ErrInvalidTransition
	}
	s.Status = StatusCanceled
	s.CanceledAt = &now
	s.bump()
	return nil
}

// SetCustomPrice marks a special price that holds on every renewal.
func (s *Subscription) SetCustomPrice(price Cents, period Period) {
	if s.CustomPrice && s.PriceCents == price && s.Period == period {
		return
	}
	s.PriceCents, s.Period, s.CustomPrice = price, period, true
	s.bump()
}

// SetPayMethod changes how the next periods are paid.
func (s *Subscription) SetPayMethod(m PayMethod) {
	if s.PayMethod == m {
		return
	}
	s.PayMethod = m
	s.bump()
}
