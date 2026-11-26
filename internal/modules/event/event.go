// O pacote event é o que o gateway conta às aplicações e aos e-mails: cada mudança de
// uma assinatura ou de uma fatura vira um Event no outbox, gravado na mesma transação
// da mudança.
package event

import (
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// Event é o que vai para o outbox e, de lá, para a aplicação e os e-mails.
// ApplicationID serve ao worker; a aplicação lê Application (o slug dela).
type Event struct {
	EventID       string               `json:"event_id"`
	Type          string               `json:"type"`
	OccurredAt    time.Time            `json:"occurred_at"`
	ApplicationID string               `json:"application_id"`
	Application   string               `json:"application"`
	CustomerRef   string               `json:"customer_ref"`
	Version       int64                `json:"version"`
	Subscription  SubscriptionSnapshot `json:"subscription"`
	Invoice       *InvoiceSnapshot     `json:"invoice,omitempty"`
}

// SubscriptionSnapshot é a assinatura como a aplicação a espelha.
type SubscriptionSnapshot struct {
	Status            string           `json:"status"`
	Plan              string           `json:"plan"`
	Period            string           `json:"period"`
	PriceCents        int64            `json:"price_cents"`
	CustomPrice       bool             `json:"custom_price"`
	CurrentPeriodEnd  *time.Time       `json:"current_period_end"`
	TrialEndsAt       *time.Time       `json:"trial_ends_at"`
	CancelAtPeriodEnd bool             `json:"cancel_at_period_end"`
	PayMethod         string           `json:"pay_method"`
	Autopay           *AutopaySnapshot `json:"autopay"`
}

// AutopaySnapshot é a autorização do Pix Automático da assinatura.
type AutopaySnapshot struct {
	Status       string    `json:"status"`
	FirstDueDate time.Time `json:"first_due_date"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// InvoiceSnapshot é uma fatura, com o que o cliente usa para pagar.
type InvoiceSnapshot struct {
	ID            string     `json:"id"`
	AmountCents   int64      `json:"amount_cents"`
	DueDate       time.Time  `json:"due_date"`
	Method        string     `json:"method"`
	Status        string     `json:"status"`
	BankChargeID  string     `json:"bank_charge_id,omitempty"`
	PixCopyPaste  string     `json:"pix_copy_paste,omitempty"`
	BoletoLine    string     `json:"boleto_line,omitempty"`
	BoletoURL     string     `json:"boleto_url,omitempty"`
	Retries       int        `json:"retries"`
	NextRetryDate *time.Time `json:"next_retry_date"`
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// SnapshotOf descreve uma assinatura para um evento ou uma resposta da API.
func SnapshotOf(sub entities.Subscription, autopay *entities.Recurrence) SubscriptionSnapshot {
	snap := SubscriptionSnapshot{
		Status: string(sub.Status), Plan: string(sub.Plan), Period: string(sub.Period), PriceCents: int64(sub.PriceCents),
		CustomPrice: sub.CustomPrice, CurrentPeriodEnd: timePtr(sub.CurrentPeriodEnd), TrialEndsAt: timePtr(sub.TrialEndsAt),
		CancelAtPeriodEnd: sub.CancelAtPeriodEnd, PayMethod: string(sub.PayMethod),
	}
	if autopay != nil {
		snap.Autopay = &AutopaySnapshot{Status: string(autopay.Status), FirstDueDate: autopay.FirstDueDate, ExpiresAt: autopay.ExpiresAt}
	}
	return snap
}

// InvoiceSnapshotOf descreve uma fatura para um evento ou uma resposta da API.
func InvoiceSnapshotOf(inv entities.Invoice) *InvoiceSnapshot {
	snap := &InvoiceSnapshot{ID: inv.ID, AmountCents: int64(inv.AmountCents), DueDate: inv.DueDate, Method: string(inv.Method),
		Status: string(inv.Status), BankChargeID: inv.BankChargeID, PixCopyPaste: inv.PixCopyPaste, BoletoLine: inv.BoletoLine, BoletoURL: inv.BoletoURL,
		Retries: inv.Retries}
	if next, ok := inv.NextRetryDate(); ok {
		snap.NextRetryDate = &next
	}
	return snap
}
