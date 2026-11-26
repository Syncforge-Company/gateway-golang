// O pacote autopay é o Pix Automático: o cliente autoriza um valor fixo uma vez e, a
// cada período, o gateway agenda o débito no banco. Sem uma autorização válida, ou tarde
// demais para a antecedência mínima, o período cai numa fatura avulsa. Os casos de uso
// estão nos arquivos usecase_*.go.
package autopay

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/application"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Subscriptions é o que o Pix Automático precisa das assinaturas (o
// subscription.Repository tem). Declarada aqui, onde é usada: o módulo subscription
// chama este, então este não pode importá-lo de volta.
type Subscriptions interface {
	GetForUpdate(ctx context.Context, tx pgx.Tx, appID, customerRef string) (entities.Subscription, error)
	GetByIDForUpdate(ctx context.Context, tx pgx.Tx, id string) (entities.Subscription, error)
	Insert(ctx context.Context, tx pgx.Tx, s *entities.Subscription) error
	Save(ctx context.Context, tx pgx.Tx, s entities.Subscription, oldVersion int64) error
}

// Service guarda os casos de uso do Pix Automático.
type Service struct {
	Pool          *pgxpool.Pool
	Repo          Repository
	Subscriptions Subscriptions
	Invoices      *invoice.Service
	Apps          *application.Service
	Bank          bank.Provider
	Events        *event.Publisher
	Clock         clock.Clock
	Defaults      utils.Policy
}

// Authorization é o que a aplicação mostra ao cliente para autorizar o Pix Automático:
// o QR, até quando ele vale e a primeira fatura, quando o mesmo QR também paga o
// primeiro período.
type Authorization struct {
	Recurrence   entities.Recurrence
	QR           string
	ExpiresAt    time.Time
	FirstInvoice *entities.Invoice
}

// SubscribeInput é um cliente assinando com Pix Automático: a aplicação manda o plano,
// o período e o preço.
type SubscribeInput struct {
	Customer entities.Customer
	Plan     utils.PlanCode
	Period   utils.Period
	Price    utils.Cents
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, fn)
}

func customerNotFound(err error) error {
	if errors.Is(err, database.ErrNotFound) {
		return utils.ErrCustomerNotFound
	}
	return err
}

// loadForApp trava a assinatura do cliente na aplicação da chamada.
func (s *Service) loadForApp(ctx context.Context, tx pgx.Tx, a entities.Application, ref string) (entities.Subscription, error) {
	sub, err := s.Subscriptions.GetForUpdate(ctx, tx, a.ID, ref)
	return sub, customerNotFound(err)
}

// loadOrCreate trava a assinatura do cliente e a cria (já sem teste) quando o cliente é novo.
func (s *Service) loadOrCreate(ctx context.Context, tx pgx.Tx, a entities.Application, c entities.Customer, plan utils.PlanCode) (entities.Subscription, error) {
	sub, err := s.Subscriptions.GetForUpdate(ctx, tx, a.ID, c.Ref)
	if errors.Is(err, database.ErrNotFound) {
		sub = entities.NewWithoutTrial(a.ID, c, plan, s.now())
		err = s.Subscriptions.Insert(ctx, tx, &sub)
	}
	return sub, err
}

// newRecurrence grava uma recorrência pendente e a cria no banco. O banco usa o nosso
// id, então repetir a chamada depois de um commit que falhou devolve a mesma recorrência.
func (s *Service) newRecurrence(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription,
	plan utils.PlanCode, period utils.Period, amount utils.Cents, start entities.AutopayStart) (Authorization, error) {
	now := s.now()
	rec := entities.Recurrence{
		ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: plan, Period: period, AmountCents: amount,
		FirstDueDate: start.FirstAutoDue, PayFirstNow: start.PayNow, Status: entities.RecurrencePending,
		ExpiresAt: now.AddDate(0, 0, utils.AutoAuthorizationValidDays),
	}
	if err := s.Repo.Insert(ctx, tx, &rec); err != nil {
		return Authorization{}, err
	}
	br, err := s.Bank.CreateRecurrence(ctx, bank.RecurrenceRequest{
		RecurrenceID: rec.ID, Amount: amount, Period: period, FirstDueDate: start.FirstAutoDue, PayFirstNow: start.PayNow,
		Description: fmt.Sprintf("%s - %s %s", a.Name, plan, period), Payer: invoice.PayerOf(sub),
	})
	if err != nil {
		return Authorization{}, fmt.Errorf("banco: criar recorrência: %w", err)
	}
	rec.BankRecurrenceID = br.ID
	if err := s.Repo.Update(ctx, tx, rec); err != nil {
		return Authorization{}, err
	}
	auth := Authorization{Recurrence: rec, QR: br.AuthorizationQR, ExpiresAt: rec.ExpiresAt}

	if start.PayNow {
		today := utils.LocalDate(now)
		inv := entities.Invoice{
			ApplicationID: a.ID, SubscriptionID: sub.ID, Plan: plan, Period: period, AmountCents: amount,
			Method: entities.MethodAutomatic, DueDate: today, PeriodStart: start.PeriodStart,
			PeriodEnd: utils.NextDueDate(start.PeriodStart, period, start.PeriodStart.Day()), Status: entities.InvoiceOpen,
			BankChargeID: br.FirstChargeID, PixCopyPaste: br.AuthorizationQR,
		}
		if err := s.Invoices.Repo.Insert(ctx, tx, &inv); err != nil {
			return Authorization{}, err
		}
		auth.FirstInvoice = &inv
		if err := s.Events.Publish(ctx, tx, a, "invoice.created", sub, &inv); err != nil {
			return Authorization{}, err
		}
	}
	return auth, nil
}

