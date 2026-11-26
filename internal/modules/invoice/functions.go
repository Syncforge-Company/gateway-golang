package invoice

import (
	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Renewal is the invoice of the period that starts when the current one ends.
func Renewal(a entities.Application, sub entities.Subscription, method entities.Method) entities.Invoice {
	start := utils.LocalDate(sub.CurrentPeriodEnd)
	return entities.Invoice{
		ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: sub.Plan, Period: sub.Period, AmountCents: sub.PriceCents,
		Method: method, DueDate: start, PeriodStart: start, PeriodEnd: utils.NextDueDate(start, sub.Period, sub.AnchorDay),
		Status: entities.InvoiceOpen,
	}
}

// ChargeOf rebuilds what the customer pays with from a stored invoice.
func ChargeOf(inv entities.Invoice) bank.Charge {
	return bank.Charge{ID: inv.BankChargeID, Status: bank.ChargePending, Amount: inv.AmountCents,
		PixCopyPaste: inv.PixCopyPaste, BoletoLine: inv.BoletoLine, BoletoURL: inv.BoletoURL}
}

// PayerOf is who pays, as the bank needs it.
func PayerOf(sub entities.Subscription) bank.Payer {
	return bank.Payer{Name: sub.Customer.Name, Document: sub.Customer.Document, Email: sub.Customer.Email}
}
