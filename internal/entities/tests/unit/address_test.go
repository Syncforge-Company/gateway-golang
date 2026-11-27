package unit

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func validAddress() entities.Address {
	return entities.Address{Street: "Av. Djalma Batista", Number: "1200", Complement: "sala 3",
		District: "Chapada", City: "Manaus", State: "am", ZIP: "69050-010"}
}

func TestNewAddressNormalizes(t *testing.T) {
	in := validAddress()
	in.Street, in.City = "  Av. Djalma Batista ", " Manaus "
	a, err := entities.NewAddress(in)
	if err != nil {
		t.Fatal(err)
	}
	if a.ZIP != "69050010" || a.State != "AM" || a.Street != "Av. Djalma Batista" || a.City != "Manaus" {
		t.Fatalf("endereço = %+v", a)
	}
}

func TestNewAddressRejectsMissingOrInvalid(t *testing.T) {
	cases := map[string]func(*entities.Address){
		"sem logradouro":     func(a *entities.Address) { a.Street = " " },
		"sem cidade":         func(a *entities.Address) { a.City = "" },
		"sem UF":             func(a *entities.Address) { a.State = "" },
		"UF que não existe":  func(a *entities.Address) { a.State = "XX" },
		"sem CEP":            func(a *entities.Address) { a.ZIP = "" },
		"CEP curto":          func(a *entities.Address) { a.ZIP = "6905001" },
		"CEP com letras":     func(a *entities.Address) { a.ZIP = "69050-01A" },
		"logradouro enorme":  func(a *entities.Address) { a.Street = strings.Repeat("a", 101) },
		"número enorme":      func(a *entities.Address) { a.Number = strings.Repeat("1", 11) },
		"complemento enorme": func(a *entities.Address) { a.Complement = strings.Repeat("a", 31) },
		"bairro enorme":      func(a *entities.Address) { a.District = strings.Repeat("a", 61) },
		"cidade enorme":      func(a *entities.Address) { a.City = strings.Repeat("a", 61) },
	}
	for name, change := range cases {
		a := validAddress()
		change(&a)
		if _, err := entities.NewAddress(a); err == nil {
			t.Errorf("%s: aceitou", name)
		}
	}
}

func TestCheckoutWithoutAddressDoesNotOfferBoleto(t *testing.T) {
	noAddr := buyer // o comprador dos testes do checkout não tem endereço
	s, err := entities.NewCheckoutSession("app-1", noAddr, "plus", utils.PeriodYearly, 45000, nil,
		"https://app.example/ok", "https://app.example/plano", now0)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(s.Methods, entities.MethodBoleto) || !s.Allows(entities.MethodPix) || !s.Allows(entities.MethodAutomatic) {
		t.Fatalf("formas padrão sem endereço = %v", s.Methods)
	}

	_, err = entities.NewCheckoutSession("app-1", noAddr, "plus", utils.PeriodYearly, 45000,
		[]entities.Method{entities.MethodPix, entities.MethodBoleto}, "https://app.example/ok", "https://app.example/plano", now0)
	if !errors.Is(err, utils.ErrAddressRequired) {
		t.Fatalf("boleto pedido sem endereço: %v", err)
	}

	withAddr := buyer
	addr, _ := entities.NewAddress(validAddress())
	withAddr.Address = &addr
	s, err = entities.NewCheckoutSession("app-1", withAddr, "plus", utils.PeriodYearly, 45000, nil,
		"https://app.example/ok", "https://app.example/plano", now0)
	if err != nil || !s.Allows(entities.MethodBoleto) {
		t.Fatalf("com endereço: %v %v", s.Methods, err)
	}
}
