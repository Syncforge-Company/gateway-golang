package billing

import (
	"fmt"
	"regexp"
)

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