// pendingAuthorization remonta a autorização de uma recorrência que ainda espera.
func (s *Service) pendingAuthorization(ctx context.Context, tx pgx.Tx, rec entities.Recurrence) (Authorization, error) {
	br, err := s.Bank.GetRecurrence(ctx, rec.BankRecurrenceID)
	if err != nil {
		return Authorization{}, fmt.Errorf("banco: consultar recorrência: %w", err)
	}
	auth := Authorization{Recurrence: rec, QR: br.AuthorizationQR, ExpiresAt: rec.ExpiresAt}
	if rec.PayFirstNow {
		if inv, err := s.Invoices.Repo.OpenFor(ctx, tx, rec.SubscriptionID); err == nil && inv.Method == entities.MethodAutomatic {
			auth.FirstInvoice = &inv
		}
	}
	return auth, nil
}

// Live devolve a recorrência viva, ou ok=false quando não há.
func (s *Service) Live(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, bool, error) {
	rec, err := s.Repo.LiveFor(ctx, tx, subID)
	if errors.Is(err, database.ErrNotFound) {
		return entities.Recurrence{}, false, nil
	}
	return rec, err == nil, err
}

// CancelLive cancela a recorrência viva da assinatura, primeiro no banco e depois aqui,
// junto com qualquer fatura automática ainda em aberto: nada mais é debitado.
func (s *Service) CancelLive(ctx context.Context, tx pgx.Tx, subID string) error {
	rec, ok, err := s.Live(ctx, tx, subID)
	if err != nil || !ok {
		return err
	}
	if rec.BankRecurrenceID != "" {
		if err := s.Bank.CancelRecurrence(ctx, rec.BankRecurrenceID); err != nil {
			return fmt.Errorf("banco: cancelar recorrência: %w", err)
		}
	}
	if _, err := rec.Cancel(s.now()); err != nil {
		return err
	}
	if err := s.Repo.Update(ctx, tx, rec); err != nil {
		return err
	}
	return s.Invoices.CancelOpenAutomatic(ctx, tx, subID)
}

// Replace troca o valor autorizado depois de uma mudança de preço: a recorrência antiga
// é cancelada primeiro no banco (o valor antigo nunca é debitado) e depois uma nova
// espera o cliente. Sem recorrência viva, não há nada a fazer.
func (s *Service) Replace(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription) (*Authorization, error) {
	if _, ok, err := s.Live(ctx, tx, sub.ID); err != nil || !ok {
		return nil, err
	}
	if err := s.CancelLive(ctx, tx, sub.ID); err != nil {
		return nil, err
	}
	start := entities.PlanAutopay(sub, sub.Period, s.now())
	start.PayNow = false // o período já está pago ou faturado: só autoriza
	auth, err := s.newRecurrence(ctx, tx, a, sub, sub.Plan, sub.Period, sub.PriceCents, start)
	if err != nil {
		return nil, err
	}
	return &auth, nil
}

// ScheduleRenewal tenta a fatura automática dentro de um savepoint: se o banco recusar
// a janela ou a autorização, o savepoint é desfeito e quem chamou cai numa fatura avulsa.
func (s *Service) ScheduleRenewal(ctx context.Context, tx pgx.Tx, a entities.Application, sub entities.Subscription, live entities.Recurrence) (bool, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = sp.Rollback(ctx) }()

	inv := invoice.Renewal(a, sub, entities.MethodAutomatic)
	if err := s.Invoices.Repo.Insert(ctx, sp, &inv); err != nil {
		return false, err
	}
	ch, err := s.Bank.ScheduleCharge(ctx, bank.ScheduleRequest{
		RecurrenceID: live.BankRecurrenceID, InvoiceID: inv.ID, Amount: inv.AmountCents, DueDate: inv.DueDate,
	})
	if errors.Is(err, bank.ErrOutsideWindow) || errors.Is(err, bank.ErrNotAuthorized) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("banco: agendar cobrança: %w", err)
	}
	inv.BankChargeID = ch.ID
	if err := s.Invoices.Repo.Update(ctx, sp, inv); err != nil {
		return false, err
	}
	if err := s.Events.Publish(ctx, sp, a, "invoice.created", sub, &inv); err != nil {
		return false, err
	}
	return true, sp.Commit(ctx)
}

func (s *Service) listInvoices(ctx context.Context, fn func(pgx.Tx) ([]entities.Invoice, error)) ([]entities.Invoice, error) {
	var out []entities.Invoice
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = fn(tx)
		return err
	})
	return out, err
}
