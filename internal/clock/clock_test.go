package clock

import (
	"testing"
	"time"
)

func TestManualClockAdvance(t *testing.T) {
	start := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	c := NewManual(start)
	if !c.Now().Equal(start) {
		t.Fatalf("Now = %s", c.Now())
	}
	c.Advance(36 * time.Hour)
	if want := start.Add(36 * time.Hour); !c.Now().Equal(want) {
		t.Fatalf("after Advance: %s, want %s", c.Now(), want)
	}
	other := time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)
	c.Set(other)
	if !c.Now().Equal(other) {
		t.Fatalf("after Set: %s", c.Now())
	}
	var _ Clock = c
	var _ Clock = Real{}
	var _ Clock = Fixed{T: start}
	if !(Fixed{T: start}).Now().Equal(start) {
		t.Fatal("Fixed")
	}
}
