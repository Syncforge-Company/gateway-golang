package entities

import (
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// RecurrenceStatus é a situação de uma autorização do Pix Automático.
type RecurrenceStatus string

const (
	RecurrencePending    RecurrenceStatus = "pending"    // QR entregue, esperando o cliente
	RecurrenceAuthorized RecurrenceStatus = "authorized" // o cliente autorizou no app do banco
	RecurrenceDeclined   RecurrenceStatus = "declined"   // recusada, ou o QR venceu
	RecurrenceRevoked    RecurrenceStatus = "revoked"    // o cliente revogou no app do banco
	RecurrenceCanceled   RecurrenceStatus = "canceled"   // o gateway cancelou
)

// Recurrence é uma autorização do Pix Automático com valor fixo. Uma assinatura tem no
// máximo uma recorrência viva (pendente ou autorizada).
type Recurrence struct {
	ID               string
	ApplicationID    string
	SubscriptionID   string
	BankRecurrenceID string
	Plan             utils.PlanCode
	Period           utils.Period
	AmountCents      utils.Cents
	FirstDueDate     time.Time
	PayFirstNow      bool // o mesmo QR paga o primeiro período e autoriza os próximos
	Status           RecurrenceStatus
	ExpiresAt        time.Time
	AuthorizedAt     *time.Time
	EndedAt          *time.Time
}

// Live diz se a recorrência ainda vale: pendente ou autorizada.
func (r Recurrence) Live() bool {
	return r.Status == RecurrencePending || r.Status == RecurrenceAuthorized
}

// move aplica uma transição. Repetir não faz nada (false, nil), então um aviso do
// banco que chega duas vezes não muda nada.
func (r *Recurrence) move(to RecurrenceStatus, at time.Time, from ...RecurrenceStatus) (bool, error) {
	if r.Status == to {
		return false, nil
	}
	for _, f := range from {
		if r.Status == f {
			r.Status = to
			if to == RecurrenceAuthorized {
				r.AuthorizedAt = &at
			} else {
				r.EndedAt = &at
			}
			return true, nil
		}
	}
	return false, utils.ErrInvalidTransition
}

// Authorize registra que o cliente autorizou.
func (r *Recurrence) Authorize(at time.Time) (bool, error) {
	return r.move(RecurrenceAuthorized, at, RecurrencePending)
}

// Decline registra que o cliente recusou.
func (r *Recurrence) Decline(at time.Time) (bool, error) {
	return r.move(RecurrenceDeclined, at, RecurrencePending)
}

// Revoke registra que o cliente revogou uma autorização no app do banco.
func (r *Recurrence) Revoke(at time.Time) (bool, error) {
	return r.move(RecurrenceRevoked, at, RecurrenceAuthorized)
}

// Cancel registra que o gateway cancelou a recorrência.
func (r *Recurrence) Cancel(at time.Time) (bool, error) {
	return r.move(RecurrenceCanceled, at, RecurrencePending, RecurrenceAuthorized)
}

// ExpireIfDue recusa uma recorrência pendente cujo QR passou da validade.
func (r *Recurrence) ExpireIfDue(now time.Time) bool {
	if r.Status != RecurrencePending || now.Before(r.ExpiresAt) {
		return false
	}
	changed, _ := r.Decline(now)
	return changed
}
