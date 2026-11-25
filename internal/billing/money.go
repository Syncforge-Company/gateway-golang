// Package billing is the pure domain of the gateway: money, plans, periods, due
// dates and the life cycle of subscriptions, invoices and Pix Automático
// recurrences. No database, no HTTP, no global clock: "now" is always a parameter.
package billing

import (
	"fmt"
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
