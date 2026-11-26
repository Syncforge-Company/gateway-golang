// Package utils holds what two or more modules use: the shared types (money, plan,
// period, policy), the date functions, the constants of the Pix Automático rules and
// the business errors. It imports nothing from the gateway, so every package can use it.
package utils

import (
	"fmt"
	"regexp"
	"strings"
)

// Cents is an amount of money in centavos. Money is never a float.
type Cents int64

// String formats as Brazilian reais: 123456 → "R$ 1.234,56".
func (c Cents) String() string {
	sign := ""
	v := int64(c)
	if v < 0 {
		sign = "-"
		v = -v
	}
	reais := fmt.Sprintf("%d", v/100)
	var b strings.Builder
	for i, r := range reais {
		if i > 0 && (len(reais)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("%sR$ %s,%02d", sign, b.String(), v%100)
}

// PlanCode is a plan defined by the application ("pro", "plus"). The gateway only
// checks its format: the list of plans belongs to each application.
type PlanCode string

var planCodeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// ParsePlanCode accepts up to 40 characters of a-z, 0-9, "-" and "_", starting with
// a letter or digit.
func ParsePlanCode(s string) (PlanCode, error) {
	if !planCodeRe.MatchString(s) {
		return "", fmt.Errorf("código de plano inválido: %q", s)
	}
	return PlanCode(s), nil
}

// Period is how often a subscription renews.
type Period string

const (
	PeriodMonthly Period = "monthly"
	PeriodYearly  Period = "yearly"
)

// ParsePeriod accepts "monthly" or "yearly".
func ParsePeriod(s string) (Period, error) {
	switch Period(s) {
	case PeriodMonthly, PeriodYearly:
		return Period(s), nil
	}
	return "", fmt.Errorf("período inválido: %q (use monthly ou yearly)", s)
}

// Policy is the billing policy of one application: the gateway's defaults with the
// application's overrides already applied. The domain never knows which application
// it came from.
type Policy struct {
	TrialDays         int
	InvoiceLeadDays   int
	GraceDays         int
	DueReminderDays   int
	TrialReminderDays []int
}
