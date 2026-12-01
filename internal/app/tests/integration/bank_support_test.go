package integration

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/checkout"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// noAutopay é um banco que ainda não faz Pix Automático (como o Inter na etapa 1).
type noAutopay struct{ *simulated.Bank }

func (noAutopay) Supports(m entities.Method) bool { return m != entities.MethodAutomatic }

func (noAutopay) CreateRecurrence(_ context.Context, _ bank.RecurrenceRequest) (bank.Recurrence, error) {
	return bank.Recurrence{}, bank.ErrNotSupported
}

func withoutAutopay(b *simulated.Bank) bank.Provider { return noAutopay{b} }

// A aplicação não precisa saber o banco: o checkout oferece só as formas que o banco em
// uso faz.
func TestCheckoutOffersOnlyWhatTheBankDoes(t *testing.T) {
	e := newEnvWith(t, 0, withoutAutopay)
	sess, err := e.gw.Checkout.Create(ctx, e.b, checkout.CreateInput{Customer: withAddress(customer("1", "doc-1")),
		Plan: "plus", Period: utils.PeriodMonthly, Price: 6000,
		Methods:    []entities.Method{entities.MethodPix, entities.MethodBoleto, entities.MethodAutomatic},
		SuccessURL: "https://app-b.example/ok", CancelURL: "https://app-b.example/x"})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(sess.Methods, entities.MethodAutomatic) || len(sess.Methods) != 2 {
		t.Fatalf("formas = %v", sess.Methods)
	}

	_, err = e.gw.Checkout.Create(ctx, e.b, checkout.CreateInput{Customer: customer("2", "doc-2"), Plan: "plus",
		Period: utils.PeriodMonthly, Price: 6000, Methods: []entities.Method{entities.MethodAutomatic},
		SuccessURL: "https://app-b.example/ok", CancelURL: "https://app-b.example/x"})
	if !errors.Is(err, utils.ErrMethodNotOffered) {
		t.Fatalf("só o automático, num banco sem ele: %v", err)
	}
}

func TestAutomaticWithABankThatLacksIt(t *testing.T) {
	e := newEnvWith(t, 0, withoutAutopay)
	_, err := e.gw.Autopay.SubscribeAutomatic(ctx, e.b, autopay.SubscribeInput{Customer: customer("1", "doc-1"),
		Plan: "plus", Period: utils.PeriodMonthly, Price: 6000})
	if !errors.Is(err, bank.ErrNotSupported) {
		t.Fatalf("Pix Automático sem suporte: %v", err)
	}
}

// otherBank é um banco que não emitiu nenhuma das cobranças guardadas (o gateway trocou de banco).
type otherBank struct{ *simulated.Bank }

func (otherBank) Owns(string) bool { return false }

// A conferência diária só pergunta ao banco em uso pelo que ele emitiu: perguntar por
// cobrança de outro banco enchia a DLQ a cada rodada.
func TestReconcileSkipsWhatAnotherBankIssued(t *testing.T) {
	e := newEnvWith(t, 0, func(b *simulated.Bank) bank.Provider { return otherBank{b} })
	subscribe(t, e, e.b, "1")
	if _, err := e.gw.Autopay.SubscribeAutomatic(ctx, e.b, autopay.SubscribeInput{Customer: customer("2", "doc-2"),
		Plan: "plus", Period: utils.PeriodMonthly, Price: 6000}); err != nil {
		t.Fatal(err)
	}
	e.run("reconcile", e.gw.Jobs.Reconcile)
	if n := e.count("charge.verify") + e.count("recurrence.verify"); n != 0 {
		t.Fatalf("conferências de outro banco = %d (%v)", n, e.keys())
	}
}
