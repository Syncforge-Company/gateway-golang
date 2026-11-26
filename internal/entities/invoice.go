package entities

import (
	"fmt"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// InvoiceStatus é a situação de uma fatura.
type InvoiceStatus string

const (
	InvoiceOpen     InvoiceStatus = "open"
	InvoicePaid     InvoiceStatus = "paid"
	InvoiceCanceled InvoiceStatus = "canceled"
)

// Method é como uma fatura é paga. O boleto também traz um QR do Pix, então qualquer
// um dos dois paga uma fatura avulsa; uma fatura automática só é paga pelo débito da
// recorrência.
type Method string

const (
	MethodPix       Method = "pix"
	MethodBoleto    Method = "boleto"
	MethodAutomatic Method = "automatic"
)

// ParseInvoiceMethod aceita os métodos avulsos, "pix" ou "boleto".
func ParseInvoiceMethod(s string) (Method, error) {
	switch Method(s) {
	case MethodPix, MethodBoleto:
		return Method(s), nil
	}
	return "", fmt.Errorf("método inválido: %q (use pix ou boleto)", s)
}

// Invoice é quanto custa um período. Ela guarda o plano e o período que paga, para o
// pagamento saber o que ativar.
type Invoice struct {
	ID             string
	ApplicationID  string
	SubscriptionID string
	Plan           utils.PlanCode
	Period         utils.Period
	AmountCents    utils.Cents
	Method         Method
	DueDate        time.Time
	PeriodStart    time.Time
	PeriodEnd      time.Time
	Status         InvoiceStatus
	BankChargeID   string
	PixCopyPaste   string // com o que o cliente paga, guardado para a aplicação poder mostrar de novo
	BoletoLine     string
	BoletoURL      string
	PaidAt         *time.Time
	Retries        int        // Pix Automático: novas tentativas já pedidas
	FailedAt       *time.Time // Pix Automático: a última tentativa falhou e nenhuma nova está em andamento
}

// MarkPaid registra o pagamento. É idempotente (false, nil quando já estava paga). Uma
// fatura cancelada que o banco diz que foi paga também é registrada: dinheiro recebido
// nunca é ignorado.
func (i *Invoice) MarkPaid(at time.Time) (bool, error) {
	if i.Status == InvoicePaid {
		return false, nil
	}
	i.Status = InvoicePaid
	i.PaidAt = &at
	i.FailedAt = nil
	return true, nil
}

// MarkFailed registra um débito do Pix Automático que falhou. Só uma vez por tentativa.
func (i *Invoice) MarkFailed(at time.Time) bool {
	if i.Method != MethodAutomatic || i.Status != InvoiceOpen || i.FailedAt != nil {
		return false
	}
	i.FailedAt = &at
	return true
}

func (i Invoice) retryWindowEnd() time.Time {
	return utils.AddDays(utils.LocalDate(i.DueDate), utils.AutoRetryWindowDays)
}

// NextRetryDate é o dia seguinte à falha, enquanto restam tentativas e esse dia está
// dentro da janela depois do vencimento.
func (i Invoice) NextRetryDate() (time.Time, bool) {
	if i.FailedAt == nil || i.Retries >= utils.AutoMaxRetries {
		return time.Time{}, false
	}
	next := utils.AddDays(utils.LocalDate(*i.FailedAt), 1)
	if next.After(i.retryWindowEnd()) {
		return time.Time{}, false
	}
	return next, true
}

// CanRetry diz se uma nova tentativa pode ser pedida agora.
func (i Invoice) CanRetry(now time.Time) bool {
	next, ok := i.NextRetryDate()
	today := utils.LocalDate(now)
	return ok && !today.Before(next) && !today.After(i.retryWindowEnd())
}

// StartRetry registra que uma nova tentativa foi pedida.
func (i *Invoice) StartRetry(now time.Time) error {
	if !i.CanRetry(now) {
		return utils.ErrInvalidTransition
	}
	i.Retries++
	i.FailedAt = nil
	return nil
}

// RetriesExhausted diz que a falha não pode mais ser tentada de novo: acabaram as
// tentativas ou a janela terminou.
func (i Invoice) RetriesExhausted(now time.Time) bool {
	if i.FailedAt == nil || i.CanRetry(now) {
		return false
	}
	_, ok := i.NextRetryDate()
	return !ok || utils.LocalDate(now).After(i.retryWindowEnd())
}
