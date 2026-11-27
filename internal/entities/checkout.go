package entities

import (
	"fmt"
	"slices"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// CheckoutValidity é quanto tempo o cliente tem para escolher a forma de pagamento.
const CheckoutValidity = 24 * time.Hour

// CheckoutStatus é a situação de uma sessão de checkout. Só open e pending são
// gravadas; completed e expired são calculadas na leitura, a partir do pagamento e da
// validade.
type CheckoutStatus string

const (
	CheckoutOpen      CheckoutStatus = "open"      // ainda sem forma de pagamento
	CheckoutPending   CheckoutStatus = "pending"   // forma escolhida, esperando o pagamento
	CheckoutCompleted CheckoutStatus = "completed" // pago, ou o Pix Automático autorizado
	CheckoutExpired   CheckoutStatus = "expired"   // venceu sem forma, ou o pagamento não vale mais
)

// CheckoutSession é o pedido de uma aplicação para o cliente pagar uma assinatura na
// tela de checkout. O plano e o preço vêm do backend da aplicação, nunca da tela.
type CheckoutSession struct {
	ID            string
	ApplicationID string
	Customer      Customer
	Plan          utils.PlanCode
	Period        utils.Period
	PriceCents    utils.Cents
	Methods       []Method // as formas que a tela oferece
	SuccessURL    string
	CancelURL     string
	Status        CheckoutStatus
	Method        Method // a forma escolhida
	InvoiceID     string // a fatura do pagamento (avulsa, ou a primeira do Pix Automático)
	RecurrenceID  string // a recorrência, quando a forma é o Pix Automático
	// O QR de autorização do Pix Automático e até quando ele vale, guardados para a
	// tela não precisar perguntar ao banco a cada consulta.
	AuthorizationQR        string
	AuthorizationExpiresAt *time.Time
	ExpiresAt              time.Time
	CreatedAt              time.Time
}

// AllMethods são as formas que um checkout pode oferecer.
var AllMethods = []Method{MethodPix, MethodBoleto, MethodAutomatic}

// NewCheckoutSession cria a sessão. Sem methods, oferece as três formas (o boleto só
// quando o cliente tem endereço). Boleto pedido sem endereço é utils.ErrAddressRequired.
func NewCheckoutSession(appID string, c Customer, plan utils.PlanCode, period utils.Period, price utils.Cents,
	methods []Method, successURL, cancelURL string, now time.Time) (CheckoutSession, error) {
	if price <= 0 {
		return CheckoutSession{}, fmt.Errorf("o preço precisa ser maior que zero")
	}
	if len(methods) == 0 {
		methods = AllMethods
		if c.Address == nil {
			methods = []Method{MethodPix, MethodAutomatic}
		}
	}
	if c.Address == nil && slices.Contains(methods, MethodBoleto) {
		return CheckoutSession{}, utils.ErrAddressRequired
	}
	var offered []Method
	for _, m := range methods {
		if !slices.Contains(AllMethods, m) {
			return CheckoutSession{}, fmt.Errorf("forma de pagamento inválida: %q (use pix, boleto ou automatic)", m)
		}
		if !slices.Contains(offered, m) {
			offered = append(offered, m)
		}
	}
	return CheckoutSession{
		ApplicationID: appID, Customer: c, Plan: plan, Period: period, PriceCents: price,
		Methods: offered, SuccessURL: successURL, CancelURL: cancelURL,
		Status: CheckoutOpen, ExpiresAt: now.Add(CheckoutValidity), CreatedAt: now,
	}, nil
}

// Allows diz se a sessão oferece a forma m.
func (s CheckoutSession) Allows(m Method) bool { return slices.Contains(s.Methods, m) }

// Expired diz se a sessão venceu sem forma de pagamento escolhida.
func (s CheckoutSession) Expired(now time.Time) bool {
	return s.Status == CheckoutOpen && now.After(s.ExpiresAt)
}

// Choose registra a forma de pagamento. again é true quando a mesma forma já estava
// escolhida: quem chamou só devolve o pagamento que já existe. A única troca permitida
// é do Pix Automático para Pix ou boleto; as outras dão utils.ErrInvalidTransition.
func (s *CheckoutSession) Choose(m Method, now time.Time) (again bool, err error) {
	if !s.Allows(m) {
		return false, utils.ErrMethodNotOffered
	}
	switch s.Status {
	case CheckoutOpen:
		if s.Expired(now) {
			return false, utils.ErrCheckoutExpired
		}
		s.Status, s.Method = CheckoutPending, m
		return false, nil
	case CheckoutPending:
		if m == s.Method {
			return true, nil
		}
		if s.Method == MethodAutomatic && m != MethodAutomatic {
			s.Method, s.RecurrenceID, s.AuthorizationQR, s.AuthorizationExpiresAt = m, "", "", nil
			return false, nil
		}
	}
	return false, utils.ErrInvalidTransition
}
