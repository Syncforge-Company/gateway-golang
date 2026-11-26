package entities

import (
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// RecurrenceStatus is where a Pix Automático authorization is.
type RecurrenceStatus string

const (
	RecurrencePending    RecurrenceStatus = "pending"    // QR delivered, waiting for the customer
	RecurrenceAuthorized RecurrenceStatus = "authorized" // the customer authorized in the bank app
	RecurrenceDeclined   RecurrenceStatus = "declined"   // refused, or the QR expired
	RecurrenceRevoked    RecurrenceStatus = "revoked"    // the customer revoked it in the bank app
	RecurrenceCanceled   RecurrenceStatus = "canceled"   // the gateway canceled it
)

// Recurrence is a Pix Automático authorization for a fixed amount. A subscription has
// at most one live recurrence (pending or authorized).
type Recurrence struct {
	ID               string
	ApplicationID    string
	SubscriptionID   string
	BankRecurrenceID string
	Plan             utils.PlanCode
	Period           utils.Period
	AmountCents      utils.Cents
	FirstDueDate     time.Time
	PayFirstNow      bool // the same QR pays the first period and authorizes the next ones
	Status           RecurrenceStatus
	ExpiresAt        time.Time
	AuthorizedAt     *time.Time
	EndedAt          *time.Time
}

// Live reports whether the recurrence still counts: pending or authorized.
func (r Recurrence) Live() bool {
	return r.Status == RecurrencePending || r.Status == RecurrenceAuthorized
}

// move applies one transition. Repeating it is a no-op (false, nil), so a bank notice
// that arrives twice changes nothing.
func (r *Recurrence) move(to RecurrenceStatus, at time.Time, from ...RecurrenceStatus) (bool, error) {
	if r.Status == to {
		return false, nil
	}
	for _, f := range from {
		if r.Status == f {
			r.Status = to
			if to == RecurrenceAuthorized {
				r.AuthorizedAt = &at
			} else {
				r.EndedAt = &at
			}
			return true, nil
		}
	}
	return false, utils.ErrInvalidTransition
}

// Authorize records that the customer authorized.
func (r *Recurrence) Authorize(at time.Time) (bool, error) {
	return r.move(RecurrenceAuthorized, at, RecurrencePending)
}

// Decline records that the customer refused.
func (r *Recurrence) Decline(at time.Time) (bool, error) {
	return r.move(RecurrenceDeclined, at, RecurrencePending)
}

// Revoke records that the customer revoked an authorization in the bank app.
func (r *Recurrence) Revoke(at time.Time) (bool, error) {
	return r.move(RecurrenceRevoked, at, RecurrenceAuthorized)
}

// Cancel records that the gateway canceled the recurrence.
func (r *Recurrence) Cancel(at time.Time) (bool, error) {
	return r.move(RecurrenceCanceled, at, RecurrencePending, RecurrenceAuthorized)
}

// ExpireIfDue declines a pending recurrence whose QR is past its validity.
func (r *Recurrence) ExpireIfDue(now time.Time) bool {
	if r.Status != RecurrencePending || now.Before(r.ExpiresAt) {
		return false
	}
	changed, _ := r.Decline(now)
	return changed
}
