package entities

import (
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// AutopayStart diz como começa uma autorização do Pix Automático: se o QR também paga
// o primeiro período agora, quando esse período começa e quando cai o primeiro débito
// automático.
type AutopayStart struct {
	PayNow       bool
	PeriodStart  time.Time
	FirstAutoDue time.Time
}

// PlanAutopay decide como uma autorização começa para esta assinatura agora.
//   - No teste com 3 dias ou mais pela frente, o QR só autoriza e o primeiro débito cai
//     no último dia do teste.
//   - Com menos dias, não dá tempo de mandar a primeira cobrança com a antecedência
//     mínima: o QR paga o primeiro período agora, que continua começando no fim do teste.
//   - Ativa (trocando a forma ou o valor): só autoriza, a partir do próximo vencimento.
//   - Nos outros casos (sem teste, teste encerrado, em atraso, cancelada): paga agora,
//     com o período a partir de hoje.
func PlanAutopay(sub Subscription, period utils.Period, now time.Time) AutopayStart {
	today := utils.LocalDate(now)
	switch sub.Status {
	case StatusTrialing:
		end := utils.LocalDate(sub.TrialEndsAt)
		if utils.DaysBetween(today, end) >= utils.AutoAuthorizeOnlyMinTrialDays {
			return AutopayStart{FirstAutoDue: end}
		}
		return AutopayStart{PayNow: true, PeriodStart: end, FirstAutoDue: utils.NextDueDate(end, period, end.Day())}
	case StatusActive:
		return AutopayStart{FirstAutoDue: utils.LocalDate(sub.CurrentPeriodEnd)}
	default:
		return AutopayStart{PayNow: true, PeriodStart: today, FirstAutoDue: utils.NextDueDate(today, period, today.Day())}
	}
}
