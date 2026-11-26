package subscription

import (
	"net/mail"
	"strings"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/server"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// O que a API lê e escreve: o JSON dos pedidos e das respostas.

type customerIn struct {
	Name     string `json:"name"`
	Document string `json:"document"`
	Email    string `json:"email"`
}

func (c customerIn) customer(ref string) (entities.Customer, error) {
	if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Document) == "" {
		return entities.Customer{}, server.BadRequest("customer precisa de name, document e email")
	}
	// O e-mail vai para os cabeçalhos do e-mail: só um endereço simples, sem nada em volta
	// (sem quebra de linha, nome de exibição ou lista).
	if addr, err := mail.ParseAddress(c.Email); err != nil || addr.Address != c.Email || addr.Name != "" {
		return entities.Customer{}, server.BadRequest("customer.email precisa ser um endereço de e-mail simples")
	}
	return entities.Customer{Ref: ref, Name: c.Name, Document: c.Document, Email: c.Email}, nil
}

func planPeriod(plan, period string) (utils.PlanCode, utils.Period, error) {
	p, err := utils.ParsePlanCode(plan)
	if err != nil {
		return "", "", server.BadRequest(err.Error())
	}
	per, err := utils.ParsePeriod(period)
	if err != nil {
		return "", "", server.BadRequest(err.Error())
	}
	return p, per, nil
}

type authorizationOut struct {
	QR           string                 `json:"qr"`
	ExpiresAt    time.Time              `json:"expires_at"`
	FirstDueDate time.Time              `json:"first_due_date"`
	PayFirstNow  bool                   `json:"pay_first_now"`
	FirstInvoice *event.InvoiceSnapshot `json:"first_invoice"`
}

func authorizationOf(a autopay.Authorization) authorizationOut {
	out := authorizationOut{QR: a.QR, ExpiresAt: a.ExpiresAt, FirstDueDate: a.Recurrence.FirstDueDate, PayFirstNow: a.Recurrence.PayFirstNow}
	if a.FirstInvoice != nil {
		out.FirstInvoice = event.InvoiceSnapshotOf(*a.FirstInvoice)
	}
	return out
}
