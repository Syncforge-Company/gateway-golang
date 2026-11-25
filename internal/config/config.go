// Package config reads the gateway's configuration from environment variables
// (12-factor) and validates it at startup, so a missing or broken value fails early.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config is everything the gateway's programs need to start.
type Config struct {
	Env               string // "prod" or "dev" (dev relaxes the HTTPS rule for local event URLs)
	DatabaseURL       string
	AMQPURL           string
	HTTPAddr          string
	BankProvider      string // "simulated" for now; "inter" comes in phase 2
	BankWebhookSecret string
	SimBankURL        string   // where the worker and the scheduler reach the api's simulated bank
	MasterKey         [32]byte // seals the applications' secrets in the database
	SMTP              SMTPConfig
	AlertEmail        string
	Policy            PolicyConfig // the gateway's default policy; each application may override it
}

// SMTPConfig is optional: without a host, e-mails are not sent.
type SMTPConfig struct {
	Host string
	Port int
	User string
	Pass string
	From string
}

// PolicyConfig is the gateway's default billing policy.
type PolicyConfig struct {
	TrialDays         int
	InvoiceLeadDays   int
	GraceDays         int
	DueReminderDays   int
	TrialReminderDays []int
}

// Load reads and validates the configuration. Errors name the variable but never
// show a secret's value.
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

// parseIntList reads "3,1" as []int{3, 1}.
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

// CheckBank says whether the configured bank can run in this environment. The
// simulated bank lets anyone mark a charge as paid through /dev/bank, so it only runs
// with GATEWAY_ENV=dev; the Inter adapter comes in phase 2.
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
