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
	BankProvider      string // "simulated" (dev) ou "inter"
	BankWebhookSecret string
	SimBankURL        string   // onde o worker e o scheduler alcançam o banco simulado da api
	CheckoutURL       string   // endereço da tela de checkout: monta a URL das sessões e libera o CORS
	PublicURL         string   // endereço público do gateway (ex.: o link do PDF do boleto do Inter)
	Inter             Inter    // só com GATEWAY_BANK=inter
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

// Inter é o acesso à API do Banco Inter. Os segredos (client secret, chave do certificado,
// token do webhook) vêm de variáveis ou arquivos montados, nunca do repositório.
type Inter struct {
	Env          string // "sandbox" ou "prod"
	ClientID     string
	ClientSecret string
	CertFile     string // caminho do certificado da integração (.crt)
	KeyFile      string // caminho da chave do certificado (.key)
	PixKey       string // a chave Pix que recebe as cobranças
	Account      string // x-conta-corrente, só quando a integração tem mais de uma conta
	WebhookToken string // segredo no caminho do webhook (/webhooks/inter/<token>)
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
		PublicURL:         os.Getenv("GATEWAY_PUBLIC_URL"),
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

	if cfg.BankProvider == "inter" {
		cfg.Inter = Inter{
			Env:          envOr("GATEWAY_INTER_ENV", "sandbox"),
			ClientID:     required("GATEWAY_INTER_CLIENT_ID"),
			ClientSecret: required("GATEWAY_INTER_CLIENT_SECRET"),
			CertFile:     required("GATEWAY_INTER_CERT_FILE"),
			KeyFile:      required("GATEWAY_INTER_KEY_FILE"),
			PixKey:       required("GATEWAY_INTER_PIX_KEY"),
			Account:      os.Getenv("GATEWAY_INTER_ACCOUNT"),
			WebhookToken: required("GATEWAY_INTER_WEBHOOK_TOKEN"),
		}
		errs = append(errs, checkInter(cfg)...)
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

// checkInter confere o que o Inter precisa além de as variáveis existirem. Os erros
// dizem o nome da variável, nunca o valor de um segredo.
func checkInter(cfg Config) []error {
	var errs []error
	in := cfg.Inter
	if in.Env != "sandbox" && in.Env != "prod" {
		errs = append(errs, fmt.Errorf("GATEWAY_INTER_ENV deve ser sandbox ou prod, veio %q", in.Env))
	}
	if cfg.Env == "prod" && in.Env != "prod" {
		errs = append(errs, errors.New("GATEWAY_INTER_ENV precisa ser prod quando GATEWAY_ENV=prod (o sandbox não recebe pagamentos de verdade)"))
	}
	for name, path := range map[string]string{"GATEWAY_INTER_CERT_FILE": in.CertFile, "GATEWAY_INTER_KEY_FILE": in.KeyFile} {
		if path == "" {
			continue // a falta já foi dita
		}
		if _, err := os.Stat(path); err != nil {
			errs = append(errs, fmt.Errorf("%s: arquivo não encontrado em %s", name, path))
		}
	}
	required := errors.New("GATEWAY_PUBLIC_URL não definida (o endereço público do gateway, para o link do PDF do boleto)")
	switch u, err := url.Parse(cfg.PublicURL); {
	case cfg.PublicURL == "":
		errs = append(errs, required)
	case err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http"):
		errs = append(errs, errors.New("GATEWAY_PUBLIC_URL precisa ser um endereço http(s)://"))
	case cfg.Env == "prod" && u.Scheme != "https":
		errs = append(errs, errors.New("GATEWAY_PUBLIC_URL precisa ser https em produção"))
	}
	return errs
}

// CheckBank diz se o banco configurado pode rodar neste ambiente. O banco simulado
// deixa qualquer um marcar uma cobrança como paga pelo /dev/bank, então só roda com
// GATEWAY_ENV=dev; o Inter roda nos dois (o Load já exige o Inter de produção em prod).
func CheckBank(cfg Config) error {
	switch cfg.BankProvider {
	case "simulated":
		if cfg.Env != "dev" {
			return errors.New("o banco simulado só roda com GATEWAY_ENV=dev (as rotas /dev/bank marcam cobranças como pagas)")
		}
		return nil
	case "inter":
		return nil
	default:
		return fmt.Errorf("GATEWAY_BANK=%q não existe (use simulated ou inter)", cfg.BankProvider)
	}
}
