// O pacote config lê a configuração do gateway das variáveis de ambiente (12-factor)
// e a valida na partida: um valor faltando ou quebrado falha logo.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Config é tudo de que os programas do gateway precisam para subir.
type Config struct {
	Env               string // "prod" ou "dev" (dev afrouxa a regra do HTTPS para endereços de eventos locais)
	DatabaseURL       string
	AMQPURL           string
	HTTPAddr          string
	BankProvider      string // "simulated" por enquanto; "inter" vem na fase 2
	BankWebhookSecret string
	SimBankURL        string   // onde o worker e o scheduler alcançam o banco simulado da api
	CheckoutURL       string   // endereço da tela de checkout: monta a URL das sessões e libera o CORS
	MasterKey         [32]byte // cifra os segredos das aplicações no banco de dados
	SMTP              SMTPConfig
	AlertEmail        string
	Policy            PolicyConfig // a política padrão do gateway; cada aplicação pode sobrescrever
}

// SMTPConfig é opcional: sem host, os e-mails não são enviados.
type SMTPConfig struct {
	Host string
	Port int
	User string
	Pass string
	From string
}

// PolicyConfig é a política de cobrança padrão do gateway.
type PolicyConfig struct {
	TrialDays         int
	InvoiceLeadDays   int
	GraceDays         int
	DueReminderDays   int
	TrialReminderDays []int
}

// Load lê e valida a configuração. Os erros dizem o nome da variável, mas nunca
// mostram o valor de um segredo.
func Load() (Config, error) {
	var errs []error
	required := func(name string) string {
		v := os.Getenv(name)
		if v == "" {
			errs = append(errs, fmt.Errorf("%s não definida", name))
		}
		return v
	}

	cfg := Config{
		Env:               envOr("GATEWAY_ENV", "prod"),
		DatabaseURL:       required("GATEWAY_DATABASE_URL"),
		AMQPURL:           required("GATEWAY_AMQP_URL"),
		HTTPAddr:          envOr("GATEWAY_HTTP_ADDR", ":8080"),
		BankProvider:      envOr("GATEWAY_BANK", "simulated"),
		BankWebhookSecret: os.Getenv("GATEWAY_BANK_WEBHOOK_SECRET"),
		SimBankURL:        envOr("GATEWAY_SIM_BANK_URL", "http://localhost:8080/dev/bank/api"),
		CheckoutURL:       envOr("GATEWAY_CHECKOUT_URL", "http://localhost:4200"),
		AlertEmail:        os.Getenv("GATEWAY_ALERT_EMAIL"),
		SMTP: SMTPConfig{
			Host: os.Getenv("GATEWAY_SMTP_HOST"),
			User: os.Getenv("GATEWAY_SMTP_USER"),
			Pass: os.Getenv("GATEWAY_SMTP_PASS"),
			From: os.Getenv("GATEWAY_SMTP_FROM"),
		},
	}

	if key := required("GATEWAY_MASTER_KEY"); key != "" {
		raw, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(raw) != 32 {
			errs = append(errs, errors.New("GATEWAY_MASTER_KEY precisa ser base64 de exatamente 32 bytes (gere com: openssl rand -base64 32)"))
		} else {
			copy(cfg.MasterKey[:], raw)
		}
	}

	if u, err := url.Parse(cfg.CheckoutURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		errs = append(errs, fmt.Errorf("GATEWAY_CHECKOUT_URL precisa ser um endereço http(s)://, veio %q", cfg.CheckoutURL))
	}

	if cfg.Env != "prod" && cfg.Env != "dev" {
		errs = append(errs, fmt.Errorf("GATEWAY_ENV deve ser prod ou dev, veio %q", cfg.Env))
	}

	intVar := func(name string, fallback int) int {
		v := os.Getenv(name)
		if v == "" {
			return fallback
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s deve ser um número inteiro", name))
		}
		return n
	}

	cfg.SMTP.Port = intVar("GATEWAY_SMTP_PORT", 587)
	cfg.Policy = PolicyConfig{
		TrialDays:       intVar("GATEWAY_TRIAL_DAYS", 14),
		InvoiceLeadDays: intVar("GATEWAY_INVOICE_LEAD_DAYS", 5),
		GraceDays:       intVar("GATEWAY_GRACE_DAYS", 3),
		DueReminderDays: intVar("GATEWAY_DUE_REMINDER_DAYS", 3),
	}

	reminders, err := parseIntList(envOr("GATEWAY_TRIAL_REMINDER_DAYS", "3,1"))
	if err != nil {
		errs = append(errs, fmt.Errorf("GATEWAY_TRIAL_REMINDER_DAYS: %w", err))
	}
	cfg.Policy.TrialReminderDays = reminders

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// parseIntList lê "3,1" como []int{3, 1}.
func parseIntList(s string) ([]int, error) {
	var out []int
	for _, part := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			return nil, fmt.Errorf("lista de números inválida: %q", s)
		}
		out = append(out, n)
	}
	return out, nil
}

// CheckBank diz se o banco configurado pode rodar neste ambiente. O banco simulado
// deixa qualquer um marcar uma cobrança como paga pelo /dev/bank, então só roda com
// GATEWAY_ENV=dev; o adaptador do Inter vem na fase 2.
func CheckBank(cfg Config) error {
	switch cfg.BankProvider {
	case "simulated":
		if cfg.Env != "dev" {
			return errors.New("o banco simulado só roda com GATEWAY_ENV=dev (as rotas /dev/bank marcam cobranças como pagas)")
		}
		return nil
	default:
		return fmt.Errorf("GATEWAY_BANK=%q não existe nesta fase (use simulated)", cfg.BankProvider)
	}
}
