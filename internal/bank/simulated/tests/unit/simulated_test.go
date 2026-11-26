package unit

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var ctx = context.Background()

func day(m time.Month, d int) time.Time { return time.Date(2027, m, d, 12, 0, 0, 0, utils.Manaus) }

type recorder struct {
	mu      sync.Mutex
	notices []simulated.Notice
}

func (r *recorder) add(n simulated.Notice) {
	r.mu.Lock()
	r.notices = append(r.notices, n)
	r.mu.Unlock()
}
func (r *recorder) all() []simulated.Notice {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]simulated.Notice(nil), r.notices...)
}

func newBank(now time.Time) (*simulated.Bank, *clock.Manual, *recorder) {
	clk := clock.NewManual(now)
	rec := &recorder{}
	return simulated.New(clk, rec.add), clk, rec
}

var payer = bank.Payer{Name: "Cliente", Document: "11122233344", Email: "c@example.test"}

func TestCreateThenGetPending(t *testing.T) {
	b, _, _ := newBank(day(3, 1))
	c, err := b.CreateCharge(ctx, bank.ChargeRequest{InvoiceID: "inv-1", Amount: 6000, DueDate: day(3, 1), Method: entities.MethodBoleto, Description: "Demo - plus monthly", Payer: payer})
	if err != nil || c.ID == "" || c.Status != bank.ChargePending || !strings.HasPrefix(c.PixCopyPaste, "SIMULADO-") || c.BoletoLine == "" {
		t.Fatalf("CreateCharge = %+v, %v", c, err)
	}
	got, err := b.GetCharge(ctx, c.ID)
	if err != nil || got.Status != bank.ChargePending || got.Amount != 6000 {
		t.Fatalf("GetCharge = %+v, %v", got, err)
	}
	if _, err := b.GetCharge(ctx, "nope"); !errors.Is(err, bank.ErrNotFound) {
		t.Fatalf("unknown charge err = %v", err)
	}
}

