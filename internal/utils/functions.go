package utils

import (
	"crypto/rand"
	"fmt"
	"time"
)

// LocalDate returns midnight in Manaus of the day t falls on there.
func LocalDate(t time.Time) time.Time {
	l := t.In(Manaus)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, Manaus)
}

// AddDays moves a date by n calendar days (Manaus has no daylight saving time).
func AddDays(d time.Time, n int) time.Time {
	return d.AddDate(0, 0, n)
}

// NextDueDate is the due date after prev, at midnight in Manaus: one month or one
// year later, on anchorDay, limited to the last day of a shorter month. The anchor
// keeps a subscription that started on the 31st coming back to the 31st.
func NextDueDate(prev time.Time, p Period, anchorDay int) time.Time {
	l := LocalDate(prev)
	year, month := l.Year(), l.Month()
	if p == PeriodYearly {
		year++
	} else {
		month++
		if month > time.December {
			month = time.January
			year++
		}
	}
	day := anchorDay
	if last := daysIn(year, month); day > last {
		day = last
	}
	return time.Date(year, month, day, 0, 0, 0, 0, Manaus)
}

func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// DaysBetween counts calendar days in Manaus from the day of from to the day of to
// (negative when to is earlier).
func DaysBetween(from, to time.Time) int {
	a, b := LocalDate(from), LocalDate(to)
	ua := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	ub := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(ub.Sub(ua).Hours() / 24)
}

// NewUUID makes a version 4 UUID (event ids).
func NewUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
