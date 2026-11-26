package unit

import (
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, utils.Manaus)
}

func TestNextDueDateClampsMonthEnd(t *testing.T) {
	cases := []struct {
		prev, want time.Time
	}{
		{date(2027, 1, 31), date(2027, 2, 28)},
		{date(2027, 2, 28), date(2027, 3, 31)},
		{date(2028, 1, 31), date(2028, 2, 29)},
	}
	for _, c := range cases {
		if got := utils.NextDueDate(c.prev, utils.PeriodMonthly, 31); !got.Equal(c.want) {
			t.Errorf("NextDueDate(%s) = %s, want %s", c.prev.Format("02/01/2006"), got.Format("02/01/2006"), c.want.Format("02/01/2006"))
		}
	}
}

func TestNextDueDateYearly(t *testing.T) {
	got := utils.NextDueDate(date(2028, 2, 29), utils.PeriodYearly, 29)
	if want := date(2029, 2, 28); !got.Equal(want) {
		t.Errorf("got %s, want %s", got.Format("02/01/2006"), want.Format("02/01/2006"))
	}
}

func TestDueDatesUseManausDate(t *testing.T) {
	got := utils.LocalDate(time.Date(2027, 3, 10, 3, 30, 0, 0, time.UTC))
	if want := date(2027, 3, 9); !got.Equal(want) {
		t.Errorf("LocalDate = %s, want %s", got, want)
	}
	if got.Hour() != 0 || got.Location() != utils.Manaus {
		t.Errorf("LocalDate should be midnight in Manaus, got %s", got)
	}
}

func TestAddDays(t *testing.T) {
	if got := utils.AddDays(date(2027, 2, 27), 2); !got.Equal(date(2027, 3, 1)) {
		t.Errorf("AddDays = %s", got)
	}
}
