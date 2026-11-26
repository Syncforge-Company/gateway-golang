// Package bank is the port to the bank: the application layer only knows the Provider
// interface. The simulated adapter serves development and tests; the Inter adapter
// comes in phases 2 and 3 without touching the application.
package bank

import (
	"context"
	"errors"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var (
	// ErrNotFound means the bank does not know the id.
	ErrNotFound = errors.New("banco: não encontrado")
	// ErrNotAuthorized means the recurrence is not authorized, so nothing can be scheduled.
	ErrNotAuthorized = errors.New("banco: recorrência não autorizada")
	// ErrOutsideWindow means the due date is outside the 2–10 days the regulation allows.
	ErrOutsideWindow = errors.New("banco: vencimento fora da antecedência permitida (2 a 10 dias)")
	// ErrRetryNotAllowed means no new attempt is allowed now.
	ErrRetryNotAllowed = errors.New("banco: nova tentativa não permitida")
)

// Payer is who pays.
type Payer struct {
	Name     string
	Document string
	Email    string
}

// ChargeRequest asks for a one-off charge (Pix with due date, or boleto with Pix).
type ChargeRequest struct {
	InvoiceID   string
	Amount      utils.Cents
	DueDate     time.Time
	Method      entities.Method
	Description string // carries the application's name, so the customer recognizes it
	Payer       Payer
}

// ChargeStatus is where a charge is at the bank.
type ChargeStatus string

const (
	ChargePending  ChargeStatus = "pending"
	ChargePaid     ChargeStatus = "paid"
	ChargeFailed   ChargeStatus = "failed" // Pix Automático debit failed
	ChargeCanceled ChargeStatus = "canceled"
)

// Charge is a charge as the bank sees it.
type Charge struct {
	ID            string
	Status        ChargeStatus
	Amount        utils.Cents
	PaidAt        *time.Time
	FailureReason string // insufficient_funds or canceled_by_payer
	PixCopyPaste  string
	BoletoLine    string
	BoletoURL     string
}

// RecurrenceRequest asks for a Pix Automático recurrence. RecurrenceID is ours: the
// bank uses it to never create two for the same request.
type RecurrenceRequest struct {
	RecurrenceID string
	Amount       utils.Cents
	Period       utils.Period
	FirstDueDate time.Time
	PayFirstNow  bool
	Description  string
	Payer        Payer
}

// BankRecurrenceStatus is where a recurrence is at the bank.
type BankRecurrenceStatus string

const (
	RecurrencePending    BankRecurrenceStatus = "pending"
	RecurrenceAuthorized BankRecurrenceStatus = "authorized"
	RecurrenceDeclined   BankRecurrenceStatus = "declined"
	RecurrenceRevoked    BankRecurrenceStatus = "revoked"
	RecurrenceCanceled   BankRecurrenceStatus = "canceled"
)

// Recurrence is a recurrence as the bank sees it. FirstChargeID exists only when the
// QR also pays the first period.
type Recurrence struct {
	ID              string
	Status          BankRecurrenceStatus
	AuthorizationQR string
	FirstChargeID   string
	ExpiresAt       time.Time
}

// ScheduleRequest schedules the debit of one period on an authorized recurrence.
type ScheduleRequest struct {
	RecurrenceID string
	InvoiceID    string
	Amount       utils.Cents
	DueDate      time.Time
}

// Provider is everything the gateway asks of a bank.
type Provider interface {
	CreateCharge(ctx context.Context, req ChargeRequest) (Charge, error)
	GetCharge(ctx context.Context, id string) (Charge, error)
	CancelCharge(ctx context.Context, id string) error

	CreateRecurrence(ctx context.Context, req RecurrenceRequest) (Recurrence, error)
	GetRecurrence(ctx context.Context, id string) (Recurrence, error)
	CancelRecurrence(ctx context.Context, id string) error
	ScheduleCharge(ctx context.Context, req ScheduleRequest) (Charge, error)
	RetryCharge(ctx context.Context, chargeID string) error
}
