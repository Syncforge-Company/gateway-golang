package integration

import (
	"errors"
	"slices"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/checkout"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// withAddress é o cliente dos testes com o endereço que o boleto exige.
func withAddress(c entities.Customer) entities.Customer {
	a, err := entities.NewAddress(entities.Address{Street: "Av. Djalma Batista", Number: "1200",
		District: "Chapada", City: "Manaus", State: "AM", ZIP: "69050010"})
	if err != nil {
		panic(err)
	}
	c.Address = &a
	return c
}

func boleto(c entities.Customer) subscription.SubscribeInput {
	return subscription.SubscribeInput{Customer: c, Plan: "plus", Period: utils.PeriodMonthly, Price: 6000, Method: entities.MethodBoleto}
}

// O boleto exige o endereço do pagador, qualquer que seja o banco: sem ele, nada é
// gravado (nem a assinatura, nem a fatura, nem a cobrança).
func TestBoletoWithoutAddressIsRefused(t *testing.T) {
	e := newEnv(t, 0)
	_, _, err := e.gw.Subscriptions.Subscribe(ctx, e.b, boleto(customer("1", "doc-1")))
	if !errors.Is(err, utils.ErrAddressRequired) {
		t.Fatalf("boleto sem endereço: %v", err)
	}
	if _, err := e.gw.Subscriptions.GetSubscription(ctx, e.b, "1"); !errors.Is(err, utils.ErrCustomerNotFound) {
		t.Fatalf("a recusa gravou a assinatura: %v", err)
	}
}

func TestBoletoWithAddressStoresIt(t *testing.T) {
	e := newEnv(t, 0)
	inv, ch, err := e.gw.Subscriptions.Subscribe(ctx, e.b, boleto(withAddress(customer("1", "doc-1"))))
	if err != nil {
		t.Fatal(err)
	}
	if inv.Method != entities.MethodBoleto || ch.BoletoLine == "" {
		t.Fatalf("fatura = %+v, cobrança = %+v", inv, ch)
	}
	got := e.sub(e.b, "1").Subscription.Customer.Address
	if got == nil || got.ZIP != "69050010" || got.City != "Manaus" || got.State != "AM" {
		t.Fatalf("endereço guardado = %+v", got)
	}
}

// Quem já tem assinatura (o cliente em teste, por exemplo) e manda o endereço depois
// passa a poder pagar com boleto.
func TestExistingSubscriptionReceivesAddress(t *testing.T) {
	e := newEnv(t, 0)
	e.trial(e.a, "1")
	if _, _, err := e.gw.Subscriptions.Subscribe(ctx, e.a, boleto(customer("1", "doc-1"))); !errors.Is(err, utils.ErrAddressRequired) {
		t.Fatalf("em teste, boleto sem endereço: %v", err)
	}
	if _, _, err := e.gw.Subscriptions.Subscribe(ctx, e.a, boleto(withAddress(customer("1", "doc-1")))); err != nil {
		t.Fatalf("em teste, boleto com endereço: %v", err)
	}
	if e.sub(e.a, "1").Subscription.Customer.Address == nil {
		t.Fatal("o endereço não foi guardado na assinatura que já existia")
	}
}

func TestCheckoutOffersBoletoOnlyWithAddress(t *testing.T) {
	e := newEnv(t, 0)
	in := func(c entities.Customer, methods ...entities.Method) checkout.CreateInput {
		return checkout.CreateInput{Customer: c, Plan: "plus", Period: utils.PeriodMonthly, Price: 6000, Methods: methods,
			SuccessURL: "https://app-b.example/ok", CancelURL: "https://app-b.example/x"}
	}

	sess, err := e.gw.Checkout.Create(ctx, e.b, in(customer("1", "doc-1")))
	if err != nil || slices.Contains(sess.Methods, entities.MethodBoleto) {
		t.Fatalf("sem endereço, formas padrão = %v, %v", sess.Methods, err)
	}
	if _, err := e.gw.Checkout.Create(ctx, e.b, in(customer("2", "doc-2"), entities.MethodBoleto)); !errors.Is(err, utils.ErrAddressRequired) {
		t.Fatalf("sem endereço, boleto pedido: %v", err)
	}

	sess, err = e.gw.Checkout.Create(ctx, e.b, in(withAddress(customer("3", "doc-3"))))
	if err != nil || !slices.Contains(sess.Methods, entities.MethodBoleto) {
		t.Fatalf("com endereço = %v, %v", sess.Methods, err)
	}
	v := e.pay(sess.ID, entities.MethodBoleto)
	if v.Payment == nil || v.Payment.BoletoLine == "" {
		t.Fatalf("pagar com boleto = %+v", v.Payment)
	}
	if e.sub(e.b, "3").Subscription.Customer.Address == nil {
		t.Fatal("o endereço da sessão não chegou à assinatura")
	}
}
