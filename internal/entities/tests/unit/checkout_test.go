package unit

import (
	"errors"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var (
	now0  = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	buyer = entities.Customer{Ref: "42", Name: "Loja Exemplo", Document: "12345678000190", Email: "financeiro@loja.example"}
)

// newSession abre uma sessão de um comprador com endereço (o boleto exige).
func newSession(t *testing.T, methods []entities.Method) entities.CheckoutSession {
	t.Helper()
	c := buyer
	addr, err := entities.NewAddress(validAddress())
	if err != nil {
		t.Fatal(err)
	}
	c.Address = &addr
	s, err := entities.NewCheckoutSession("app-1", c, "plus", utils.PeriodYearly, 45000, methods,
		"https://app.example/ok", "https://app.example/plano", now0)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNewCheckoutSessionDefaults(t *testing.T) {
	s := newSession(t, nil)
	if s.Status != entities.CheckoutOpen || !s.ExpiresAt.Equal(now0.Add(entities.CheckoutValidity)) {
		t.Fatalf("sessão nova = %+v", s)
	}
	if len(s.Methods) != 3 || !s.Allows(entities.MethodPix) || !s.Allows(entities.MethodBoleto) || !s.Allows(entities.MethodAutomatic) {
		t.Fatalf("formas padrão = %v", s.Methods)
	}
}

func TestNewCheckoutSessionRejectsBadInput(t *testing.T) {
	cases := map[string]func() error{
		"preço zero": func() error {
			_, err := entities.NewCheckoutSession("app-1", buyer, "plus", utils.PeriodMonthly, 0, nil, "https://a/ok", "https://a/x", now0)
			return err
		},
		"forma desconhecida": func() error {
			_, err := entities.NewCheckoutSession("app-1", buyer, "plus", utils.PeriodMonthly, 6000, []entities.Method{"cartao"}, "https://a/ok", "https://a/x", now0)
			return err
		},
	}
	for name, fn := range cases {
		if fn() == nil {
			t.Errorf("%s: aceitou", name)
		}
	}
}

func TestChooseMovesToPending(t *testing.T) {
	s := newSession(t, nil)
	again, err := s.Choose(entities.MethodPix, now0.Add(time.Hour))
	if err != nil || again || s.Status != entities.CheckoutPending || s.Method != entities.MethodPix {
		t.Fatalf("Choose = %v %v, sessão %+v", again, err, s)
	}
	// a mesma forma de novo devolve o mesmo pagamento
	if again, err := s.Choose(entities.MethodPix, now0.Add(2*time.Hour)); err != nil || !again {
		t.Fatalf("mesma forma: %v %v", again, err)
	}
}

func TestChooseRules(t *testing.T) {
	s := newSession(t, []entities.Method{entities.MethodPix})
	if _, err := s.Choose(entities.MethodBoleto, now0); !errors.Is(err, utils.ErrMethodNotOffered) {
		t.Fatalf("forma não oferecida: %v", err)
	}
	s = newSession(t, nil)
	if _, err := s.Choose(entities.MethodPix, now0.Add(entities.CheckoutValidity+time.Second)); !errors.Is(err, utils.ErrCheckoutExpired) {
		t.Fatalf("sessão vencida: %v", err)
	}
	// do Pix Automático para Pix: permitido
	s = newSession(t, nil)
	_, _ = s.Choose(entities.MethodAutomatic, now0)
	if again, err := s.Choose(entities.MethodPix, now0); err != nil || again || s.Method != entities.MethodPix {
		t.Fatalf("automático → pix: %v %v %+v", again, err, s)
	}
	// do Pix para o Pix Automático (ou para boleto): recusado
	if _, err := s.Choose(entities.MethodAutomatic, now0); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Fatalf("pix → automático: %v", err)
	}
	if _, err := s.Choose(entities.MethodBoleto, now0); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Fatalf("pix → boleto: %v", err)
	}
}

func TestCheckReturnURL(t *testing.T) {
	a := entities.Application{PanelURL: "https://app.example/painel"}
	ok := []string{"https://app.example/plano?checkout=ok", "https://app.example"}
	for _, u := range ok {
		if err := a.CheckReturnURL(u, "prod"); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	bad := []string{"https://golpe.example/plano", "http://app.example/plano", "https://app.example.golpe.example/", "javascript:alert(1)", ""}
	for _, u := range bad {
		if err := a.CheckReturnURL(u, "prod"); err == nil {
			t.Errorf("%s: aceitou", u)
		}
	}
	local := entities.Application{PanelURL: "http://localhost:8000"}
	if err := local.CheckReturnURL("http://localhost:8000/plano", "dev"); err != nil {
		t.Errorf("localhost em dev: %v", err)
	}
	if err := local.CheckReturnURL("http://localhost:8000/plano", "prod"); err == nil {
		t.Error("http aceito em prod")
	}
}
