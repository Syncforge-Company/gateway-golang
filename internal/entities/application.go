// O pacote entities guarda as entidades do gateway e as suas regras: a aplicação
// (inquilino), a assinatura, a fatura e a recorrência do Pix Automático. Sem banco
// de dados, sem HTTP e sem relógio global: o "agora" é sempre um parâmetro.
package entities

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// PolicyOverrides guarda só os valores que uma aplicação mudou em relação ao padrão do
// gateway (gravado como JSON, sem os campos vazios).
type PolicyOverrides struct {
	TrialDays         *int  `json:"trial_days,omitempty"`
	InvoiceLeadDays   *int  `json:"invoice_lead_days,omitempty"`
	GraceDays         *int  `json:"grace_days,omitempty"`
	DueReminderDays   *int  `json:"due_reminder_days,omitempty"`
	TrialReminderDays []int `json:"trial_reminder_days,omitempty"`
}

// Application é uma aplicação da SyncForge cadastrada.
type Application struct {
	ID                 string
	Slug               string
	Name               string
	EventsURL          string
	SenderName         string
	ReplyTo            string
	PanelURL           string
	InvoiceDescription string
	Overrides          PolicyOverrides
	Active             bool
}

// Policy é a política efetiva da aplicação: o padrão com as alterações dela.
func (a Application) Policy(defaults utils.Policy) utils.Policy {
	p := defaults
	o := a.Overrides
	if o.TrialDays != nil {
		p.TrialDays = *o.TrialDays
	}
	if o.InvoiceLeadDays != nil {
		p.InvoiceLeadDays = *o.InvoiceLeadDays
	}
	if o.GraceDays != nil {
		p.GraceDays = *o.GraceDays
	}
	if o.DueReminderDays != nil {
		p.DueReminderDays = *o.DueReminderDays
	}
	if o.TrialReminderDays != nil {
		p.TrialReminderDays = o.TrialReminderDays
	}
	return p
}

// NewApplication é o que a SyncForge informa para cadastrar uma aplicação.
type NewApplication struct {
	Slug               string
	Name               string
	EventsURL          string
	SenderName         string
	ReplyTo            string
	PanelURL           string
	InvoiceDescription string
	Overrides          PolicyOverrides
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}$`)

// Validate confere o cadastro. Os endereços são sempre https://; só com env "dev"
// aceita http:// em localhost, 127.0.0.1 ou num host sem ponto (um serviço do Compose,
// como o "devapp").
func (n NewApplication) Validate(env string) error {
	var errs []error
	if !slugRe.MatchString(n.Slug) {
		errs = append(errs, fmt.Errorf("slug inválido %q: 2 a 31 caracteres a-z, 0-9 e -", n.Slug))
	}
	if strings.TrimSpace(n.Name) == "" || len([]rune(n.Name)) > 80 {
		errs = append(errs, errors.New("nome obrigatório, até 80 caracteres"))
	}
	if strings.TrimSpace(n.SenderName) == "" {
		errs = append(errs, errors.New("nome do remetente obrigatório"))
	}
	if !strings.Contains(n.ReplyTo, "@") {
		errs = append(errs, errors.New("responder-para precisa ser um e-mail"))
	}
	if strings.TrimSpace(n.InvoiceDescription) == "" {
		errs = append(errs, errors.New("descrição da cobrança obrigatória"))
	}
	for label, u := range map[string]string{"endereço dos eventos": n.EventsURL, "endereço do painel": n.PanelURL} {
		if err := checkURL(u, env); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", label, err))
		}
	}
	if err := checkOverrides(n.Overrides); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// CheckReturnURL confere uma URL de volta do checkout: a mesma regra de https dos
// endereços da aplicação e o mesmo host do PanelURL, para ninguém usar o checkout para
// mandar o cliente a outro site.
func (a Application) CheckReturnURL(raw, env string) error {
	panel, err := url.Parse(a.PanelURL)
	u, err2 := url.Parse(raw)
	if err != nil || err2 != nil || raw == "" || checkURL(raw, env) != nil || !strings.EqualFold(u.Host, panel.Host) {
		return fmt.Errorf("%w: %q", utils.ErrInvalidReturnURL, raw)
	}
	return nil
}

func checkURL(raw, env string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("URL inválida %q", raw)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if env == "dev" && (host == "localhost" || host == "127.0.0.1" || !strings.Contains(host, ".")) {
			return nil
		}
	}
	return fmt.Errorf("use https:// (%q)", raw)
}

func checkOverrides(o PolicyOverrides) error {
	var errs []error
	for label, v := range map[string]*int{"dias de teste": o.TrialDays, "tolerância": o.GraceDays, "lembrete de vencimento": o.DueReminderDays} {
		if v != nil && *v < 0 {
			errs = append(errs, fmt.Errorf("%s não pode ser negativo", label))
		}
	}
	if o.InvoiceLeadDays != nil {
		errs = append(errs, checkLead(*o.InvoiceLeadDays))
	}
	for _, d := range o.TrialReminderDays {
		if d < 0 {
			errs = append(errs, errors.New("avisos de teste não podem ser negativos"))
		}
	}
	return errors.Join(errs...)
}

// checkLead mantém a antecedência da fatura dentro da janela do Pix Automático: a
// cobrança automática vai ao banco no mesmo dia em que a fatura é criada.
func checkLead(days int) error {
	if days < utils.AutoLeadMinDays || days > utils.AutoLeadMaxDays {
		return fmt.Errorf("antecedência da fatura deve ficar entre %d e %d dias (regra do Pix Automático), veio %d",
			utils.AutoLeadMinDays, utils.AutoLeadMaxDays, days)
	}
	return nil
}

// ValidatePolicy confere uma política efetiva (os programas a chamam na partida com o
// padrão do gateway).
func ValidatePolicy(p utils.Policy) error {
	var errs []error
	if p.TrialDays < 0 || p.GraceDays < 0 || p.DueReminderDays < 0 {
		errs = append(errs, errors.New("política: dias não podem ser negativos"))
	}
	errs = append(errs, checkLead(p.InvoiceLeadDays))
	return errors.Join(errs...)
}
