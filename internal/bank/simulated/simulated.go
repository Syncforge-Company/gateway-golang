// O pacote simulated é um banco em memória para o desenvolvimento e os testes. É um
// adaptador de verdade, não um mock de teste: recusa o que o banco recusaria (uma
// cobrança fora da janela de 2 a 10 dias, uma nova tentativa além do que o Pix
// Automático permite) e manda os mesmos avisos que um banco de verdade, pela função notify.
package simulated

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Notice é o que o webhook do banco diria: "algo mudou nesta cobrança ou recorrência,
// venha conferir".
type Notice struct {
	Kind string // "charge" ou "recurrence"
	ID   string
}

type simCharge struct {
	bank.Charge
	invoiceID    string
	recurrenceID string
	dueDate      time.Time
	retries      int
	failedAt     time.Time
	first        bool // o pagamento imediato de um QR de "pagar agora e autorizar"
}

type simRecurrence struct {
	bank.Recurrence
	ourID string
}

// Bank pode ser usado por várias goroutines ao mesmo tempo.
type Bank struct {
	mu        sync.Mutex
	clk       clock.Clock
	notify    func(Notice)
	run       string // sorteado em New: os ids não se repetem depois de reiniciar a api
	seq       int
	charges   map[string]*simCharge
	recs      map[string]*simRecurrence
	byOurRec  map[string]string // id da nossa recorrência → id no banco
	byInvoice map[string]string // id da fatura → id da cobrança (avulsa ou agendada)
}

var _ bank.Provider = (*Bank)(nil)

// New cria um banco vazio. notify pode ser nil.
func New(clk clock.Clock, notify func(Notice)) *Bank {
	if notify == nil {
		notify = func(Notice) {}
	}
	run := make([]byte, 3)
	_, _ = rand.Read(run)
	return &Bank{clk: clk, notify: notify, run: hex.EncodeToString(run), charges: map[string]*simCharge{}, recs: map[string]*simRecurrence{},
		byOurRec: map[string]string{}, byInvoice: map[string]string{}}
}

func (b *Bank) nextID(prefix string) string {
	b.seq++
	return fmt.Sprintf(idPrefix+"%s-%s-%d", prefix, b.run, b.seq)
}

// send entrega os avisos fora da trava: quem recebe pode chamar o banco de volta.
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

// CreateCharge cria uma cobrança avulsa. A mesma fatura devolve a mesma cobrança.
func (b *Bank) CreateCharge(_ context.Context, req bank.ChargeRequest) (bank.Charge, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if id, ok := b.byInvoice[req.InvoiceID]; ok && req.InvoiceID != "" {
		return b.charges[id].Charge, nil
	}
	c := b.newCharge(req.InvoiceID, req.Amount, req.DueDate, req.Method)
	b.byInvoice[req.InvoiceID] = c.ID
	return c.Charge, nil
}

// GetCharge devolve a cobrança.
func (b *Bank) GetCharge(_ context.Context, id string) (bank.Charge, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.charges[id]
	if !ok {
		return bank.Charge{}, bank.ErrNotFound
	}
	return c.Charge, nil
}

// BoletoPDF devolve um PDF de mentira para um boleto simulado (para testar a rota do PDF
// sem o Inter).
func (b *Bank) BoletoPDF(_ context.Context, id string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.charges[id]
	if !ok || c.BoletoLine == "" {
		return nil, bank.ErrNotFound
	}
	return []byte("%PDF-1.4\n% boleto simulado " + id + "\n%%EOF\n"), nil
}

// CancelCharge cancela uma cobrança ainda não paga.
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

// CreateRecurrence cria a recorrência e o seu QR de autorização (e a primeira cobrança,
// quando o QR também paga). O mesmo RecurrenceID devolve a mesma recorrência.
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

// expire recusa uma recorrência pendente que passou da validade (o banco faz isso sozinho).
func (b *Bank) expire(r *simRecurrence) {
	if r.Status == bank.RecurrencePending && !b.clk.Now().Before(r.ExpiresAt) {
		r.Status = bank.RecurrenceDeclined
	}
}

// GetRecurrence devolve a recorrência.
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

// CancelRecurrence encerra uma recorrência pendente ou autorizada e as cobranças pendentes dela.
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

// ScheduleCharge agenda o débito de um período: só numa recorrência autorizada e com o
// vencimento de 2 a 10 dias à frente (datas de Manaus). A mesma fatura devolve a mesma cobrança.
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

// RetryCharge pede uma nova tentativa de um débito que falhou: uma por dia depois da
// falha, no máximo 3, até 7 dias depois do vencimento.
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

// --- comandos para desenvolvimento e testes: o que o cliente ou o banco fariam ---

// Pay paga uma cobrança pendente. Pagar a primeira cobrança de um QR de "pagar e
// autorizar" também autoriza a recorrência dele.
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

// FailInsufficientFunds faz um débito pendente falhar por falta de saldo.
func (b *Bank) FailInsufficientFunds(chargeID string) error {
	return b.fail(chargeID, "insufficient_funds")
}

// CancelByPayer faz falhar um débito agendado que o cliente cancelou no app do banco.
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

// Authorize é o cliente autorizando no app do banco.
func (b *Bank) Authorize(recurrenceID string) error {
	return b.moveRecurrence(recurrenceID, bank.RecurrencePending, bank.RecurrenceAuthorized)
}

// Decline é o cliente recusando no app do banco.
func (b *Bank) Decline(recurrenceID string) error {
	return b.moveRecurrence(recurrenceID, bank.RecurrencePending, bank.RecurrenceDeclined)
}

// Revoke é o cliente revogando uma autorização no app do banco; as cobranças agendadas
// dela também são canceladas.
func (b *Bank) Revoke(recurrenceID string) error {
	return b.moveRecurrence(recurrenceID, bank.RecurrenceAuthorized, bank.RecurrenceRevoked)
}

// idPrefix abre todo id do banco simulado.
const idPrefix = "sim-"

// Owns diz se o id é do banco simulado.
func (b *Bank) Owns(id string) bool { return strings.HasPrefix(id, idPrefix) }

// Owns diz se o id é do banco simulado.
func (c *Client) Owns(id string) bool { return strings.HasPrefix(id, idPrefix) }
