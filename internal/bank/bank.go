// O pacote bank é a porta para o banco de pagamento: os casos de uso só conhecem a
// interface Provider. O adaptador simulado serve ao desenvolvimento e aos testes; o do
// Inter vem nas fases 2 e 3 sem mexer nos casos de uso.
package bank

import (
	"context"
	"errors"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var (
	// ErrNotFound quer dizer que o banco não conhece o id.
	ErrNotFound = errors.New("banco: não encontrado")
	// ErrNotAuthorized quer dizer que a recorrência não está autorizada, então nada pode ser agendado.
	ErrNotAuthorized = errors.New("banco: recorrência não autorizada")
	// ErrOutsideWindow quer dizer que o vencimento está fora dos 2 a 10 dias que o regulamento permite.
	ErrOutsideWindow = errors.New("banco: vencimento fora da antecedência permitida (2 a 10 dias)")
	// ErrRetryNotAllowed quer dizer que nenhuma nova tentativa é permitida agora.
	ErrRetryNotAllowed = errors.New("banco: nova tentativa não permitida")
	// ErrNotSupported quer dizer que este banco (ainda) não faz essa operação.
	ErrNotSupported = errors.New("banco: operação não suportada")
)

// Payer é quem paga.
type Payer struct {
	Name     string
	Document string
	Email    string
	Address  *entities.Address // o boleto exige; o Pix não
}

// ChargeRequest pede uma cobrança avulsa (Pix com vencimento, ou boleto com Pix).
// InvoiceID é nosso: o banco o usa para nunca criar duas cobranças para a mesma fatura,
// então repetir o pedido (depois de uma resposta perdida) devolve a mesma cobrança.
type ChargeRequest struct {
	InvoiceID   string
	Amount      utils.Cents
	DueDate     time.Time
	Method      entities.Method
	Description string // leva o nome da aplicação, para o cliente reconhecer
	Payer       Payer
}

// ChargeStatus é a situação de uma cobrança no banco.
type ChargeStatus string

const (
	ChargePending  ChargeStatus = "pending"
	ChargePaid     ChargeStatus = "paid"
	ChargeFailed   ChargeStatus = "failed" // o débito do Pix Automático falhou
	ChargeCanceled ChargeStatus = "canceled"
)

// Charge é uma cobrança como o banco a vê.
type Charge struct {
	ID            string
	Status        ChargeStatus
	Amount        utils.Cents
	PaidAt        *time.Time
	FailureReason string // insufficient_funds ou canceled_by_payer
	PixCopyPaste  string
	BoletoLine    string
	BoletoURL     string
}

// RecurrenceRequest pede uma recorrência do Pix Automático. RecurrenceID é nosso: o
// banco o usa para nunca criar duas para o mesmo pedido.
type RecurrenceRequest struct {
	RecurrenceID string
	Amount       utils.Cents
	Period       utils.Period
	FirstDueDate time.Time
	PayFirstNow  bool
	Description  string
	Payer        Payer
}

// BankRecurrenceStatus é a situação de uma recorrência no banco.
type BankRecurrenceStatus string

const (
	RecurrencePending    BankRecurrenceStatus = "pending"
	RecurrenceAuthorized BankRecurrenceStatus = "authorized"
	RecurrenceDeclined   BankRecurrenceStatus = "declined"
	RecurrenceRevoked    BankRecurrenceStatus = "revoked"
	RecurrenceCanceled   BankRecurrenceStatus = "canceled"
)

// Recurrence é uma recorrência como o banco a vê. FirstChargeID só existe quando o QR
// também paga o primeiro período.
type Recurrence struct {
	ID              string
	Status          BankRecurrenceStatus
	AuthorizationQR string
	FirstChargeID   string
	ExpiresAt       time.Time
}

// ScheduleRequest agenda o débito de um período numa recorrência autorizada.
type ScheduleRequest struct {
	RecurrenceID string
	InvoiceID    string
	Amount       utils.Cents
	DueDate      time.Time
}

// MethodSupporter é o banco que não faz todas as formas (o Inter, na etapa 1, sem o Pix
// Automático). O banco que não diz nada faz todas.
type MethodSupporter interface {
	Supports(m entities.Method) bool
}

// Supports diz se o banco faz a forma m.
func Supports(p Provider, m entities.Method) bool {
	if s, ok := p.(MethodSupporter); ok {
		return s.Supports(m)
	}
	return true
}

// Owner é o banco que reconhece os ids que ele emitiu. O banco que não diz nada responde
// por todos.
type Owner interface {
	Owns(id string) bool
}

// Owns diz se o id (de cobrança ou recorrência) foi emitido por este banco.
func Owns(p Provider, id string) bool {
	if o, ok := p.(Owner); ok {
		return o.Owns(id)
	}
	return true
}

// BoletoPDFer é o banco que entrega o PDF do boleto (o Inter não tem link público: o
// gateway serve o PDF em /boletos/<fatura>.pdf).
type BoletoPDFer interface {
	BoletoPDF(ctx context.Context, chargeID string) ([]byte, error)
}

// Provider é tudo o que o gateway pede a um banco.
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
