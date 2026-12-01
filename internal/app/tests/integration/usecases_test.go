package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var ctx = context.Background()

var defaults = utils.Policy{TrialDays: 14, InvoiceLeadDays: 5, GraceDays: 3, DueReminderDays: 3, TrialReminderDays: []int{3, 1}}

func at(m time.Month, d int) time.Time { return time.Date(2027, m, d, 12, 0, 0, 0, utils.Manaus) }

func date(m time.Month, d int) time.Time { return time.Date(2027, m, d, 0, 0, 0, 0, utils.Manaus) }

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	gw   *app.App
	clk  *clock.Manual
	bank *simulated.Bank
	a, b entities.Application
}

func intp(n int) *int { return &n }

// newEnv tem duas aplicações: A com o teste padrão de 14 dias e B sem teste; a
// antecedência da fatura de B pode ser trocada.
func newEnv(t *testing.T, bLead int) *env {
	t.Helper()
	return newEnvWith(t, bLead, nil)
}

// newEnvWith monta o ambiente com o banco simulado embrulhado por wrap (nil: o simulado
// como está), para testar bancos que não fazem tudo.
func newEnvWith(t *testing.T, bLead int, wrap func(*simulated.Bank) bank.Provider) *env {
	t.Helper()
	pool := testdb.Fresh(t)
	clk := clock.NewManual(at(3, 1))
	e := &env{t: t, pool: pool, clk: clk, bank: simulated.New(clk, nil)}
	var provider bank.Provider = e.bank
	if wrap != nil {
		provider = wrap(e.bank)
	}
	e.gw = app.New(app.Deps{Pool: pool, Bank: provider, Clock: clk, Defaults: defaults, MasterKey: [32]byte{3}, Env: "prod"})
	reg := e.gw.Applications
	mk := func(slug string, o entities.PolicyOverrides) entities.Application {
		a, _, err := reg.Create(ctx, entities.NewApplication{Slug: slug, Name: "App " + slug, EventsURL: "https://" + slug + ".example/e",
			SenderName: "Equipe " + slug, ReplyTo: "c@" + slug + ".example", PanelURL: "https://" + slug + ".example",
			InvoiceDescription: "Licença " + slug, Overrides: o})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	e.a = mk("app-a", entities.PolicyOverrides{})
	bo := entities.PolicyOverrides{TrialDays: intp(0)}
	if bLead != 0 {
		bo.InvoiceLeadDays = intp(bLead)
	}
	e.b = mk("app-b", bo)
	return e
}

func customer(ref, doc string) entities.Customer {
	return entities.Customer{Ref: ref, Name: "Cliente " + ref, Document: doc, Email: ref + "@cliente.example"}
}

type outboxRow struct {
	Key   string
	Event event.Event
}

func (e *env) outbox() []outboxRow {
	e.t.Helper()
	rows, err := e.pool.Query(ctx, `SELECT routing_key, payload FROM outbox ORDER BY seq`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []outboxRow
	for rows.Next() {
		var r outboxRow
		var payload []byte
		if err := rows.Scan(&r.Key, &payload); err != nil {
			e.t.Fatal(err)
		}
		_ = json.Unmarshal(payload, &r.Event)
		out = append(out, r)
	}
	return out
}

func (e *env) keys() []string {
	var ks []string
	for _, r := range e.outbox() {
		ks = append(ks, r.Key)
	}
	return ks
}

func (e *env) count(key string) int {
	n := 0
	for _, k := range e.keys() {
		if k == key {
			n++
		}
	}
	return n
}

func (e *env) sub(a entities.Application, ref string) subscription.View {
	e.t.Helper()
	v, err := e.gw.Subscriptions.GetSubscription(ctx, a, ref)
	if err != nil {
		e.t.Fatalf("GetSubscription(%s, %s): %v", a.Slug, ref, err)
	}
	return v
}

func (e *env) migrate(a entities.Application, ref string, next time.Time) {
	e.t.Helper()
	err := e.gw.Subscriptions.Migrate(ctx, a, subscription.MigrateInput{Customer: customer(ref, "doc-"+a.Slug+ref), Plan: "plus", Period: utils.PeriodMonthly, Price: 6000, NextDueDate: next})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) run(name string, fn func(context.Context) error) {
	e.t.Helper()
	if err := fn(ctx); err != nil {
		e.t.Fatalf("%s: %v", name, err)
	}
}

func TestStartTrialTwiceSameDocumentFails(t *testing.T) {
	e := newEnv(t, 0)
	if _, err := e.gw.Subscriptions.StartTrial(ctx, e.a, subscription.StartTrialInput{Customer: customer("1", "111"), Plan: "plus"}); err != nil {
		t.Fatal(err)
	}
	_, err := e.gw.Subscriptions.StartTrial(ctx, e.a, subscription.StartTrialInput{Customer: customer("2", "111"), Plan: "plus"})
	if !errors.Is(err, utils.ErrTrialUsed) {
		t.Fatalf("err = %v, want ErrTrialUsed", err)
	}
	if e.count("subscription.trial_started") != 1 {
		t.Fatalf("outbox = %v", e.keys())
	}
}

func TestStartTrialAppWithoutTrialFails(t *testing.T) {
	e := newEnv(t, 0)
	_, err := e.gw.Subscriptions.StartTrial(ctx, e.b, subscription.StartTrialInput{Customer: customer("1", "111"), Plan: "plus"})
	if !errors.Is(err, utils.ErrNoTrial) {
		t.Fatalf("err = %v, want ErrNoTrial", err)
	}
}

func subscribe(t *testing.T, e *env, a entities.Application, ref string) (entities.Invoice, bank.Charge) {
	t.Helper()
	inv, ch, err := e.gw.Subscriptions.Subscribe(ctx, a, subscription.SubscribeInput{Customer: customer(ref, "doc-"+ref), Plan: "plus", Period: utils.PeriodMonthly, Price: 6000, Method: entities.MethodPix})
	if err != nil {
		t.Fatal(err)
	}
	return inv, ch
}

func TestSubscribeWithoutTrialCreatesSubscription(t *testing.T) {
	e := newEnv(t, 0)
	inv, ch := subscribe(t, e, e.b, "1")
	if inv.Status != entities.InvoiceOpen || inv.AmountCents != 6000 || inv.BankChargeID != ch.ID || ch.PixCopyPaste == "" {
		t.Fatalf("invoice = %+v, charge = %+v", inv, ch)
	}
	v := e.sub(e.b, "1")
	if v.Subscription.Status != entities.StatusTrialExpired || len(v.Invoices) != 1 {
		t.Fatalf("view = %+v", v)
	}
	rows := e.outbox()
	if len(rows) != 1 || rows[0].Key != "invoice.created" || rows[0].Event.Application != "app-b" || rows[0].Event.Invoice == nil || rows[0].Event.Invoice.PixCopyPaste == "" {
		t.Fatalf("outbox = %+v", rows)
	}
}

func TestSubscribeReturnsOpenInvoiceIfExists(t *testing.T) {
	e := newEnv(t, 0)
	first, _ := subscribe(t, e, e.b, "1")
	second, ch := subscribe(t, e, e.b, "1")
	if first.ID != second.ID || ch.ID != first.BankChargeID {
		t.Fatalf("first %s, second %s", first.ID, second.ID)
	}
	if e.count("invoice.created") != 1 {
		t.Fatalf("outbox = %v", e.keys())
	}
}

func TestVerifyChargePaidActivatesAndPublishes(t *testing.T) {
	e := newEnv(t, 0)
	if _, err := e.gw.Subscriptions.StartTrial(ctx, e.a, subscription.StartTrialInput{Customer: customer("1", "111"), Plan: "plus"}); err != nil {
		t.Fatal(err)
	}
	e.clk.Set(at(3, 5))
	inv, _ := subscribe(t, e, e.a, "1")
	if err := e.bank.Pay(inv.BankChargeID, at(3, 5)); err != nil {
		t.Fatal(err)
	}
	if err := e.gw.Payments.VerifyCharge(ctx, inv.BankChargeID); err != nil {
		t.Fatal(err)
	}
	v := e.sub(e.a, "1")
	if v.Subscription.Status != entities.StatusActive || !v.Subscription.CurrentPeriodEnd.Equal(date(4, 15)) {
		t.Fatalf("sub = %+v", v.Subscription)
	}
	rows := e.outbox()
	last := rows[len(rows)-2:]
	if last[0].Key != "invoice.paid" || last[1].Key != "subscription.activated" || last[1].Event.Application != "app-a" || last[1].Event.Subscription.Status != "active" {
		t.Fatalf("outbox = %v", e.keys())
	}
}

// Quem paga por Pix ou boleto durante o teste não perde os dias que faltam: a fatura vence
// hoje, mas o período pago começa no fim do teste (15/03), como no Pix Automático.
func TestPayingDuringTheTrialKeepsItsDays(t *testing.T) {
	e := newEnv(t, 0)
	if _, err := e.gw.Subscriptions.StartTrial(ctx, e.a, subscription.StartTrialInput{Customer: customer("1", "111"), Plan: "plus"}); err != nil {
		t.Fatal(err)
	}
	e.clk.Set(at(3, 5))
	inv, _ := subscribe(t, e, e.a, "1")
	if !utils.LocalDate(inv.DueDate).Equal(date(3, 5)) || !utils.LocalDate(inv.PeriodStart).Equal(date(3, 15)) || !utils.LocalDate(inv.PeriodEnd).Equal(date(4, 15)) {
		t.Fatalf("vence %v, período de %v a %v", inv.DueDate, inv.PeriodStart, inv.PeriodEnd)
	}
	// uma segunda conferência (aviso repetido) não move o período de novo
	_ = e.bank.Pay(inv.BankChargeID, at(3, 5))
	e.run("verify", func(c context.Context) error { return e.gw.Payments.VerifyCharge(c, inv.BankChargeID) })
	e.run("verify again", func(c context.Context) error { return e.gw.Payments.VerifyCharge(c, inv.BankChargeID) })
	// o fim do teste passa sem mudar nada, e a renovação sai no vencimento novo
	e.clk.Set(at(3, 16))
	e.run("expire trials", e.gw.Jobs.ExpireTrials)
	e.run("overdue", e.gw.Jobs.MarkOverdue)
	s := e.sub(e.a, "1").Subscription
	if s.Status != entities.StatusActive || !s.CurrentPeriodEnd.Equal(date(4, 15)) || s.AnchorDay != 15 {
		t.Fatalf("sub = %+v", s)
	}
}

// A fatura pedida no teste e paga só depois dele começa no dia do pagamento.
func TestPayingATrialInvoiceAfterTheTrialStartsToday(t *testing.T) {
	e := newEnv(t, 0)
	if _, err := e.gw.Subscriptions.StartTrial(ctx, e.a, subscription.StartTrialInput{Customer: customer("1", "111"), Plan: "plus"}); err != nil {
		t.Fatal(err)
	}
	e.clk.Set(at(3, 5))
	inv, _ := subscribe(t, e, e.a, "1")
	e.clk.Set(at(3, 20))
	e.run("expire trials", e.gw.Jobs.ExpireTrials)
	_ = e.bank.Pay(inv.BankChargeID, at(3, 20))
	e.run("verify", func(c context.Context) error { return e.gw.Payments.VerifyCharge(c, inv.BankChargeID) })
	if s := e.sub(e.a, "1").Subscription; s.Status != entities.StatusActive || !s.CurrentPeriodEnd.Equal(date(4, 20)) {
		t.Fatalf("sub = %+v", s)
	}
}

func TestVerifyChargeTwiceMarksPaidOnce(t *testing.T) {
	e := newEnv(t, 0)
	inv, _ := subscribe(t, e, e.b, "1")
	_ = e.bank.Pay(inv.BankChargeID, at(3, 1))
	e.run("verify", func(c context.Context) error { return e.gw.Payments.VerifyCharge(c, inv.BankChargeID) })
	before := len(e.outbox())
	e.run("verify again", func(c context.Context) error { return e.gw.Payments.VerifyCharge(c, inv.BankChargeID) })
	if after := len(e.outbox()); after != before {
		t.Fatalf("outbox grew from %d to %d", before, after)
	}
}

func TestVerifyChargeIgnoresPending(t *testing.T) {
	e := newEnv(t, 0)
	inv, _ := subscribe(t, e, e.b, "1")
	before := len(e.outbox())
	e.run("verify", func(c context.Context) error { return e.gw.Payments.VerifyCharge(c, inv.BankChargeID) })
	if len(e.outbox()) != before || e.sub(e.b, "1").Subscription.Status != entities.StatusTrialExpired {
		t.Fatal("a pending charge changed something")
	}
}

func TestVerifyChargeUnknownIsError(t *testing.T) {
	e := newEnv(t, 0)
	if err := e.gw.Payments.VerifyCharge(ctx, "sim-ch-999"); !errors.Is(err, utils.ErrUnknownCharge) {
		t.Fatalf("err = %v", err)
	}
}

func TestLatePaymentReactivatesCanceled(t *testing.T) {
	e := newEnv(t, 0)
	e.clk.Set(at(3, 10))
	first, _ := subscribe(t, e, e.b, "1")
	_ = e.bank.Pay(first.BankChargeID, at(3, 10))
	e.run("verify", func(c context.Context) error { return e.gw.Payments.VerifyCharge(c, first.BankChargeID) })

	e.clk.Set(at(4, 5))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	e.clk.Set(at(4, 11))
	e.run("overdue", e.gw.Jobs.MarkOverdue)
	e.clk.Set(at(4, 14))
	e.run("cancel", e.gw.Jobs.CancelOverdue)
	v := e.sub(e.b, "1")
	if v.Subscription.Status != entities.StatusCanceled {
		t.Fatalf("status = %s", v.Subscription.Status)
	}

	renewal := v.Invoices[0]
	e.clk.Set(at(4, 16))
	if err := e.bank.Pay(renewal.BankChargeID, at(4, 16)); err != nil {
		t.Fatalf("the late boleto could not be paid: %v", err)
	}
	e.run("verify late", func(c context.Context) error { return e.gw.Payments.VerifyCharge(c, renewal.BankChargeID) })
	v = e.sub(e.b, "1")
	if v.Subscription.Status != entities.StatusActive || !v.Subscription.CurrentPeriodEnd.Equal(date(5, 16)) {
		t.Fatalf("after late payment: %+v", v.Subscription)
	}
	if e.count("subscription.reactivated") != 1 {
		t.Fatalf("outbox = %v", e.keys())
	}
}

func TestMigrateCustomYearly(t *testing.T) {
	e := newEnv(t, 0)
	err := e.gw.Subscriptions.Migrate(ctx, e.a, subscription.MigrateInput{Customer: customer("dg", "dg-doc"), Plan: "plus", Period: utils.PeriodYearly, Price: 30000, Custom: true, NextDueDate: date(6, 1)})
	if err != nil {
		t.Fatal(err)
	}
	v := e.sub(e.a, "dg")
	s := v.Subscription
	if s.Status != entities.StatusActive || s.PriceCents != 30000 || !s.CustomPrice || s.PayMethod != entities.PayInvoice || s.Period != utils.PeriodYearly {
		t.Fatalf("migrated = %+v", s)
	}
	e.clk.Set(at(5, 26))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	if n := len(e.sub(e.a, "dg").Invoices); n != 0 {
		t.Fatalf("invoices on 26/05 = %d", n)
	}
	e.clk.Set(at(5, 27))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	invs := e.sub(e.a, "dg").Invoices
	if len(invs) != 1 || invs[0].AmountCents != 30000 || !invs[0].DueDate.Equal(date(6, 1)) {
		t.Fatalf("invoices on 27/05 = %+v", invs)
	}
}

func TestGenerateDueInvoicesUsesAppPolicy(t *testing.T) {
	e := newEnv(t, 10)
	e.migrate(e.a, "1", date(4, 20))
	e.migrate(e.b, "1", date(4, 20))
	e.clk.Set(at(4, 10))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	if len(e.sub(e.a, "1").Invoices) != 0 || len(e.sub(e.b, "1").Invoices) != 1 {
		t.Fatal("on 10/04 only B (lead 10) should have an invoice")
	}
	e.clk.Set(at(4, 15))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	if len(e.sub(e.a, "1").Invoices) != 1 || len(e.sub(e.b, "1").Invoices) != 1 {
		t.Fatal("on 15/04 A gets its invoice and B no second one")
	}
}

func TestOverdueThenCancelAfterGrace(t *testing.T) {
	e := newEnv(t, 0)
	e.migrate(e.a, "1", date(4, 10))
	e.clk.Set(at(4, 5))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	e.clk.Set(at(4, 10))
	e.run("overdue on the due date", e.gw.Jobs.MarkOverdue)
	if e.sub(e.a, "1").Subscription.Status != entities.StatusActive {
		t.Fatal("past due on the due date itself")
	}
	e.clk.Set(at(4, 11))
	e.run("overdue", e.gw.Jobs.MarkOverdue)
	if e.sub(e.a, "1").Subscription.Status != entities.StatusPastDue || e.count("subscription.past_due") != 1 {
		t.Fatalf("after 11/04: %v", e.keys())
	}
	e.clk.Set(at(4, 13))
	e.run("cancel", e.gw.Jobs.CancelOverdue)
	if e.sub(e.a, "1").Subscription.Status != entities.StatusPastDue {
		t.Fatal("canceled before the grace ended")
	}
	e.clk.Set(at(4, 14))
	e.run("cancel", e.gw.Jobs.CancelOverdue)
	v := e.sub(e.a, "1")
	if v.Subscription.Status != entities.StatusCanceled || e.count("subscription.canceled") != 1 {
		t.Fatalf("after 14/04: %s %v", v.Subscription.Status, e.keys())
	}
	// A fatura em aberto continua pagável: "pagou atrasado" reativa (especificação).
	ch, _ := e.bank.GetCharge(ctx, v.Invoices[0].BankChargeID)
	if ch.Status != bank.ChargePending || v.Invoices[0].Status != entities.InvoiceOpen {
		t.Fatalf("invoice %s, charge %s", v.Invoices[0].Status, ch.Status)
	}
}

func TestRemindersOncePerDay(t *testing.T) {
	e := newEnv(t, 0)
	if _, err := e.gw.Subscriptions.StartTrial(ctx, e.a, subscription.StartTrialInput{Customer: customer("1", "111"), Plan: "plus"}); err != nil {
		t.Fatal(err)
	}
	e.migrate(e.b, "1", date(3, 15))
	e.clk.Set(at(3, 12)) // o teste termina em 15/03: 3 dias; a fatura de B vence em 15/03: 3 dias
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	e.run("reminders", e.gw.Jobs.SendReminders)
	e.run("reminders again", e.gw.Jobs.SendReminders)
	if e.count("subscription.trial_ending") != 1 || e.count("invoice.due_soon") != 1 {
		t.Fatalf("outbox = %v", e.keys())
	}
	e.clk.Set(at(3, 13))
	e.run("reminders 13/03", e.gw.Jobs.SendReminders)
	if e.count("subscription.trial_ending") != 1 {
		t.Fatal("2 days left is not a reminder day")
	}
	e.clk.Set(at(3, 14))
	e.run("reminders 14/03", e.gw.Jobs.SendReminders)
	if e.count("subscription.trial_ending") != 2 {
		t.Fatalf("outbox = %v", e.keys())
	}
}

func TestExpireTrialsPublishes(t *testing.T) {
	e := newEnv(t, 0)
	_, _ = e.gw.Subscriptions.StartTrial(ctx, e.a, subscription.StartTrialInput{Customer: customer("1", "111"), Plan: "plus"})
	e.clk.Set(at(3, 14))
	e.run("expire", e.gw.Jobs.ExpireTrials)
	if e.count("subscription.trial_expired") != 0 {
		t.Fatal("expired early")
	}
	e.clk.Set(at(3, 15))
	e.run("expire", e.gw.Jobs.ExpireTrials)
	if e.sub(e.a, "1").Subscription.Status != entities.StatusTrialExpired || e.count("subscription.trial_expired") != 1 {
		t.Fatalf("outbox = %v", e.keys())
	}
}

func TestRequestCancelEndsAtPeriodEnd(t *testing.T) {
	e := newEnv(t, 0)
	e.migrate(e.a, "1", date(4, 10))
	if err := e.gw.Subscriptions.RequestCancel(ctx, e.a, "1"); err != nil {
		t.Fatal(err)
	}
	e.clk.Set(at(4, 5))
	e.run("generate", e.gw.Jobs.GenerateDueInvoices)
	if len(e.sub(e.a, "1").Invoices) != 0 {
		t.Fatal("invoice generated for a subscription that asked to cancel")
	}
	e.clk.Set(at(4, 10))
	e.run("end", e.gw.Jobs.EndCanceledPeriods)
	if e.sub(e.a, "1").Subscription.Status != entities.StatusCanceled || e.count("subscription.cancel_requested") != 1 || e.count("subscription.canceled") != 1 {
		t.Fatalf("outbox = %v", e.keys())
	}
}

func TestSetCustomPricePublishesPlanChanged(t *testing.T) {
	e := newEnv(t, 0)
	e.migrate(e.a, "1", date(4, 10))
	auth, err := e.gw.Subscriptions.SetCustomPrice(ctx, e.a, "1", 4500, utils.PeriodMonthly)
	if err != nil || auth != nil {
		t.Fatalf("SetCustomPrice = %+v, %v", auth, err)
	}
	s := e.sub(e.a, "1").Subscription
	if s.PriceCents != 4500 || !s.CustomPrice || e.count("subscription.plan_changed") != 1 {
		t.Fatalf("sub = %+v, outbox = %v", s, e.keys())
	}
}

func TestReconcilePublishesVerify(t *testing.T) {
	e := newEnv(t, 0)
	subscribe(t, e, e.b, "1")
	e.run("reconcile", e.gw.Jobs.Reconcile)
	if e.count("charge.verify") != 1 {
		t.Fatalf("outbox = %v", e.keys())
	}
}

func TestUseCasesNeverTouchOtherApp(t *testing.T) {
	e := newEnv(t, 0)
	e.migrate(e.a, "1", date(4, 10))
	if _, err := e.gw.Subscriptions.GetSubscription(ctx, e.b, "1"); !errors.Is(err, utils.ErrCustomerNotFound) {
		t.Fatalf("B GetSubscription err = %v", err)
	}
	if err := e.gw.Subscriptions.RequestCancel(ctx, e.b, "1"); !errors.Is(err, utils.ErrCustomerNotFound) {
		t.Fatalf("B RequestCancel err = %v", err)
	}
	if _, err := e.gw.Subscriptions.SetCustomPrice(ctx, e.b, "1", 1, utils.PeriodMonthly); !errors.Is(err, utils.ErrCustomerNotFound) {
		t.Fatalf("B SetCustomPrice err = %v", err)
	}
	if e.sub(e.a, "1").Subscription.CancelAtPeriodEnd {
		t.Fatal("B changed A's customer")
	}
}
