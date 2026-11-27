package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/checkout"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// openCheckout abre um checkout do plano plus mensal (R$ 60) para o cliente ref.
func openCheckout(t *testing.T, e *env, a entities.Application, ref string, methods ...entities.Method) entities.CheckoutSession {
	t.Helper()
	sess, err := e.gw.Checkout.Create(ctx, a, checkout.CreateInput{
		Customer: customer(ref, "doc-"+ref), Plan: "plus", Period: utils.PeriodMonthly, Price: 6000, Methods: methods,
		SuccessURL: "https://" + a.Slug + ".example/plano?ok=1", CancelURL: "https://" + a.Slug + ".example/plano",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return sess
}

func (e *env) pay(id string, m entities.Method) checkout.View {
	e.t.Helper()
	v, err := e.gw.Checkout.Pay(ctx, id, m)
	if err != nil {
		e.t.Fatalf("Pay(%s): %v", m, err)
	}
	return v
}

func (e *env) checkout(id string) checkout.View {
	e.t.Helper()
	v, err := e.gw.Checkout.Get(ctx, id)
	if err != nil {
		e.t.Fatalf("Get: %v", err)
	}
	return v
}

func TestCheckoutPixFlow(t *testing.T) {
	e := newEnv(t, 0)
	e.clk.Set(at(3, 10))
	sess := openCheckout(t, e, e.b, "1")
	v := e.checkout(sess.ID)
	if v.Status != entities.CheckoutOpen || v.Payment != nil || v.ApplicationName != e.b.Name || len(v.Session.Methods) != 2 { // sem endereço: Pix e Pix Automático
		t.Fatalf("sessão nova = %+v", v)
	}
	v = e.pay(sess.ID, entities.MethodPix)
	if v.Status != entities.CheckoutPending || v.Payment == nil || v.Payment.PixCopyPaste == "" || v.Payment.DueDate == nil {
		t.Fatalf("depois de escolher Pix = %+v", v)
	}
	inv := e.sub(e.b, "1").Invoices[0]
	if inv.AmountCents != 6000 || inv.Method != entities.MethodPix {
		t.Fatalf("fatura = %+v", inv)
	}
	_ = e.bank.Pay(inv.BankChargeID, at(3, 10))
	e.verify(inv.BankChargeID)
	if v := e.checkout(sess.ID); v.Status != entities.CheckoutCompleted {
		t.Fatalf("depois de pagar = %s", v.Status)
	}
	if s := e.sub(e.b, "1").Subscription; s.Status != entities.StatusActive {
		t.Fatalf("assinatura = %s", s.Status)
	}
}

func TestCheckoutAutomaticFlow(t *testing.T) {
	e := newEnv(t, 0)
	e.trial(e.a, "1") // teste até 15/03
	e.clk.Set(at(3, 5))
	sess := openCheckout(t, e, e.a, "1")
	v := e.pay(sess.ID, entities.MethodAutomatic)
	if v.Status != entities.CheckoutPending || v.Payment.PixCopyPaste == "" || v.Payment.AuthorizationExpiresAt == nil || v.Payment.DueDate != nil {
		t.Fatalf("depois de escolher o Pix Automático = %+v", v.Payment)
	}
	rec := e.sub(e.a, "1").Autopay
	if err := e.bank.Authorize(rec.BankRecurrenceID); err != nil {
		t.Fatal(err)
	}
	e.run("verify recurrence", func(c context.Context) error { return e.gw.Autopay.VerifyRecurrence(c, rec.BankRecurrenceID) })
	if v := e.checkout(sess.ID); v.Status != entities.CheckoutCompleted {
		t.Fatalf("depois de autorizar = %s", v.Status)
	}
}

func TestCheckoutSameMethodTwiceReturnsSamePayment(t *testing.T) {
	e := newEnv(t, 0)
	sess := openCheckout(t, e, e.b, "1")
	first := e.pay(sess.ID, entities.MethodPix)
	again := e.pay(sess.ID, entities.MethodPix)
	if first.Session.InvoiceID == "" || again.Session.InvoiceID != first.Session.InvoiceID {
		t.Fatalf("faturas = %s e %s", first.Session.InvoiceID, again.Session.InvoiceID)
	}
	if n := len(e.sub(e.b, "1").Invoices); n != 1 {
		t.Fatalf("faturas criadas = %d", n)
	}
}

func TestCheckoutSwitchAutomaticToPix(t *testing.T) {
	e := newEnv(t, 0)
	e.clk.Set(at(3, 10))
	sess := openCheckout(t, e, e.b, "1")
	auto := e.pay(sess.ID, entities.MethodAutomatic) // sem teste: o QR também paga o primeiro período
	v := e.pay(sess.ID, entities.MethodPix)
	if v.Payment.Method != entities.MethodPix || v.Session.InvoiceID == auto.Session.InvoiceID || v.Session.RecurrenceID != "" {
		t.Fatalf("troca para Pix = %+v", v.Session)
	}
	view := e.sub(e.b, "1")
	if view.Autopay == nil || view.Autopay.Status != entities.RecurrenceCanceled {
		t.Fatalf("pedido de Pix Automático = %+v", view.Autopay)
	}
	// do Pix de volta para o Pix Automático: recusado
	if _, err := e.gw.Checkout.Pay(ctx, sess.ID, entities.MethodAutomatic); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Fatalf("pix → automático: %v", err)
	}
}

func TestCheckoutExpires(t *testing.T) {
	e := newEnv(t, 0)
	sess := openCheckout(t, e, e.b, "1")
	e.clk.Advance(entities.CheckoutValidity + time.Minute)
	if v := e.checkout(sess.ID); v.Status != entities.CheckoutExpired {
		t.Fatalf("status = %s", v.Status)
	}
	if _, err := e.gw.Checkout.Pay(ctx, sess.ID, entities.MethodPix); !errors.Is(err, utils.ErrCheckoutExpired) {
		t.Fatalf("pagar sessão vencida: %v", err)
	}
}

func TestCheckoutMethodNotOffered(t *testing.T) {
	e := newEnv(t, 0)
	sess := openCheckout(t, e, e.b, "1", entities.MethodPix)
	if _, err := e.gw.Checkout.Pay(ctx, sess.ID, entities.MethodBoleto); !errors.Is(err, utils.ErrMethodNotOffered) {
		t.Fatalf("boleto num checkout só de Pix: %v", err)
	}
}

func TestCheckoutRefusesActiveCustomerAndOtherDomain(t *testing.T) {
	e := newEnv(t, 0)
	e.migrate(e.a, "1", date(4, 10))
	_, err := e.gw.Checkout.Create(ctx, e.a, checkout.CreateInput{Customer: customer("1", "doc-1"), Plan: "plus",
		Period: utils.PeriodMonthly, Price: 6000, SuccessURL: "https://app-a.example/ok", CancelURL: "https://app-a.example/x"})
	if !errors.Is(err, utils.ErrInvalidTransition) {
		t.Fatalf("cliente ativo: %v", err)
	}
	_, err = e.gw.Checkout.Create(ctx, e.a, checkout.CreateInput{Customer: customer("2", "doc-2"), Plan: "plus",
		Period: utils.PeriodMonthly, Price: 6000, SuccessURL: "https://golpe.example/ok", CancelURL: "https://app-a.example/x"})
	if !errors.Is(err, utils.ErrInvalidReturnURL) {
		t.Fatalf("URL de outro domínio: %v", err)
	}
}

// Um cliente que já tem uma fatura avulsa em aberto com outro valor não paga o
// checkout com ela: a tela mostraria um preço e cobraria outro.
func TestCheckoutRefusesOpenInvoiceWithOtherPrice(t *testing.T) {
	e := newEnv(t, 0)
	subscribe(t, e, e.b, "1") // fatura de R$ 60 mensal em aberto
	// mesmo plano e período, só o preço muda: é a conferência do valor que recusa
	sess, err := e.gw.Checkout.Create(ctx, e.b, checkout.CreateInput{Customer: customer("1", "doc-1"), Plan: "plus",
		Period: utils.PeriodMonthly, Price: 4500, SuccessURL: "https://app-b.example/ok", CancelURL: "https://app-b.example/x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.gw.Checkout.Pay(ctx, sess.ID, entities.MethodPix); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Fatalf("fatura com outro valor: %v", err)
	}
	if v := e.checkout(sess.ID); v.Status != entities.CheckoutOpen {
		t.Fatalf("a sessão mudou mesmo recusada: %s", v.Status)
	}
}

func TestCheckoutUnknownIsNotFound(t *testing.T) {
	e := newEnv(t, 0)
	for _, id := range []string{"nao-existe", "6f1c2a3b-0000-4000-8000-000000000000"} {
		if _, err := e.gw.Checkout.Get(ctx, id); !errors.Is(err, utils.ErrCheckoutNotFound) {
			t.Errorf("Get(%s): %v", id, err)
		}
		if _, err := e.gw.Checkout.Pay(ctx, id, entities.MethodPix); !errors.Is(err, utils.ErrCheckoutNotFound) {
			t.Errorf("Pay(%s): %v", id, err)
		}
	}
}

// Uma aplicação desativada pela SyncForge não cobra mais ninguém: os checkouts dela
// somem para a tela, como as rotas assinadas já recusam a aplicação.
func TestCheckoutOfInactiveApplicationIsNotFound(t *testing.T) {
	e := newEnv(t, 0)
	sess := openCheckout(t, e, e.b, "1")
	if err := e.gw.Applications.SetActive(ctx, e.b.Slug, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.gw.Checkout.Get(ctx, sess.ID); !errors.Is(err, utils.ErrCheckoutNotFound) {
		t.Fatalf("Get: %v", err)
	}
	if _, err := e.gw.Checkout.Pay(ctx, sess.ID, entities.MethodPix); !errors.Is(err, utils.ErrCheckoutNotFound) {
		t.Fatalf("Pay: %v", err)
	}
	if _, err := e.gw.Subscriptions.GetSubscription(ctx, e.b, "1"); !errors.Is(err, utils.ErrCustomerNotFound) {
		t.Fatalf("o pagamento recusado criou a assinatura: %v", err)
	}
}
