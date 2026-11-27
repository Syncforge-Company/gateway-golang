package entities

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Address é o endereço do cliente. É opcional, mas o boleto exige: o banco imprime o
// endereço do pagador no título. Os limites são os do boleto (os mais apertados).
type Address struct {
	Street     string `json:"street"`
	Number     string `json:"number,omitempty"`
	Complement string `json:"complement,omitempty"`
	District   string `json:"district,omitempty"`
	City       string `json:"city"`
	State      string `json:"state"` // UF, duas letras maiúsculas
	ZIP        string `json:"zip"`   // CEP, só os 8 dígitos
}

var states = []string{"AC", "AL", "AP", "AM", "BA", "CE", "DF", "ES", "GO", "MA", "MT", "MS", "MG", "PA",
	"PB", "PR", "PE", "PI", "RJ", "RN", "RS", "RO", "RR", "SC", "SP", "SE", "TO"}

// WithAddress devolve o cliente com o endereço conferido (NewAddress); sem endereço
// (nil), o cliente volta como está.
func (c Customer) WithAddress(a *Address) (Customer, error) {
	if a == nil {
		return c, nil
	}
	addr, err := NewAddress(*a)
	if err != nil {
		return Customer{}, err
	}
	c.Address = &addr
	return c, nil
}

// NewAddress confere e normaliza o endereço: tira os espaços das pontas, deixa a UF em
// maiúsculas e o CEP só com os dígitos ("69050-010" vira "69050010").
func NewAddress(in Address) (Address, error) {
	a := Address{
		Street: strings.TrimSpace(in.Street), Number: strings.TrimSpace(in.Number),
		Complement: strings.TrimSpace(in.Complement), District: strings.TrimSpace(in.District),
		City: strings.TrimSpace(in.City), State: strings.ToUpper(strings.TrimSpace(in.State)),
		ZIP: strings.ReplaceAll(strings.TrimSpace(in.ZIP), "-", ""),
	}
	var errs []error
	for _, f := range []struct {
		name, value string
		required    bool
		max         int
	}{
		{"street", a.Street, true, 100}, {"number", a.Number, false, 10}, {"complement", a.Complement, false, 30},
		{"district", a.District, false, 60}, {"city", a.City, true, 60},
	} {
		switch n := utf8.RuneCountInString(f.value); {
		case f.required && n == 0:
			errs = append(errs, fmt.Errorf("address.%s é obrigatório", f.name))
		case n > f.max:
			errs = append(errs, fmt.Errorf("address.%s tem no máximo %d caracteres", f.name, f.max))
		}
	}
	if !slices.Contains(states, a.State) {
		errs = append(errs, errors.New("address.state precisa ser uma UF (ex.: AM)"))
	}
	if len(a.ZIP) != 8 || strings.Trim(a.ZIP, "0123456789") != "" {
		errs = append(errs, errors.New("address.zip precisa ser um CEP com 8 dígitos"))
	}
	if len(errs) > 0 {
		return Address{}, errors.Join(errs...)
	}
	return a, nil
}