// Pedir de novo a cobrança da mesma fatura (uma tentativa repetida depois de uma
// resposta perdida) devolve a mesma cobrança: o cliente nunca recebe duas.
func TestCreateChargeSameInvoiceReturnsSameCharge(t *testing.T) {
	b, _, _ := newBank(day(3, 1))
	req := bank.ChargeRequest{InvoiceID: "inv-1", Amount: 6000, DueDate: day(3, 1), Method: entities.MethodPix, Payer: payer}
	first, err := b.CreateCharge(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	again, err := b.CreateCharge(ctx, req)
	if err != nil || again.ID != first.ID || again.PixCopyPaste != first.PixCopyPaste {
		t.Fatalf("segunda cobrança da mesma fatura = %+v, %v; a primeira era %s", again, err, first.ID)
	}
	other, err := b.CreateCharge(ctx, bank.ChargeRequest{InvoiceID: "inv-2", Amount: 6000, DueDate: day(3, 1), Method: entities.MethodPix, Payer: payer})
	if err != nil || other.ID == first.ID {
		t.Fatalf("outra fatura recebeu a mesma cobrança: %+v, %v", other, err)
	}
}

func TestPayCallsNoticeAndGetReturnsPaid(t *testing.T) {
	b, _, rec := newBank(day(3, 1))
	c, _ := b.CreateCharge(ctx, bank.ChargeRequest{InvoiceID: "inv-1", Amount: 6000, DueDate: day(3, 1), Method: entities.MethodPix, Payer: payer})
	if err := b.Pay(c.ID, day(3, 1)); err != nil {
		t.Fatal(err)
	}
	got, _ := b.GetCharge(ctx, c.ID)
	if got.Status != bank.ChargePaid || got.PaidAt == nil {
		t.Fatalf("after Pay: %+v", got)
	}
	if n := rec.all(); len(n) != 1 || n[0] != (simulated.Notice{Kind: "charge", ID: c.ID}) {
		t.Fatalf("notices = %+v", n)
	}
}

func TestCancelThenPayFails(t *testing.T) {
	b, _, _ := newBank(day(3, 1))
	c, _ := b.CreateCharge(ctx, bank.ChargeRequest{InvoiceID: "inv-1", Amount: 6000, DueDate: day(3, 1), Method: entities.MethodPix, Payer: payer})
	if err := b.CancelCharge(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.Pay(c.ID, day(3, 1)); err == nil {
		t.Fatal("paid a canceled charge")
	}
}

func recurrence(t *testing.T, b *simulated.Bank, payNow bool) bank.Recurrence {
	t.Helper()
	r, err := b.CreateRecurrence(ctx, bank.RecurrenceRequest{RecurrenceID: "rec-1", Amount: 6000, Period: utils.PeriodMonthly,
		FirstDueDate: day(3, 15), PayFirstNow: payNow, Description: "Demo", Payer: payer})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRecurrencePayFirstNowHasCharge(t *testing.T) {
	b, _, _ := newBank(day(3, 1))
	r := recurrence(t, b, true)
	if r.FirstChargeID == "" || r.Status != bank.RecurrencePending || !strings.HasPrefix(r.AuthorizationQR, "SIMULADO-") {
		t.Fatalf("with PayFirstNow: %+v", r)
	}
	c, _ := b.GetCharge(ctx, r.FirstChargeID)
	if c.Status != bank.ChargePending || c.Amount != 6000 {
		t.Fatalf("first charge: %+v", c)
	}
	again, _ := b.CreateRecurrence(ctx, bank.RecurrenceRequest{RecurrenceID: "rec-1", Amount: 6000, Period: utils.PeriodMonthly, FirstDueDate: day(3, 15), PayFirstNow: true})
	if again.ID != r.ID {
		t.Fatal("the same RecurrenceID created a second recurrence")
	}

	b2, _, _ := newBank(day(3, 1))
	if r2 := recurrence(t, b2, false); r2.FirstChargeID != "" {
		t.Fatalf("without PayFirstNow: %+v", r2)
	}
}

func TestPayFirstChargeAuthorizesRecurrence(t *testing.T) {
	b, _, rec := newBank(day(3, 1))
	r := recurrence(t, b, true)
	if err := b.Pay(r.FirstChargeID, day(3, 1)); err != nil {
		t.Fatal(err)
	}
	got, _ := b.GetRecurrence(ctx, r.ID)
	if got.Status != bank.RecurrenceAuthorized {
		t.Fatalf("recurrence = %s", got.Status)
	}
	n := rec.all()
	if len(n) != 2 || n[0].Kind != "charge" || n[1] != (simulated.Notice{Kind: "recurrence", ID: r.ID}) {
		t.Fatalf("notices = %+v", n)
	}
}

func TestScheduleNeedsAuthorizedRecurrence(t *testing.T) {
	b, _, _ := newBank(day(3, 5))
	r := recurrence(t, b, false)
	if _, err := b.ScheduleCharge(ctx, bank.ScheduleRequest{RecurrenceID: r.ID, InvoiceID: "inv-1", Amount: 6000, DueDate: day(3, 10)}); err == nil {
		t.Fatal("scheduled on a pending recurrence")
	}
	_ = b.Authorize(r.ID)
	if _, err := b.ScheduleCharge(ctx, bank.ScheduleRequest{RecurrenceID: r.ID, InvoiceID: "inv-1", Amount: 6000, DueDate: day(3, 10)}); err != nil {
		t.Fatal(err)
	}
}

func TestScheduleWindow(t *testing.T) {
	cases := []struct {
		due time.Time
		ok  bool
	}{
		{day(3, 11), false}, {day(3, 12), true}, {day(3, 20), true}, {day(3, 21), false},
	}
	for _, c := range cases {
		b, _, _ := newBank(day(3, 10))
		r := recurrence(t, b, false)
		_ = b.Authorize(r.ID)
		_, err := b.ScheduleCharge(ctx, bank.ScheduleRequest{RecurrenceID: r.ID, InvoiceID: "inv", Amount: 6000, DueDate: c.due})
		if c.ok && err != nil {
			t.Errorf("due %s: %v", c.due.Format("02/01"), err)
		}
		if !c.ok && !errors.Is(err, bank.ErrOutsideWindow) {
			t.Errorf("due %s: err = %v, want ErrOutsideWindow", c.due.Format("02/01"), err)
		}
	}
}

func scheduled(t *testing.T, scheduleOn, due time.Time) (*simulated.Bank, *clock.Manual, bank.Charge) {
	t.Helper()
	b, clk, _ := newBank(scheduleOn)
	r := recurrence(t, b, false)
	_ = b.Authorize(r.ID)
	c, err := b.ScheduleCharge(ctx, bank.ScheduleRequest{RecurrenceID: r.ID, InvoiceID: "inv", Amount: 6000, DueDate: due})
	if err != nil {
		t.Fatal(err)
	}
	return b, clk, c
}

func TestRetryRules(t *testing.T) {
	b, clk, c := scheduled(t, day(3, 5), day(3, 10))
	clk.Set(day(3, 10))
	if err := b.FailInsufficientFunds(c.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.GetCharge(ctx, c.ID); got.Status != bank.ChargeFailed || got.FailureReason != "insufficient_funds" {
		t.Fatalf("after failure: %+v", got)
	}
	if err := b.RetryCharge(ctx, c.ID); !errors.Is(err, bank.ErrRetryNotAllowed) {
		t.Fatalf("same-day retry err = %v", err)
	}
	for d := 11; d <= 13; d++ {
		clk.Set(day(3, d))
		if err := b.RetryCharge(ctx, c.ID); err != nil {
			t.Fatalf("retry on %d/03: %v", d, err)
		}
		if got, _ := b.GetCharge(ctx, c.ID); got.Status != bank.ChargePending {
			t.Fatalf("after retry: %s", got.Status)
		}
		_ = b.FailInsufficientFunds(c.ID)
	}
	clk.Set(day(3, 14))
	if err := b.RetryCharge(ctx, c.ID); !errors.Is(err, bank.ErrRetryNotAllowed) {
		t.Fatalf("fourth retry err = %v", err)
	}

	b2, clk2, c2 := scheduled(t, day(3, 5), day(3, 10))
	clk2.Set(day(3, 10))
	_ = b2.FailInsufficientFunds(c2.ID)
	clk2.Set(day(3, 18))
	if err := b2.RetryCharge(ctx, c2.ID); !errors.Is(err, bank.ErrRetryNotAllowed) {
		t.Fatalf("retry after the window err = %v", err)
	}
}

func TestCancelByPayerFails(t *testing.T) {
	b, _, c := scheduled(t, day(3, 5), day(3, 10))
	if err := b.CancelByPayer(c.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.GetCharge(ctx, c.ID); got.Status != bank.ChargeFailed || got.FailureReason != "canceled_by_payer" {
		t.Fatalf("after CancelByPayer: %+v", got)
	}
}

func TestRevokeCancelsScheduledCharges(t *testing.T) {
	b, _, _ := newBank(day(3, 5))
	r := recurrence(t, b, false)
	_ = b.Authorize(r.ID)
	c, err := b.ScheduleCharge(ctx, bank.ScheduleRequest{RecurrenceID: r.ID, InvoiceID: "inv", Amount: 6000, DueDate: day(3, 10)})
	if err != nil {
		t.Fatal(err)
	}
	recID := r.ID
	if err := b.Revoke(recID); err != nil {
		t.Fatal(err)
	}
	if r, _ := b.GetRecurrence(ctx, recID); r.Status != bank.RecurrenceRevoked {
		t.Fatalf("recurrence = %s", r.Status)
	}
	if got, _ := b.GetCharge(ctx, c.ID); got.Status != bank.ChargeCanceled {
		t.Fatalf("scheduled charge = %s", got.Status)
	}
}

func TestPendingRecurrenceExpires(t *testing.T) {
	b, clk, _ := newBank(day(3, 1))
	r := recurrence(t, b, false)
	clk.Advance(6 * 24 * time.Hour)
	if got, _ := b.GetRecurrence(ctx, r.ID); got.Status != bank.RecurrencePending {
		t.Fatalf("day 6: %s", got.Status)
	}
	clk.Advance(24 * time.Hour)
	if got, _ := b.GetRecurrence(ctx, r.ID); got.Status != bank.RecurrenceDeclined {
		t.Fatalf("day 7: %s", got.Status)
	}
}

func TestDeclineAndCancelRecurrence(t *testing.T) {
	b, _, _ := newBank(day(3, 1))
	r := recurrence(t, b, false)
	if err := b.Decline(r.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.GetRecurrence(ctx, r.ID); got.Status != bank.RecurrenceDeclined {
		t.Fatalf("after Decline: %s", got.Status)
	}
	b2, _, _ := newBank(day(3, 1))
	r2 := recurrence(t, b2, false)
	_ = b2.Authorize(r2.ID)
	if err := b2.CancelRecurrence(ctx, r2.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := b2.GetRecurrence(ctx, r2.ID); got.Status != bank.RecurrenceCanceled {
		t.Fatalf("after Cancel: %s", got.Status)
	}
}

// O banco simulado vive na memória da api, e o Postgres guarda as faturas com o id da
// cobrança. Depois de reiniciar a api, um banco novo não pode repetir um id antigo, ou a
// fatura nova bate no índice único de bank_charge_id.
func TestIDsDoNotRepeatAfterRestart(t *testing.T) {
	before, _, _ := newBank(day(3, 1))
	after, _, _ := newBank(day(3, 1))
	req := bank.ChargeRequest{InvoiceID: "inv-1", Amount: 6000, DueDate: day(3, 1), Method: entities.MethodPix, Payer: payer}
	c1, _ := before.CreateCharge(ctx, req)
	c2, _ := after.CreateCharge(ctx, req)
	if c1.ID == c2.ID {
		t.Fatalf("os dois bancos geraram o mesmo id: %s", c1.ID)
	}
	r1 := recurrence(t, before, false)
	r2 := recurrence(t, after, false)
	if r1.ID == r2.ID {
		t.Fatalf("os dois bancos geraram a mesma recorrência: %s", r1.ID)
	}
}
