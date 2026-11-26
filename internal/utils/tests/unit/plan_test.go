package unit

import (
	"strings"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func TestParsePlanCode(t *testing.T) {
	cases := []struct {
		in string
		ok bool
	}{
		{"pro", true},
		{"plus", true},
		{"plus_anual-2", true},
		{"", false},
		{"Plus", false},
		{"-pro", false},
		{"pro plus", false},
		{strings.Repeat("a", 41), false},
		{strings.Repeat("a", 40), true},
	}
	for _, c := range cases {
		got, err := utils.ParsePlanCode(c.in)
		if c.ok && (err != nil || string(got) != c.in) {
			t.Errorf("ParsePlanCode(%q) = %q, %v; want ok", c.in, got, err)
		}
		if !c.ok && err == nil {
			t.Errorf("ParsePlanCode(%q) accepted, want error", c.in)
		}
	}
}

func TestParsePeriod(t *testing.T) {
	for _, ok := range []string{"monthly", "yearly"} {
		if _, err := utils.ParsePeriod(ok); err != nil {
			t.Errorf("ParsePeriod(%q) error = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "weekly", "Monthly"} {
		if _, err := utils.ParsePeriod(bad); err == nil {
			t.Errorf("ParsePeriod(%q) accepted", bad)
		}
	}
}
