package unit

import (
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func TestCentsString(t *testing.T) {
	cases := []struct {
		in   utils.Cents
		want string
	}{
		{3000, "R$ 30,00"},
		{45000, "R$ 450,00"},
		{0, "R$ 0,00"},
		{123456, "R$ 1.234,56"},
		{5, "R$ 0,05"},
	}
	for _, c := range cases {
		if got := c.in.String(); got != c.want {
			t.Errorf("Cents(%d).String() = %q, want %q", c.in, got, c.want)
		}
	}
}
