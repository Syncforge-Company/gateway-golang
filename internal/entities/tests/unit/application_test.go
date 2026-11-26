package unit

import (
	"strings"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func intp(n int) *int { return &n }

func validApp() entities.NewApplication {
	return entities.NewApplication{
		Slug: "demo", Name: "Demo", EventsURL: "https://demo.example/events", SenderName: "Equipe Demo",
		ReplyTo: "contato@demo.example", PanelURL: "https://demo.example", InvoiceDescription: "Licença de uso do Demo",
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]func(n *entities.NewApplication){
		"slug com maiúscula":            func(n *entities.NewApplication) { n.Slug = "Demo" },
		"slug curto":                    func(n *entities.NewApplication) { n.Slug = "d" },
		"nome vazio":                    func(n *entities.NewApplication) { n.Name = "" },
		"nome longo":                    func(n *entities.NewApplication) { n.Name = strings.Repeat("a", 81) },
		"dias negativos":                func(n *entities.NewApplication) { n.Overrides.TrialDays = intp(-1) },
		"antecedência 1":                func(n *entities.NewApplication) { n.Overrides.InvoiceLeadDays = intp(1) },
		"antecedência 11":               func(n *entities.NewApplication) { n.Overrides.InvoiceLeadDays = intp(11) },
		"http devapp em prod":           func(n *entities.NewApplication) { n.EventsURL = "http://devapp:8090/events" },
		"http exemplo.com mesmo em dev": func(n *entities.NewApplication) { n.PanelURL = "http://exemplo.com" },
		"responder-para sem @":          func(n *entities.NewApplication) { n.ReplyTo = "contato" },
	}
	for name, mutate := range cases {
		n := validApp()
		mutate(&n)
		env := "prod"
		if strings.Contains(name, "dev") {
			env = "dev"
		}
		if strings.Contains(name, "devapp em prod") {
			env = "prod"
		}
		if err := n.Validate(env); err == nil {
			t.Errorf("%s: Validate accepted", name)
		}
	}
	if err := validApp().Validate("prod"); err != nil {
		t.Errorf("valid app rejected: %v", err)
	}
}

func TestValidateAcceptsDevHosts(t *testing.T) {
	for _, url := range []string{"http://devapp:8090/events", "http://localhost:9000", "http://127.0.0.1:8090/x"} {
		n := validApp()
		n.EventsURL = url
		if err := n.Validate("dev"); err != nil {
			t.Errorf("%s in dev: %v", url, err)
		}
	}
}

func TestEffectivePolicyUsesDefaults(t *testing.T) {
	defaults := utils.Policy{TrialDays: 14, InvoiceLeadDays: 5, GraceDays: 3, DueReminderDays: 3, TrialReminderDays: []int{3, 1}}
	a := entities.Application{}
	if got := a.Policy(defaults); got.TrialDays != 14 || got.InvoiceLeadDays != 5 || len(got.TrialReminderDays) != 2 {
		t.Errorf("no overrides: %+v", got)
	}
	a.Overrides = entities.PolicyOverrides{TrialDays: intp(0), InvoiceLeadDays: intp(10), TrialReminderDays: []int{2}}
	got := a.Policy(defaults)
	if got.TrialDays != 0 || got.InvoiceLeadDays != 10 || got.GraceDays != 3 || len(got.TrialReminderDays) != 1 {
		t.Errorf("with overrides: %+v", got)
	}
}

func TestValidatePolicyLeadDays(t *testing.T) {
	base := utils.Policy{TrialDays: 14, GraceDays: 3, DueReminderDays: 3}
	for _, ok := range []int{2, 10} {
		p := base
		p.InvoiceLeadDays = ok
		if err := entities.ValidatePolicy(p); err != nil {
			t.Errorf("lead %d: %v", ok, err)
		}
	}
	for _, bad := range []int{1, 11} {
		p := base
		p.InvoiceLeadDays = bad
		err := entities.ValidatePolicy(p)
		if err == nil || !strings.Contains(err.Error(), "2") || !strings.Contains(err.Error(), "10") {
			t.Errorf("lead %d: err = %v", bad, err)
		}
	}
}
