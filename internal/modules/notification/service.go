// O pacote notification manda os e-mails de cobrança com a marca de cada aplicação: nome
// do remetente, responder-para e o nome da aplicação no assunto e no texto. Os modelos
// ficam embutidos no binário.
package notification

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

//go:embed templates/*.html
var templatesFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "templates/*.html"))

// Email é uma mensagem. O endereço de envio é o do gateway (GATEWAY_SMTP_FROM).
type Email struct {
	FromName string
	ReplyTo  string
	To       string
	Subject  string
	HTML     string
}

// Sender manda um e-mail.
type Sender interface {
	Send(ctx context.Context, e Email) error
}

// MemorySender guarda os e-mails (testes e desenvolvimento).
type MemorySender struct {
	mu   sync.Mutex
	Sent []Email
}

// Send registra o e-mail.
func (m *MemorySender) Send(_ context.Context, e Email) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Sent = append(m.Sent, e)
	return nil
}

// All devolve uma cópia do que foi enviado.
func (m *MemorySender) All() []Email {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Email(nil), m.Sent...)
}

// LogSender só registra no log que um e-mail sairia (SMTP não configurado). O endereço
// e o conteúdo não vão para o log.
type LogSender struct{ Logger *slog.Logger }

// Send registra o assunto no log.
func (l LogSender) Send(_ context.Context, e Email) error {
	if l.Logger != nil {
		l.Logger.Info("e-mail não enviado (SMTP não configurado)", "subject", e.Subject)
	}
	return nil
}

// Apps é o que os e-mails precisam do cadastro.
type Apps interface {
	ByID(ctx context.Context, id string) (entities.Application, error)
}

// Customers acha o e-mail do cliente (os eventos não o levam).
type Customers interface {
	CustomerFor(ctx context.Context, tx pgx.Tx, appID, ref string) (entities.Customer, error)
}

// Notifier transforma eventos em e-mails.
type Notifier struct {
	Apps      Apps
	Customers Customers
	Sender    Sender
}

// assuntos dos eventos que mandam e-mail; %s é o nome da aplicação.
var subjects = map[string]string{
	"subscription.trial_ending":    "Seu teste do %s está acabando",
	"invoice.created":              "Sua fatura do %s",
	"invoice.due_soon":             "Sua fatura do %s vence em breve",
	"invoice.paid":                 "Pagamento confirmado - %s",
	"invoice.payment_failed":       "Não conseguimos fazer o débito do %s",
	"subscription.past_due":        "Pagamento em atraso - %s",
	"subscription.canceled":        "Sua assinatura do %s foi cancelada",
	"subscription.reactivated":     "Sua assinatura do %s está ativa de novo",
	"subscription.autopay_revoked": "Pix Automático do %s cancelado",
	"subscription.plan_changed":    "Autorize o novo valor do %s",
}

type emailData struct {
	AppName, PanelURL, CustomerName   string
	Amount, Price, DueDate, PeriodEnd string
	TrialEnd, NextRetry               string
	Pix, BoletoLine, BoletoURL        string
	Days                              int
	Debit                             bool
}

func formatDate(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return utils.LocalDate(*t).Format("02/01/2006")
}

// HandleEvent manda o e-mail de um evento, se esse evento tiver um.
func (n *Notifier) HandleEvent(ctx context.Context, tx pgx.Tx, msg rabbitmq.Message) error {
	var ev event.Event
	if err := json.Unmarshal(msg.Body, &ev); err != nil {
		return fmt.Errorf("evento inválido: %w", rabbitmq.ErrPermanent)
	}
	subject, ok := subjects[ev.Type]
	if !ok {
		return nil
	}
	tmpl := ev.Type
	if ev.Type == "subscription.plan_changed" {
		if ev.Subscription.Autopay == nil || ev.Subscription.Autopay.Status != string(entities.RecurrencePending) {
			return nil
		}
		tmpl = "autopay.pending"
	}

	a, err := n.Apps.ByID(ctx, ev.ApplicationID)
	if err != nil {
		return err
	}
	c, err := n.Customers.CustomerFor(ctx, tx, ev.ApplicationID, ev.CustomerRef)
	if err != nil {
		return err
	}

	d := emailData{
		AppName: a.Name, PanelURL: a.PanelURL, CustomerName: c.Name,
		Price: utils.Cents(ev.Subscription.PriceCents).String(), PeriodEnd: formatDate(ev.Subscription.CurrentPeriodEnd),
		TrialEnd: formatDate(ev.Subscription.TrialEndsAt),
	}
	if ev.Subscription.TrialEndsAt != nil {
		d.Days = utils.DaysBetween(ev.OccurredAt, *ev.Subscription.TrialEndsAt)
	}
	if inv := ev.Invoice; inv != nil {
		d.Amount = utils.Cents(inv.AmountCents).String()
		d.DueDate = formatDate(&inv.DueDate)
		d.NextRetry = formatDate(inv.NextRetryDate)
		d.Pix, d.BoletoLine, d.BoletoURL = inv.PixCopyPaste, inv.BoletoLine, inv.BoletoURL
		d.Debit = inv.Method == string(entities.MethodAutomatic) && inv.PixCopyPaste == ""
	}

	var body bytes.Buffer
	t, err := templates.Clone()
	if err != nil {
		return err
	}
	if _, err := t.AddParseTree("body", templates.Lookup(tmpl).Tree); err != nil {
		return err
	}
	if err := t.ExecuteTemplate(&body, "layout", d); err != nil {
		return fmt.Errorf("e-mail %s: %w", ev.Type, err)
	}
	return n.Sender.Send(ctx, Email{
		FromName: a.SenderName, ReplyTo: a.ReplyTo, To: c.Email,
		Subject: fmt.Sprintf(subject, a.Name), HTML: body.String(),
	})
}
