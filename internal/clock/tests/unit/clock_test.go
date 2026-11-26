package unit

import (
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
)

func TestManualClockAdvance(t *testing.T) {
	start := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	c := clock.NewManual(start)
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
	var _ clock.Clock = c
	var _ clock.Clock = clock.Real{}
	var _ clock.Clock = clock.Fixed{T: start}
	if !(clock.Fixed{T: start}).Now().Equal(start) {
		t.Fatal("Fixed")
	}
}
