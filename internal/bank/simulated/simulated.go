// Package simulated is an in-memory bank for development and tests. It is a real
// adapter, not a test mock: it refuses what the bank would refuse (a charge outside
// the 2–10 day window, a retry beyond what the Pix Automático allows), and it sends
// the same notices a real bank would, through the notify function.
package simulated

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Notice is what the bank's webhook would say: "something changed on this charge or
// recurrence, come and check".
type Notice struct {
	Kind string // "charge" or "recurrence"
	ID   string
}

type simCharge struct {
	bank.Charge
	invoiceID    string
	recurrenceID string
	dueDate      time.Time
	retries      int
	failedAt     time.Time
	first        bool // the immediate payment of a "pay now and authorize" QR
}

type simRecurrence struct {
	bank.Recurrence
	ourID string
}

// Bank is safe for concurrent use.
type Bank struct {
	mu        sync.Mutex
	clk       clock.Clock
	notify    func(Notice)
	seq       int
	charges   map[string]*simCharge
	recs      map[string]*simRecurrence
	byOurRec  map[string]string // our recurrence id → bank id
	byInvoice map[string]string // invoice id → scheduled charge id
}

var _ bank.Provider = (*Bank)(nil)

// New creates an empty bank. notify may be nil.
func New(clk clock.Clock, notify func(Notice)) *Bank {
	if notify == nil {
		notify = func(Notice) {}
	}
	return &Bank{clk: clk, notify: notify, charges: map[string]*simCharge{}, recs: map[string]*simRecurrence{},
		byOurRec: map[string]string{}, byInvoice: map[string]string{}}
}

func (b *Bank) nextID(prefix string) string {
	b.seq++
	return fmt.Sprintf("sim-%s-%d", prefix, b.seq)
}

// send delivers notices outside the lock: the receiver may call the bank back.
func (b *Bank) send(notices ...Notice) {
	for _, n := range notices {
		b.notify(n)
	}
}

func (b *Bank) newCharge(invoiceID string, amount utils.Cents, due time.Time, method entities.Method) *simCharge {
	id := b.nextID("ch")
	c := &simCharge{Charge: bank.Charge{ID: id, Status: bank.ChargePending, Amount: amount,
		PixCopyPaste: "SIMULADO-PIX-" + id}, invoiceID: invoiceID, dueDate: due}
	if method == entities.MethodBoleto {
		c.BoletoLine = "00190.00009 SIMULADO " + id
		c.BoletoURL = "https://banco.simulado/boletos/" + id
	}
	b.charges[id] = c
	return c
}

// CreateCharge creates a one-off charge.
func (b *Bank) CreateCharge(_ context.Context, req bank.ChargeRequest) (bank.Charge, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.newCharge(req.InvoiceID, req.Amount, req.DueDate, req.Method).Charge, nil
}

// GetCharge returns the charge.
func (b *Bank) GetCharge(_ context.Context, id string) (bank.Charge, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.charges[id]
	if !ok {
		return bank.Charge{}, bank.ErrNotFound
	}
	return c.Charge, nil
}

// CancelCharge cancels a charge not yet paid.
func (b *Bank) CancelCharge(_ context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.charges[id]
	if !ok {
		return bank.ErrNotFound
	}
	if c.Status == bank.ChargePaid {
		return errors.New("banco simulado: cobrança já paga")
	}
	c.Status = bank.ChargeCanceled
	return nil
}

// CreateRecurrence creates the recurrence and its authorization QR (and the first
// charge, when the QR also pays). The same RecurrenceID returns the same recurrence.
func (b *Bank) CreateRecurrence(_ context.Context, req bank.RecurrenceRequest) (bank.Recurrence, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if id, ok := b.byOurRec[req.RecurrenceID]; ok && req.RecurrenceID != "" {
		return b.recs[id].Recurrence, nil
	}
	id := b.nextID("rec")
	r := &simRecurrence{ourID: req.RecurrenceID, Recurrence: bank.Recurrence{
		ID: id, Status: bank.RecurrencePending, AuthorizationQR: "SIMULADO-AUT-" + id,
		ExpiresAt: b.clk.Now().AddDate(0, 0, utils.AutoAuthorizationValidDays),
	}}
	if req.PayFirstNow {
		c := b.newCharge("", req.Amount, utils.LocalDate(b.clk.Now()), entities.MethodPix)
		c.recurrenceID, c.first = id, true
		r.FirstChargeID = c.ID
	}
	b.recs[id] = r
	if req.RecurrenceID != "" {
		b.byOurRec[req.RecurrenceID] = id
	}
	return r.Recurrence, nil
}

// expire declines a pending recurrence past its validity (the bank does it on its own).
func (b *Bank) expire(r *simRecurrence) {
	if r.Status == bank.RecurrencePending && !b.clk.Now().Before(r.ExpiresAt) {
		r.Status = bank.RecurrenceDeclined
	}
}

// GetRecurrence returns the recurrence.
func (b *Bank) GetRecurrence(_ context.Context, id string) (bank.Recurrence, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.recs[id]
	if !ok {
		return bank.Recurrence{}, bank.ErrNotFound
	}
	b.expire(r)
	return r.Recurrence, nil
}

func (b *Bank) cancelPendingCharges(recID string) {
	for _, c := range b.charges {
		if c.recurrenceID == recID && c.Status == bank.ChargePending {
			c.Status = bank.ChargeCanceled
		}
	}
}

