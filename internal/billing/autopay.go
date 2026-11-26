package billing

import "time"

// Pix Automático rules from the Banco Central regulation, as known when this was
// written. To confirm against the guide and the Inter documentation in phase 3:
// https://www.bcb.gov.br/content/estabilidadefinanceira/pix/automatico/guia_pix_automatico.pdf
const (
	AutoLeadMinDays     = 2  // a charge must reach the bank at least 2 days before the due date
	AutoLeadMaxDays     = 10 // and at most 10 days before
	AutoMaxRetries      = 3  // new attempts after a failed debit
	AutoRetryWindowDays = 7  // all of them within 7 days after the due date
)

// Choices of the spec (not regulation).
const (
	AutoAuthorizationValidDays    = 7 // validity of the authorization QR in the simulated bank
	AutoAuthorizeOnlyMinTrialDays = 3 // with fewer trial days left, the QR pays the first period too
)

// AutopayStart says how a Pix Automático authorization begins: whether the QR also
// pays the first period now, when that period starts, and when the first automatic
// debit falls.
type AutopayStart struct {
	PayNow       bool
	PeriodStart  time.Time
	FirstAutoDue time.Time
}

// PlanAutopay decides how an authorization starts for this subscription now.
//   - In a trial with 3 or more days left, the QR only authorizes and the first debit
//     is on the trial's last day.
//   - With fewer days, there is no time to send the first charge with the minimum
//     lead: the QR pays the first period now, which still starts at the trial's end.
//   - Active (changing method or amount): only authorizes, from the next due date.
//   - Otherwise (no trial, trial over, past due, canceled): pays now, period from today.
func PlanAutopay(sub Subscription, period Period, now time.Time) AutopayStart {
	today := LocalDate(now)
	switch sub.Status {
	case StatusTrialing:
		end := LocalDate(sub.TrialEndsAt)
		if DaysBetween(today, end) >= AutoAuthorizeOnlyMinTrialDays {
			return AutopayStart{FirstAutoDue: end}
		}
		return AutopayStart{PayNow: true, PeriodStart: end, FirstAutoDue: NextDueDate(end, period, end.Day())}
	case StatusActive:
		return AutopayStart{FirstAutoDue: LocalDate(sub.CurrentPeriodEnd)}
	default:
		return AutopayStart{PayNow: true, PeriodStart: today, FirstAutoDue: NextDueDate(today, period, today.Day())}
	}
}
