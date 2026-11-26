// O pacote utils guarda o que dois ou mais módulos usam: os tipos compartilhados
// (dinheiro, plano, período, política), as funções de data, as constantes das regras do
// Pix Automático e os erros de negócio. Ele não importa nada do gateway, então qualquer
// pacote pode usá-lo.
package utils

import (
	"fmt"
	"regexp"
	"strings"
)

// Cents é um valor em centavos. Dinheiro nunca é float.
type Cents int64

// String formata em reais: 123456 → "R$ 1.234,56".
func (c Cents) String() string {
	sign := ""
	amount := int64(c)
	if amount < 0 {
		sign = "-"
		amount = -amount
	}
	reais := fmt.Sprintf("%d", amount/100)
	var grouped strings.Builder
	for i, r := range reais {
		if i > 0 && (len(reais)-i)%3 == 0 {
			grouped.WriteByte('.')
		}
		grouped.WriteRune(r)
	}
	return fmt.Sprintf("%sR$ %s,%02d", sign, grouped.String(), amount%100)
}

// PlanCode é um plano definido pela aplicação ("pro", "plus"). O gateway só confere o
// formato: a lista de planos é de cada aplicação.
type PlanCode string

var planCodeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// ParsePlanCode aceita até 40 caracteres entre a-z, 0-9, "-" e "_", começando por uma
// letra ou um dígito.
func ParsePlanCode(s string) (PlanCode, error) {
	if !planCodeRe.MatchString(s) {
		return "", fmt.Errorf("código de plano inválido: %q", s)
	}
	return PlanCode(s), nil
}
	
// Period é de quanto em quanto tempo a assinatura renova.
type Period string

const (
	PeriodMonthly Period = "monthly"
	PeriodYearly  Period = "yearly"
)

// ParsePeriod aceita "monthly" ou "yearly".
func ParsePeriod(s string) (Period, error) {
	switch Period(s) {
	case PeriodMonthly, PeriodYearly:
		return Period(s), nil
	}
	return "", fmt.Errorf("período inválido: %q (use monthly ou yearly)", s)
}

// Policy é a política de cobrança de uma aplicação: o padrão do gateway com as
// alterações da aplicação já aplicadas. As entidades nunca sabem de que aplicação ela veio.
type Policy struct {
	TrialDays         int
	InvoiceLeadDays   int
	GraceDays         int
	DueReminderDays   int
	TrialReminderDays []int
}