// CancelRecurrence ends a pending or authorized recurrence and its pending charges.
func (b *Bank) CancelRecurrence(_ context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.recs[id]
	if !ok {
		return bank.ErrNotFound
	}
	if r.Status == bank.RecurrencePending || r.Status == bank.RecurrenceAuthorized {
		r.Status = bank.RecurrenceCanceled
		b.cancelPendingCharges(id)
	}
	return nil
}

// ScheduleCharge schedules a period's debit: only on an authorized recurrence and with
// the due date 2 to 10 days ahead (Manaus dates). The same invoice returns the same charge.
func (b *Bank) ScheduleCharge(_ context.Context, req bank.ScheduleRequest) (bank.Charge, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.recs[req.RecurrenceID]
	if !ok {
		return bank.Charge{}, bank.ErrNotFound
	}
	if id, ok := b.byInvoice[req.InvoiceID]; ok {
		return b.charges[id].Charge, nil
	}
	if r.Status != bank.RecurrenceAuthorized {
		return bank.Charge{}, bank.ErrNotAuthorized
	}
	days := utils.DaysBetween(b.clk.Now(), req.DueDate)
	if days < utils.AutoLeadMinDays || days > utils.AutoLeadMaxDays {
		return bank.Charge{}, bank.ErrOutsideWindow
	}
	c := b.newCharge(req.InvoiceID, req.Amount, utils.LocalDate(req.DueDate), entities.MethodAutomatic)
	c.recurrenceID = r.ID
	c.PixCopyPaste = ""
	b.byInvoice[req.InvoiceID] = c.ID
	return c.Charge, nil
}

// RetryCharge requests a new attempt of a failed debit: one per day after the
// failure, at most 3, up to 7 days after the due date.
func (b *Bank) RetryCharge(_ context.Context, chargeID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.charges[chargeID]
	if !ok {
		return bank.ErrNotFound
	}
	today := utils.LocalDate(b.clk.Now())
	windowEnd := utils.AddDays(c.dueDate, utils.AutoRetryWindowDays)
	if c.Status != bank.ChargeFailed || c.retries >= utils.AutoMaxRetries ||
		!today.After(utils.LocalDate(c.failedAt)) || today.After(windowEnd) {
		return bank.ErrRetryNotAllowed
	}
	c.retries++
	c.Status = bank.ChargePending
	c.FailureReason = ""
	return nil
}

// --- commands for development and tests: what the customer or the bank would do ---

// Pay pays a pending charge. Paying the first charge of a "pay and authorize" QR also
// authorizes its recurrence.
func (b *Bank) Pay(chargeID string, at time.Time) error {
	b.mu.Lock()
	c, ok := b.charges[chargeID]
	if !ok {
		b.mu.Unlock()
		return bank.ErrNotFound
	}
	if c.Status != bank.ChargePending {
		b.mu.Unlock()
		return fmt.Errorf("banco simulado: cobrança %s está %s", chargeID, c.Status)
	}
	c.Status = bank.ChargePaid
	c.PaidAt = &at
	notices := []Notice{{Kind: "charge", ID: chargeID}}
	if r, ok := b.recs[c.recurrenceID]; ok && c.first && r.Status == bank.RecurrencePending {
		r.Status = bank.RecurrenceAuthorized
		notices = append(notices, Notice{Kind: "recurrence", ID: r.ID})
	}
	b.mu.Unlock()
	b.send(notices...)
	return nil
}

func (b *Bank) fail(chargeID, reason string) error {
	b.mu.Lock()
	c, ok := b.charges[chargeID]
	if !ok {
		b.mu.Unlock()
		return bank.ErrNotFound
	}
	if c.Status != bank.ChargePending {
		b.mu.Unlock()
		return fmt.Errorf("banco simulado: cobrança %s está %s", chargeID, c.Status)
	}
	c.Status = bank.ChargeFailed
	c.FailureReason = reason
	c.failedAt = b.clk.Now()
	b.mu.Unlock()
	b.send(Notice{Kind: "charge", ID: chargeID})
	return nil
}

// FailInsufficientFunds fails a pending debit for lack of funds.
func (b *Bank) FailInsufficientFunds(chargeID string) error {
	return b.fail(chargeID, "insufficient_funds")
}

// CancelByPayer fails a scheduled debit the customer canceled in the bank app.
func (b *Bank) CancelByPayer(chargeID string) error { return b.fail(chargeID, "canceled_by_payer") }

func (b *Bank) moveRecurrence(id string, from, to bank.BankRecurrenceStatus) error {
	b.mu.Lock()
	r, ok := b.recs[id]
	if !ok {
		b.mu.Unlock()
		return bank.ErrNotFound
	}
	b.expire(r)
	if r.Status != from {
		b.mu.Unlock()
		return fmt.Errorf("banco simulado: recorrência %s está %s", id, r.Status)
	}
	r.Status = to
	if to == bank.RecurrenceRevoked {
		b.cancelPendingCharges(id)
	}
	b.mu.Unlock()
	b.send(Notice{Kind: "recurrence", ID: id})
	return nil
}

// Authorize is the customer authorizing in the bank app.
func (b *Bank) Authorize(recurrenceID string) error {
	return b.moveRecurrence(recurrenceID, bank.RecurrencePending, bank.RecurrenceAuthorized)
}

// Decline is the customer refusing in the bank app.
func (b *Bank) Decline(recurrenceID string) error {
	return b.moveRecurrence(recurrenceID, bank.RecurrencePending, bank.RecurrenceDeclined)
}

// Revoke is the customer revoking an authorization in the bank app; its scheduled
// charges are canceled too.
func (b *Bank) Revoke(recurrenceID string) error {
	return b.moveRecurrence(recurrenceID, bank.RecurrenceAuthorized, bank.RecurrenceRevoked)
}
