package unit

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/config"
)

// setRequired define as três variáveis obrigatórias com valores falsos válidos.
func setRequired(t *testing.T) {
	t.Helper()
	t.Setenv("GATEWAY_DATABASE_URL", "postgres://u:p@localhost:5432/db")
	t.Setenv("GATEWAY_AMQP_URL", "amqp://u:p@localhost:5672/")
	t.Setenv("GATEWAY_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	// o make exporta o .env da máquina: o banco e o checkout de lá não entram no teste
	for _, name := range []string{"GATEWAY_BANK", "GATEWAY_PUBLIC_URL", "GATEWAY_CHECKOUT_URL",
		"GATEWAY_INTER_ENV", "GATEWAY_INTER_CLIENT_ID", "GATEWAY_INTER_CLIENT_SECRET", "GATEWAY_INTER_CERT_FILE",
		"GATEWAY_INTER_KEY_FILE", "GATEWAY_INTER_PIX_KEY", "GATEWAY_INTER_ACCOUNT", "GATEWAY_INTER_WEBHOOK_TOKEN"} {
		t.Setenv(name, "")
	}
}

func TestLoadFailsWithoutRequired(t *testing.T) {
	setRequired(t)
	t.Setenv("GATEWAY_DATABASE_URL", "")

	_, err := config.Load()
	if err == nil || !strings.Contains(err.Error(), "GATEWAY_DATABASE_URL") {
		t.Fatalf("Load() error = %v, want one citing GATEWAY_DATABASE_URL", err)
	}
}

func TestLoadRejectsShortMasterKey(t *testing.T) {
	setRequired(t)
	short := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	t.Setenv("GATEWAY_MASTER_KEY", short)

	_, err := config.Load()
	if err == nil || !strings.Contains(err.Error(), "GATEWAY_MASTER_KEY") {
		t.Fatalf("Load() error = %v, want one citing GATEWAY_MASTER_KEY", err)
	}
	if strings.Contains(err.Error(), short) {
		t.Fatalf("error leaks the key value: %v", err)
	}
}

func TestLoadDefaults(t *testing.T) {
	setRequired(t)
	for _, name := range []string{
		"GATEWAY_ENV", "GATEWAY_HTTP_ADDR", "GATEWAY_BANK", "GATEWAY_TRIAL_DAYS",
		"GATEWAY_INVOICE_LEAD_DAYS", "GATEWAY_GRACE_DAYS", "GATEWAY_DUE_REMINDER_DAYS",
		"GATEWAY_TRIAL_REMINDER_DAYS", "GATEWAY_SIM_BANK_URL",
	} {
		t.Setenv(name, "")
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	want := config.PolicyConfig{TrialDays: 14, InvoiceLeadDays: 5, GraceDays: 3, DueReminderDays: 3, TrialReminderDays: []int{3, 1}}
	if !reflect.DeepEqual(cfg.Policy, want) {
		t.Errorf("Policy = %+v, want %+v", cfg.Policy, want)
	}
	if cfg.Env != "prod" {
		t.Errorf("Env = %q, want prod", cfg.Env)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.SimBankURL != "http://localhost:8080/dev/bank/api" {
		t.Errorf("SimBankURL = %q", cfg.SimBankURL)
	}
	if cfg.BankProvider != "simulated" {
		t.Errorf("BankProvider = %q, want simulated", cfg.BankProvider)
	}
}

func TestSimulatedBankOnlyInDev(t *testing.T) {
	if err := config.CheckBank(config.Config{Env: "prod", BankProvider: "simulated"}); err == nil || !strings.Contains(err.Error(), "GATEWAY_ENV=dev") {
		t.Fatalf("prod + simulated: %v", err)
	}
	if err := config.CheckBank(config.Config{Env: "dev", BankProvider: "simulated"}); err != nil {
		t.Fatalf("dev + simulated: %v", err)
	}
}

func TestCheckoutURL(t *testing.T) {
	setRequired(t)
	cfg, err := config.Load()
	if err != nil || cfg.CheckoutURL != "http://localhost:4200" {
		t.Fatalf("padrão = %q, %v", cfg.CheckoutURL, err)
	}
	t.Setenv("GATEWAY_CHECKOUT_URL", "https://pagamento.exemplo.com.br")
	if cfg, err := config.Load(); err != nil || cfg.CheckoutURL != "https://pagamento.exemplo.com.br" {
		t.Fatalf("definido = %q, %v", cfg.CheckoutURL, err)
	}
	t.Setenv("GATEWAY_CHECKOUT_URL", "pagamento.exemplo.com.br")
	if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "GATEWAY_CHECKOUT_URL") {
		t.Fatalf("URL sem esquema aceita: %v", err)
	}
}
