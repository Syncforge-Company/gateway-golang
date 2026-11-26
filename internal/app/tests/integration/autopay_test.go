package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func (e *env) subscribeAuto(a entities.Application, ref string) autopay.Authorization {
	e.t.Helper()
	auth, err := e.gw.Autopay.SubscribeAutomatic(ctx, a, autopay.SubscribeInput{Customer: customer(ref, "doc-"+ref), Plan: "plus", Period: utils.PeriodMonthly, Price: 6000})
	if err != nil {
		e.t.Fatalf("SubscribeAutomatic: %v", err)
	}
	return auth
}

func (e *env) trial(a entities.Application, ref string) {
	e.t.Helper()
	if _, err := e.gw.Subscriptions.StartTrial(ctx, a, subscription.StartTrialInput{Customer: customer(ref, "doc-"+ref), Plan: "plus"}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) authorize(auth autopay.Authorization) {
	e.t.Helper()
	if err := e.bank.Authorize(auth.Recurrence.BankRecurrenceID); err != nil {
		e.t.Fatal(err)
	}
	e.run("verify recurrence", func(c context.Context) error {
		return e.gw.Autopay.VerifyRecurrence(c, auth.Recurrence.BankRecurrenceID)
	})
}

func (e *env) verify(chargeID string) {
	e.t.Helper()
	e.run("verify charge", func(c context.Context) error { return e.gw.Payments.VerifyCharge(c, chargeID) })
}

// autoActive: o cliente 1 de A começa o teste em 01/03 (termina em 15/03), pede o Pix
// Automático em 05/03 e autoriza: ativa, com o primeiro débito em 15/03.
func autoActive(t *testing.T) (*env, autopay.Authorization) {
	t.Helper()
	e := newEnv(t, 0)
	e.trial(e.a, "1")
	e.clk.Set(at(3, 5))
	auth := e.subscribeAuto(e.a, "1")
	e.authorize(auth)
	return e, auth
}

// scheduledInvoice roda a rotina de faturas em 10/03 e devolve a fatura automática.
func scheduledInvoice(t *testing.T, e *env) entities.Invoice {
	t.Helper()
	e.clk.Set(at(3, 10))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	invs := e.sub(e.a, "1").Invoices
	if len(invs) != 1 || invs[0].Method != entities.MethodAutomatic || invs[0].BankChargeID == "" {
		t.Fatalf("invoices on 10/03 = %+v", invs)
	}
	return invs[0]
}

func TestSubscribeAutomaticInTrialAuthorizeOnly(t *testing.T) {
	e := newEnv(t, 0)
	e.trial(e.a, "1")
	e.clk.Set(at(3, 5))
	auth := e.subscribeAuto(e.a, "1")
	if auth.Recurrence.PayFirstNow || !auth.Recurrence.FirstDueDate.Equal(date(3, 15)) || auth.FirstInvoice != nil || !strings.HasPrefix(auth.QR, "SIMULADO-") {
		t.Fatalf("auth = %+v", auth)
	}
	if n := len(e.sub(e.a, "1").Invoices); n != 0 {
		t.Fatalf("invoices = %d", n)
	}
	e.authorize(auth)
	s := e.sub(e.a, "1").Subscription
	if s.Status != entities.StatusActive || !s.CurrentPeriodEnd.Equal(date(3, 15)) || s.PayMethod != entities.PayAutomatic || s.PriceCents != 6000 {
		t.Fatalf("sub = %+v", s)
	}
	if e.count("subscription.autopay_authorized") != 1 || e.count("subscription.activated") != 1 {
		t.Fatalf("outbox = %v", e.keys())
	}
}

func TestSubscribeAutomaticLateInTrialPaysNow(t *testing.T) {
	e := newEnv(t, 0)
	e.trial(e.a, "1")
	e.clk.Set(at(3, 13))
	auth := e.subscribeAuto(e.a, "1")
	inv := auth.FirstInvoice
	if !auth.Recurrence.PayFirstNow || inv == nil || inv.Method != entities.MethodAutomatic || !inv.DueDate.Equal(date(3, 13)) || !inv.PeriodStart.Equal(date(3, 15)) {
		t.Fatalf("auth = %+v, first invoice = %+v", auth, inv)
	}
	if err := e.bank.Pay(inv.BankChargeID, at(3, 13)); err != nil {
		t.Fatal(err)
	}
	e.verify(inv.BankChargeID)
	e.run("verify recurrence", func(c context.Context) error {
		return e.gw.Autopay.VerifyRecurrence(c, auth.Recurrence.BankRecurrenceID)
	})
	s := e.sub(e.a, "1").Subscription
	if s.Status != entities.StatusActive || !s.CurrentPeriodEnd.Equal(date(4, 15)) || s.PayMethod != entities.PayAutomatic {
		t.Fatalf("sub = %+v", s)
	}
	if e.count("subscription.activated") != 1 || e.count("subscription.autopay_authorized") != 1 {
		t.Fatalf("outbox = %v", e.keys())
	}
}

func TestSubscribeAutomaticWithoutTrialPaysNow(t *testing.T) {
	e := newEnv(t, 0)
	e.clk.Set(at(3, 10))
	auth := e.subscribeAuto(e.b, "1")
	if auth.FirstInvoice == nil {
		t.Fatal("no first invoice")
	}
	_ = e.bank.Pay(auth.FirstInvoice.BankChargeID, at(3, 10))
	e.verify(auth.FirstInvoice.BankChargeID)
	if s := e.sub(e.b, "1").Subscription; s.Status != entities.StatusActive || !s.CurrentPeriodEnd.Equal(date(4, 10)) {
		t.Fatalf("sub = %+v", s)
	}
}

func TestSubscribeAutomaticReturnsPendingIfExists(t *testing.T) {
	e := newEnv(t, 0)
	e.trial(e.a, "1")
	e.clk.Set(at(3, 5))
	first := e.subscribeAuto(e.a, "1")
	second := e.subscribeAuto(e.a, "1")
	if first.Recurrence.ID != second.Recurrence.ID || second.QR != first.QR {
		t.Fatalf("first %+v second %+v", first, second)
	}
}

func TestSubscribeAutomaticWhenAuthorizedFails(t *testing.T) {
	e, _ := autoActive(t)
	_, err := e.gw.Autopay.SubscribeAutomatic(ctx, e.a, autopay.SubscribeInput{Customer: customer("1", "doc-1"), Plan: "plus", Period: utils.PeriodMonthly, Price: 6000})
	if !errors.Is(err, utils.ErrAlreadyAutomatic) {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifyRecurrenceTwiceOneEvent(t *testing.T) {
	e, auth := autoActive(t)
	before := len(e.outbox())
	e.run("verify again", func(c context.Context) error {
		return e.gw.Autopay.VerifyRecurrence(c, auth.Recurrence.BankRecurrenceID)
	})
	if len(e.outbox()) != before {
		t.Fatalf("outbox grew: %v", e.keys())
	}
}

func TestAutomaticChargeScheduledWithLead(t *testing.T) {
	e, _ := autoActive(t)
	inv := scheduledInvoice(t, e)
	if !inv.DueDate.Equal(date(3, 15)) {
		t.Fatalf("due = %s", inv.DueDate)
	}
	e.clk.Set(at(3, 15))
	if err := e.bank.Pay(inv.BankChargeID, at(3, 15)); err != nil {
		t.Fatal(err)
	}
	e.verify(inv.BankChargeID)
	s := e.sub(e.a, "1").Subscription
	if s.Status != entities.StatusActive || !s.CurrentPeriodEnd.Equal(date(4, 15)) || e.count("subscription.renewed") != 1 {
		t.Fatalf("sub = %+v outbox = %v", s, e.keys())
	}
}

func TestAutomaticTooLateFallsBackToInvoice(t *testing.T) {
	e, _ := autoActive(t)
	e.clk.Set(at(3, 14))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	e.run("generate again", e.gw.Jobs.GenerateDueInvoices)
	invs := e.sub(e.a, "1").Invoices
	if len(invs) != 1 || invs[0].Method != entities.MethodPix {
		t.Fatalf("invoices = %+v", invs)
	}
}

func TestUnauthorizedPeriodGoesAvulso(t *testing.T) {
	e := newEnv(t, 0)
	e.migrate(e.a, "1", date(4, 15))
	auth, err := e.gw.Autopay.ChangePayMethod(ctx, e.a, "1", entities.PayAutomatic)
	if err != nil || auth == nil || !auth.Recurrence.FirstDueDate.Equal(date(4, 15)) || auth.Recurrence.PayFirstNow {
		t.Fatalf("ChangePayMethod = %+v, %v", auth, err)
	}
	e.clk.Set(at(4, 10))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	if invs := e.sub(e.a, "1").Invoices; len(invs) != 1 || invs[0].Method != entities.MethodPix {
		t.Fatalf("invoices = %+v", invs)
	}
}

func lastInvoiceEvent(e *env, key string) *event.InvoiceSnapshot {
	var snap *event.InvoiceSnapshot
	for _, r := range e.outbox() {
		if r.Key == key {
			snap = r.Event.Invoice
		}
	}
	return snap
}

func TestFailedChargeRetriesThenRecovers(t *testing.T) {
	e, _ := autoActive(t)
	inv := scheduledInvoice(t, e)
	e.clk.Set(at(3, 15))
	_ = e.bank.FailInsufficientFunds(inv.BankChargeID)
	e.verify(inv.BankChargeID)
	if s := e.sub(e.a, "1").Subscription; s.Status != entities.StatusPastDue {
		t.Fatalf("status = %s", s.Status)
	}
	snap := lastInvoiceEvent(e, "invoice.payment_failed")
	if snap == nil || snap.NextRetryDate == nil || !snap.NextRetryDate.Equal(date(3, 16)) || e.count("subscription.past_due") != 1 {
		t.Fatalf("payment_failed = %+v, outbox = %v", snap, e.keys())
	}
	e.run("retry on the failure day", e.gw.Autopay.RetryCharges)
	if got := e.sub(e.a, "1").Invoices[0]; got.Retries != 0 {
		t.Fatal("retried on the failure day")
	}
	e.clk.Set(at(3, 16))
	e.run("retry", e.gw.Autopay.RetryCharges)
	if got := e.sub(e.a, "1").Invoices[0]; got.Retries != 1 || got.FailedAt != nil {
		t.Fatalf("after retry: %+v", got)
	}
	if err := e.bank.Pay(inv.BankChargeID, at(3, 16)); err != nil {
		t.Fatal(err)
	}
	e.verify(inv.BankChargeID)
	s := e.sub(e.a, "1").Subscription
	if s.Status != entities.StatusActive || !s.CurrentPeriodEnd.Equal(date(4, 15)) || e.count("subscription.renewed") != 1 {
		t.Fatalf("sub = %+v outbox = %v", s, e.keys())
	}
}

func TestPayerCanceledChargeCountsAsFailure(t *testing.T) {
	e, _ := autoActive(t)
	inv := scheduledInvoice(t, e)
	_ = e.bank.CancelByPayer(inv.BankChargeID)
	e.verify(inv.BankChargeID)
	if e.sub(e.a, "1").Subscription.Status != entities.StatusPastDue || e.count("invoice.payment_failed") != 1 {
		t.Fatalf("outbox = %v", e.keys())
	}
}

func TestRetriesExhaustedCancels(t *testing.T) {
	e, auth := autoActive(t)
	inv := scheduledInvoice(t, e)
	e.clk.Set(at(3, 15))
	_ = e.bank.FailInsufficientFunds(inv.BankChargeID)
	e.verify(inv.BankChargeID)
	for d := 16; d <= 18; d++ {
		e.clk.Set(at(3, d))
		e.run("retry", e.gw.Autopay.RetryCharges)
		if err := e.bank.FailInsufficientFunds(inv.BankChargeID); err != nil {
			t.Fatalf("day %d: %v", d, err)
		}
		e.verify(inv.BankChargeID)
	}
	e.clk.Set(at(3, 19))
	e.run("retry exhausted", e.gw.Autopay.RetryCharges)
	v := e.sub(e.a, "1")
	if v.Subscription.Status != entities.StatusCanceled || e.count("subscription.canceled") != 1 || v.Invoices[0].Status != entities.InvoiceCanceled {
		t.Fatalf("sub = %s, invoice = %s, outbox = %v", v.Subscription.Status, v.Invoices[0].Status, e.keys())
	}
	if r, _ := e.bank.GetRecurrence(ctx, auth.Recurrence.BankRecurrenceID); r.Status != bank.RecurrenceCanceled {
		t.Fatalf("bank recurrence = %s", r.Status)
	}
}

func TestRevokeWhileActiveEndsAtPeriodEnd(t *testing.T) {
	e, auth := autoActive(t)
	_ = e.bank.Revoke(auth.Recurrence.BankRecurrenceID)
	e.run("verify", func(c context.Context) error {
		return e.gw.Autopay.VerifyRecurrence(c, auth.Recurrence.BankRecurrenceID)
	})
	s := e.sub(e.a, "1").Subscription
	if !s.CancelAtPeriodEnd || e.count("subscription.autopay_revoked") != 1 || e.count("subscription.cancel_requested") != 1 {
		t.Fatalf("sub = %+v outbox = %v", s, e.keys())
	}
	e.clk.Set(at(3, 10))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	if n := len(e.sub(e.a, "1").Invoices); n != 0 {
		t.Fatalf("invoices = %d", n)
	}
}

func TestRevokeWhilePastDueCancels(t *testing.T) {
	e, auth := autoActive(t)
	inv := scheduledInvoice(t, e)
	e.clk.Set(at(3, 15))
	_ = e.bank.FailInsufficientFunds(inv.BankChargeID)
	e.verify(inv.BankChargeID)
	_ = e.bank.Revoke(auth.Recurrence.BankRecurrenceID)
	e.run("verify", func(c context.Context) error {
		return e.gw.Autopay.VerifyRecurrence(c, auth.Recurrence.BankRecurrenceID)
	})
	v := e.sub(e.a, "1")
	if v.Subscription.Status != entities.StatusCanceled || v.Invoices[0].Status != entities.InvoiceCanceled || e.count("subscription.canceled") != 1 {
		t.Fatalf("sub = %s invoice = %s outbox = %v", v.Subscription.Status, v.Invoices[0].Status, e.keys())
	}
}

func TestCustomPriceCancelsOldRecurrenceBeforeNew(t *testing.T) {
	e, old := autoActive(t)
	e.clk.Set(at(3, 6))
	auth, err := e.gw.Subscriptions.SetCustomPrice(ctx, e.a, "1", 4500, utils.PeriodMonthly)
	if err != nil || auth == nil || auth.Recurrence.AmountCents != 4500 || auth.Recurrence.Status != entities.RecurrencePending || !auth.Recurrence.FirstDueDate.Equal(date(3, 15)) {
		t.Fatalf("SetCustomPrice = %+v, %v", auth, err)
	}
	if r, _ := e.bank.GetRecurrence(ctx, old.Recurrence.BankRecurrenceID); r.Status != bank.RecurrenceCanceled {
		t.Fatalf("old bank recurrence = %s", r.Status)
	}
	e.clk.Set(at(3, 10))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	invs := e.sub(e.a, "1").Invoices
	if len(invs) != 1 || invs[0].Method != entities.MethodPix || invs[0].AmountCents != 4500 {
		t.Fatalf("invoices = %+v", invs)
	}
	for _, r := range e.outbox() {
		if r.Event.Invoice != nil && r.Event.Invoice.AmountCents == 6000 {
			t.Fatalf("an invoice of 6000 went out: %v", e.keys())
		}
	}
}

func TestChangePayMethodToInvoice(t *testing.T) {
	e, auth := autoActive(t)
	got, err := e.gw.Autopay.ChangePayMethod(ctx, e.a, "1", entities.PayInvoice)
	if err != nil || got != nil {
		t.Fatalf("ChangePayMethod = %+v, %v", got, err)
	}
	if r, _ := e.bank.GetRecurrence(ctx, auth.Recurrence.BankRecurrenceID); r.Status != bank.RecurrenceCanceled {
		t.Fatalf("bank recurrence = %s", r.Status)
	}
	if s := e.sub(e.a, "1").Subscription; s.PayMethod != entities.PayInvoice || e.count("subscription.payment_method_changed") != 1 {
		t.Fatalf("sub = %+v outbox = %v", s, e.keys())
	}
	e.clk.Set(at(3, 10))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	if invs := e.sub(e.a, "1").Invoices; len(invs) != 1 || invs[0].Method != entities.MethodPix {
		t.Fatalf("invoices = %+v", invs)
	}
}

func TestChangePayMethodRequiresActive(t *testing.T) {
	e := newEnv(t, 0)
	e.trial(e.a, "1")
	if _, err := e.gw.Autopay.ChangePayMethod(ctx, e.a, "1", entities.PayAutomatic); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Fatalf("err = %v", err)
	}
}

func TestExpiredAuthorizationDeclines(t *testing.T) {
	e := newEnv(t, 0)
	e.trial(e.a, "1")
	e.clk.Set(at(3, 13))
	auth := e.subscribeAuto(e.a, "1")
	e.clk.Set(at(3, 19))
	e.run("expire early", e.gw.Autopay.ExpireAuthorizations)
	if e.count("subscription.autopay_declined") != 0 {
		t.Fatal("declined before 7 days")
	}
	e.clk.Set(at(3, 20))
	e.run("expire", e.gw.Autopay.ExpireAuthorizations)
	v := e.sub(e.a, "1")
	if v.Autopay == nil || v.Autopay.Status != entities.RecurrenceDeclined || e.count("subscription.autopay_declined") != 1 {
		t.Fatalf("autopay = %+v outbox = %v", v.Autopay, e.keys())
	}
	if len(v.Invoices) != 1 || v.Invoices[0].ID != auth.FirstInvoice.ID || v.Invoices[0].Status != entities.InvoiceCanceled {
		t.Fatalf("first invoice = %+v", v.Invoices)
	}
}

func TestOverdueJobsSkipAutomaticInvoices(t *testing.T) {
	e, _ := autoActive(t)
	inv := scheduledInvoice(t, e)
	e.clk.Set(at(3, 15))
	_ = e.bank.FailInsufficientFunds(inv.BankChargeID)
	e.verify(inv.BankChargeID)
	e.clk.Set(at(3, 19))
	e.run("cancel overdue", e.gw.Jobs.CancelOverdue)
	if s := e.sub(e.a, "1").Subscription; s.Status != entities.StatusPastDue {
		t.Fatalf("the grace canceled an automatic subscription: %s", s.Status)
	}
}

func TestRequestCancelCancelsRecurrence(t *testing.T) {
	e, auth := autoActive(t)
	if err := e.gw.Subscriptions.RequestCancel(ctx, e.a, "1"); err != nil {
		t.Fatal(err)
	}
	if r, _ := e.bank.GetRecurrence(ctx, auth.Recurrence.BankRecurrenceID); r.Status != bank.RecurrenceCanceled {
		t.Fatalf("bank recurrence = %s", r.Status)
	}
	if v := e.sub(e.a, "1"); v.Autopay == nil || v.Autopay.Status != entities.RecurrenceCanceled {
		t.Fatalf("autopay = %+v", v.Autopay)
	}
}

// Um cliente em atraso paga a fatura em aberto; pedir o Pix Automático nessa hora
// criaria uma segunda fatura, cujo pagamento não renova a assinatura.
func TestSubscribeAutomaticWhenPastDueFails(t *testing.T) {
	e := newEnv(t, 0)
	e.migrate(e.a, "1", date(4, 10))
	e.clk.Set(at(4, 5))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	e.clk.Set(at(4, 11))
	e.run("overdue", e.gw.Jobs.MarkOverdue)
	_, err := e.gw.Autopay.SubscribeAutomatic(ctx, e.a, autopay.SubscribeInput{Customer: customer("1", "doc-1"), Plan: "plus", Period: utils.PeriodMonthly, Price: 6000})
	if !errors.Is(err, utils.ErrInvalidTransition) {
		t.Fatalf("err = %v", err)
	}
	if n := len(e.sub(e.a, "1").Invoices); n != 1 {
		t.Fatalf("invoices = %d", n)
	}
}

// O cliente pediu o Pix Automático (o QR paga o primeiro período) e desistiu: pedir a
// fatura avulsa cancela o pedido pendente e a fatura automática, e devolve uma fatura
// Pix de verdade. Antes, a fatura automática voltava como se fosse a avulsa.
func TestSubscribeOneOffAfterPendingAutomaticSwitches(t *testing.T) {
	e := newEnv(t, 0)
	e.clk.Set(at(3, 10))
	auth := e.subscribeAuto(e.b, "1")
	if auth.FirstInvoice == nil {
		t.Fatal("no first invoice")
	}
	inv, ch := subscribe(t, e, e.b, "1")
	if inv.ID == auth.FirstInvoice.ID || inv.Method != entities.MethodPix || ch.ID == auth.FirstInvoice.BankChargeID {
		t.Fatalf("Subscribe devolveu a fatura automática: %+v", inv)
	}
	v := e.sub(e.b, "1")
	if v.Autopay == nil || v.Autopay.Status != entities.RecurrenceCanceled {
		t.Fatalf("recorrência pendente não foi cancelada: %+v", v.Autopay)
	}
	for _, i := range v.Invoices {
		if i.ID == auth.FirstInvoice.ID && i.Status != entities.InvoiceCanceled {
			t.Fatalf("fatura automática continua %s", i.Status)
		}
	}
	if c, _ := e.bank.GetCharge(ctx, auth.FirstInvoice.BankChargeID); c.Status != bank.ChargeCanceled {
		t.Fatalf("cobrança automática no banco = %s", c.Status)
	}
	_ = e.bank.Pay(ch.ID, at(3, 10))
	e.verify(ch.ID)
	if s := e.sub(e.b, "1").Subscription; s.Status != entities.StatusActive {
		t.Fatalf("status depois de pagar a avulsa = %s", s.Status)
	}
}

// Em atraso no Pix Automático, as novas tentativas estão rodando: uma fatura avulsa
// nova seria paga sem renovar o período, então o pedido é recusado.
func TestSubscribeOneOffWhenAutomaticPastDueFails(t *testing.T) {
	e, _ := autoActive(t)
	inv := scheduledInvoice(t, e)
	e.clk.Set(at(3, 15))
	_ = e.bank.FailInsufficientFunds(inv.BankChargeID)
	e.verify(inv.BankChargeID)
	_, _, err := e.gw.Subscriptions.Subscribe(ctx, e.a, subscription.SubscribeInput{Customer: customer("1", "doc-1"), Plan: "plus", Period: utils.PeriodMonthly, Price: 6000, Method: entities.MethodPix})
	if !errors.Is(err, utils.ErrInvalidTransition) {
		t.Fatalf("err = %v", err)
	}
	if n := len(e.sub(e.a, "1").Invoices); n != 1 {
		t.Fatalf("invoices = %d", n)
	}
}

// Ler a assinatura não trava nada: com a linha da assinatura e a da recorrência
// travadas por outra transação (uma rotina no meio do trabalho), a leitura responde na
// hora em vez de esperar a outra terminar.
func TestGetSubscriptionDoesNotWaitForLocks(t *testing.T) {
	e, _ := autoActive(t)
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT id FROM subscriptions FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT id FROM recurrences FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	read, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	v, err := e.gw.Subscriptions.GetSubscription(read, e.a, "1")
	if err != nil {
		t.Fatalf("a leitura esperou a trava: %v", err)
	}
	if v.Autopay == nil || v.Autopay.Status != entities.RecurrenceAuthorized {
		t.Fatalf("autopay = %+v", v.Autopay)
	}
}
