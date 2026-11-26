package entities

import (
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func TestPlanAutopay(t *testing.T) {
	trial := func(endsAt time.Time) Subscription {
		return Subscription{Status: StatusTrialing, TrialEndsAt: endsAt}
	}
	active := Subscription{Status: StatusActive, CurrentPeriodEnd: date(2027, 4, 15)}
	expired := Subscription{Status: StatusTrialExpired}

	cases := []struct {
		name string
		sub  Subscription
		now  time.Time
		want AutopayStart
	}{
		{"trial with 5 days left", trial(date(2027, 3, 15)), noonManaus(2027, 3, 10),
			AutopayStart{PayNow: false, FirstAutoDue: date(2027, 3, 15)}},
		{"trial with 3 days left", trial(date(2027, 3, 15)), noonManaus(2027, 3, 12),
			AutopayStart{PayNow: false, FirstAutoDue: date(2027, 3, 15)}},
		{"trial with 2 days left", trial(date(2027, 3, 15)), noonManaus(2027, 3, 13),
			AutopayStart{PayNow: true, PeriodStart: date(2027, 3, 15), FirstAutoDue: date(2027, 4, 15)}},
		{"active", active, noonManaus(2027, 4, 1),
			AutopayStart{PayNow: false, FirstAutoDue: date(2027, 4, 15)}},
		{"trial expired", expired, noonManaus(2027, 3, 31),
			AutopayStart{PayNow: true, PeriodStart: date(2027, 3, 31), FirstAutoDue: date(2027, 4, 30)}},
	}
	for _, c := range cases {
		got := PlanAutopay(c.sub, utils.PeriodMonthly, c.now)
		if got.PayNow != c.want.PayNow || !got.PeriodStart.Equal(c.want.PeriodStart) || !got.FirstAutoDue.Equal(c.want.FirstAutoDue) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestDaysBetween(t *testing.T) {
	if got := utils.DaysBetween(noonManaus(2027, 3, 10), date(2027, 3, 15)); got != 5 {
		t.Errorf("DaysBetween = %d, want 5", got)
	}
	if got := utils.DaysBetween(noonManaus(2027, 2, 27), date(2027, 3, 1)); got != 2 {
		t.Errorf("DaysBetween across February = %d, want 2", got)
	}
	if got := utils.DaysBetween(noonManaus(2027, 3, 15), date(2027, 3, 14)); got != -1 {
		t.Errorf("DaysBetween backwards = %d, want -1", got)
	}
}
