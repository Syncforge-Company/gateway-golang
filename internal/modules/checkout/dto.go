package checkout

import (
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// O que a API lê e escreve: o JSON dos pedidos e das respostas (o contrato está em
// docs/checkout.md).

type customerIn struct {
	Ref      string            `json:"ref"`
	Name     string            `json:"name"`
	Document string            `json:"document"`
	Email    string            `json:"email"`
	Address  *entities.Address `json:"address"` // opcional; o boleto exige
}

type createIn struct {
	Customer   customerIn `json:"customer"`
	Plan       string     `json:"plan"`
	Period     string     `json:"period"`
	PriceCents int64      `json:"price_cents"`
	Methods    []string   `json:"methods"`
	SuccessURL string     `json:"success_url"`
	CancelURL  string     `json:"cancel_url"`
}

type createOut struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type payIn struct {
	Method string `json:"method"`
}

type applicationOut struct {
	Name string `json:"name"`
}

type customerOut struct {
	Name  string `json:"name"`
	Email string `json:"email"` // mascarado
}

type paymentOut struct {
	Method                 string     `json:"method"`
	PixCopyPaste           string     `json:"pix_copy_paste"`
	BoletoLine             string     `json:"boleto_line"`
	BoletoURL              string     `json:"boleto_url"`
	DueDate                *time.Time `json:"due_date"`
	AuthorizationExpiresAt *time.Time `json:"authorization_expires_at"`
}

type sessionOut struct {
	ID          string         `json:"id"`
	Status      string         `json:"status"`
	Application applicationOut `json:"application"`
	Customer    customerOut    `json:"customer"`
	Plan        string         `json:"plan"`
	Period      string         `json:"period"`
	PriceCents  int64          `json:"price_cents"`
	Price       string         `json:"price"`
	Methods     []string       `json:"methods"`
	ExpiresAt   time.Time      `json:"expires_at"`
	Payment     *paymentOut    `json:"payment"`
	SuccessURL  string         `json:"success_url"`
	CancelURL   string         `json:"cancel_url"`
}

func sessionOf(v View) sessionOut {
	s := v.Session
	out := sessionOut{
		ID: s.ID, Status: string(v.Status), Application: applicationOut{Name: v.ApplicationName},
		Customer: customerOut{Name: s.Customer.Name, Email: maskEmail(s.Customer.Email)},
		Plan:     string(s.Plan), Period: string(s.Period), PriceCents: int64(s.PriceCents), Price: s.PriceCents.String(),
		Methods: methodNames(s.Methods), ExpiresAt: s.ExpiresAt, SuccessURL: s.SuccessURL, CancelURL: s.CancelURL,
	}
	if p := v.Payment; p != nil {
		out.Payment = &paymentOut{Method: string(p.Method), PixCopyPaste: p.PixCopyPaste, BoletoLine: p.BoletoLine,
			BoletoURL: p.BoletoURL, DueDate: p.DueDate, AuthorizationExpiresAt: p.AuthorizationExpiresAt}
	}
	return out
}

func methodNames(ms []entities.Method) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = string(m)
	}
	return out
}
