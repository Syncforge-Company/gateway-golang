// Package entities holds the gateway's entities and their rules: the application
// (tenant), the subscription, the invoice and the Pix Automático recurrence. No
// database, no HTTP, no global clock: "now" is always a parameter.
package entities

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// PolicyOverrides holds only the values an application changed from the gateway's
// defaults (stored as JSON, empty fields omitted).
type PolicyOverrides struct {
	TrialDays         *int  `json:"trial_days,omitempty"`
	InvoiceLeadDays   *int  `json:"invoice_lead_days,omitempty"`
	GraceDays         *int  `json:"grace_days,omitempty"`
	DueReminderDays   *int  `json:"due_reminder_days,omitempty"`
	TrialReminderDays []int `json:"trial_reminder_days,omitempty"`
}

// Application is a registered SyncForge application.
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

// Policy is the application's effective policy: the defaults with its overrides.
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

// NewApplication is what the SyncForge provides to register an application.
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

// Validate checks the registration. Addresses are always https://; only with env
// "dev" an http:// address on localhost, 127.0.0.1 or a dotless host (a Compose
// service such as "devapp") is accepted.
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

// checkLead keeps the invoice lead inside the Pix Automático window: the automatic
// charge goes to the bank on the same day the invoice is created.
func checkLead(days int) error {
	if days < utils.AutoLeadMinDays || days > utils.AutoLeadMaxDays {
		return fmt.Errorf("antecedência da fatura deve ficar entre %d e %d dias (regra do Pix Automático), veio %d",
			utils.AutoLeadMinDays, utils.AutoLeadMaxDays, days)
	}
	return nil
}

// ValidatePolicy checks an effective policy (the programs call it at startup with
// the gateway's defaults).
func ValidatePolicy(p utils.Policy) error {
	var errs []error
	if p.TrialDays < 0 || p.GraceDays < 0 || p.DueReminderDays < 0 {
		errs = append(errs, errors.New("política: dias não podem ser negativos"))
	}
	errs = append(errs, checkLead(p.InvoiceLeadDays))
	return errors.Join(errs...)
}
