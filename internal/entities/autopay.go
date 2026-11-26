package entities

import (
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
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
func PlanAutopay(sub Subscription, period utils.Period, now time.Time) AutopayStart {
	today := utils.LocalDate(now)
	switch sub.Status {
	case StatusTrialing:
		end := utils.LocalDate(sub.TrialEndsAt)
		if utils.DaysBetween(today, end) >= utils.AutoAuthorizeOnlyMinTrialDays {
			return AutopayStart{FirstAutoDue: end}
		}
		return AutopayStart{PayNow: true, PeriodStart: end, FirstAutoDue: utils.NextDueDate(end, period, end.Day())}
	case StatusActive:
		return AutopayStart{FirstAutoDue: utils.LocalDate(sub.CurrentPeriodEnd)}
	default:
		return AutopayStart{PayNow: true, PeriodStart: today, FirstAutoDue: utils.NextDueDate(today, period, today.Day())}
	}
}
