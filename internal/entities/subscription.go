package entities

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Status é onde a assinatura está no seu ciclo de vida.
type Status string

const (
	StatusTrialing     Status = "trialing"
	StatusTrialExpired Status = "trial_expired"
	StatusActive       Status = "active"
	StatusPastDue      Status = "past_due"
	StatusCanceled     Status = "canceled"
)

// PayMethod é como a assinatura paga cada período.
type PayMethod string

const (
	PayAutomatic PayMethod = "automatic" // Pix Automático
	PayInvoice   PayMethod = "invoice"   // fatura avulsa: Pix com vencimento ou boleto
)

// ParsePayMethod aceita "automatic" ou "invoice".
func ParsePayMethod(s string) (PayMethod, error) {
	switch PayMethod(s) {
	case PayAutomatic, PayInvoice:
		return PayMethod(s), nil
	}
	return "", fmt.Errorf("forma de pagamento inválida: %q (use automatic ou invoice)", s)
}

// Customer é quem paga uma assinatura numa aplicação. Ref é o id que a aplicação usa
// para ele.
type Customer struct {
	Ref      string
	Name     string
	Document string
	Email    string
	Address  *Address // opcional; o boleto exige
}

// NewCustomer confere os dados do cliente que a aplicação manda. O e-mail vai para os
// cabeçalhos do e-mail: só um endereço simples, sem nada em volta (sem quebra de linha,
// nome de exibição ou lista).
func NewCustomer(ref, name, document, email string) (Customer, error) {
	if strings.TrimSpace(ref) == "" {
		return Customer{}, errors.New("customer precisa de ref")
	}
	if strings.TrimSpace(name) == "" || strings.TrimSpace(document) == "" {
		return Customer{}, errors.New("customer precisa de name, document e email")
	}
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email || addr.Name != "" {
		return Customer{}, errors.New("customer.email precisa ser um endereço de e-mail simples")
	}
	return Customer{Ref: ref, Name: name, Document: document, Email: email}, nil
}

// Subscription é a assinatura de um cliente numa aplicação. Todo método que muda algo
// sobe a Version, que serve à trava otimista e deixa a aplicação descartar um evento
// mais velho do que o último que ela guardou.
type Subscription struct {
	ID                string
	ApplicationID     string
	Customer          Customer
	Plan              utils.PlanCode
	Period            utils.Period
	PriceCents        utils.Cents
	CustomPrice       bool
	Status            Status
	PayMethod         PayMethod
	TrialEndsAt       time.Time
	CurrentPeriodEnd  time.Time
	AnchorDay         int
	CancelAtPeriodEnd bool
	CanceledAt        *time.Time
	Version           int64
}

// NewTrial começa um teste grátis com o número de dias da aplicação.
func NewTrial(appID string, c Customer, plan utils.PlanCode, now time.Time, pol utils.Policy) (Subscription, error) {
	if pol.TrialDays == 0 {
		return Subscription{}, utils.ErrNoTrial
	}
	return Subscription{
		ApplicationID: appID,
		Customer:      c,
		Plan:          plan,
		Period:        utils.PeriodMonthly,
		Status:        StatusTrialing,
		PayMethod:     PayInvoice,
		TrialEndsAt:   utils.AddDays(utils.LocalDate(now), pol.TrialDays),
		Version:       1,
	}, nil
}

// NewWithoutTrial cria uma assinatura que começa direto no pagamento: um "teste de 0
// dias", já encerrado.
func NewWithoutTrial(appID string, c Customer, plan utils.PlanCode, now time.Time) Subscription {
	return Subscription{
		ApplicationID: appID,
		Customer:      c,
		Plan:          plan,
		Period:        utils.PeriodMonthly,
		Status:        StatusTrialExpired,
		PayMethod:     PayInvoice,
		TrialEndsAt:   utils.LocalDate(now),
		Version:       1,
	}
}

func (s *Subscription) bump() { s.Version++ }

// ExpireTrial encerra um teste cujo último dia já passou.
func (s *Subscription) ExpireTrial(now time.Time) error {
	if s.Status != StatusTrialing || now.Before(s.TrialEndsAt) {
		return utils.ErrInvalidTransition
	}
	s.Status = StatusTrialExpired
	s.bump()
	return nil
}

