package subscription

import (
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/server"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// O que a API lê e escreve: o JSON dos pedidos e das respostas.

type customerIn struct {
	Name     string            `json:"name"`
	Document string            `json:"document"`
	Email    string            `json:"email"`
	Address  *entities.Address `json:"address"` // opcional; o boleto exige
}

func (c customerIn) customer(ref string) (entities.Customer, error) {
	cust, err := entities.NewCustomer(ref, c.Name, c.Document, c.Email)
	if err == nil {
		cust, err = cust.WithAddress(c.Address)
	}
	return cust, server.WrapBad(err)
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