// Activate começa um ciclo pago. O período começa em periodStart (o dia do pagamento,
// ou o fim do teste quando o primeiro pagamento do Pix Automático veio antes), e o dia
// âncora recomeça dele: reassinar começa um ciclo novo.
func (s *Subscription) Activate(paidAt, periodStart time.Time, plan utils.PlanCode, period utils.Period, price utils.Cents) error {
	switch s.Status {
	case StatusTrialing, StatusTrialExpired, StatusPastDue, StatusCanceled:
	default:
		return utils.ErrInvalidTransition
	}
	start := utils.LocalDate(periodStart)
	s.Status = StatusActive
	s.Plan, s.Period, s.PriceCents = plan, period, price
	s.AnchorDay = start.Day()
	s.CurrentPeriodEnd = utils.NextDueDate(start, period, s.AnchorDay)
	s.CancelAtPeriodEnd = false
	s.CanceledAt = nil
	s.bump()
	return nil
}

// PaidPeriodStart é quando começa o período de quem paga agora: no fim do teste, enquanto
// ele corre (pagar antes não tira os dias que faltam), ou hoje.
func PaidPeriodStart(sub Subscription, now time.Time) time.Time {
	today := utils.LocalDate(now)
	if end := utils.LocalDate(sub.TrialEndsAt); sub.Status == StatusTrialing && end.After(today) {
		return end
	}
	return today
}

// ActivateUntil ativa uma assinatura em teste sem pagamento, porque o cliente
// autorizou o Pix Automático: a primeira cobrança é em firstDue.
func (s *Subscription) ActivateUntil(firstDue time.Time, plan utils.PlanCode, period utils.Period, price utils.Cents) error {
	if s.Status != StatusTrialing {
		return utils.ErrInvalidTransition
	}
	due := utils.LocalDate(firstDue)
	s.Status = StatusActive
	s.Plan, s.Period, s.PriceCents = plan, period, price
	s.AnchorDay = due.Day()
	s.CurrentPeriodEnd = due
	s.PayMethod = PayAutomatic
	s.bump()
	return nil
}

// Renew avança o período um ciclo a partir do fim anterior.
func (s *Subscription) Renew(paidAt time.Time) error {
	if s.Status != StatusActive && s.Status != StatusPastDue {
		return utils.ErrInvalidTransition
	}
	s.Status = StatusActive
	s.CurrentPeriodEnd = utils.NextDueDate(s.CurrentPeriodEnd, s.Period, s.AnchorDay)
	s.bump()
	return nil
}

// MarkPastDue marca como em atraso uma assinatura ativa cuja fatura não foi paga a tempo.
func (s *Subscription) MarkPastDue(now time.Time) error {
	if s.Status != StatusActive {
		return utils.ErrInvalidTransition
	}
	s.Status = StatusPastDue
	s.bump()
	return nil
}

// CancelForNonPayment encerra uma assinatura em atraso.
func (s *Subscription) CancelForNonPayment(now time.Time) error {
	if s.Status != StatusPastDue {
		return utils.ErrInvalidTransition
	}
	s.Status = StatusCanceled
	s.CanceledAt = &now
	s.bump()
	return nil
}

// RequestCancel encerra a assinatura no fim do período pago.
func (s *Subscription) RequestCancel() error {
	if s.Status != StatusActive {
		return utils.ErrInvalidTransition
	}
	if s.CancelAtPeriodEnd {
		return nil
	}
	s.CancelAtPeriodEnd = true
	s.bump()
	return nil
}

// EndPeriod cancela uma assinatura que pediu o cancelamento, quando o período acaba.
func (s *Subscription) EndPeriod(now time.Time) error {
	if !s.CancelAtPeriodEnd || s.Status == StatusCanceled || now.Before(s.CurrentPeriodEnd) {
		return utils.ErrInvalidTransition
	}
	s.Status = StatusCanceled
	s.CanceledAt = &now
	s.bump()
	return nil
}

// SetCustomPrice marca um preço especial que vale em toda renovação.
func (s *Subscription) SetCustomPrice(price utils.Cents, period utils.Period) {
	if s.CustomPrice && s.PriceCents == price && s.Period == period {
		return
	}
	s.PriceCents, s.Period, s.CustomPrice = price, period, true
	s.bump()
}

// SetPayMethod muda como os próximos períodos são pagos.
func (s *Subscription) SetPayMethod(m PayMethod) {
	if s.PayMethod == m {
		return
	}
	s.PayMethod = m
	s.bump()
}
