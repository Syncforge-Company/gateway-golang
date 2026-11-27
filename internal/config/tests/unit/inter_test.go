package unit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/config"
)

// setInter liga o banco Inter com valores falsos válidos: o certificado e a chave são
// arquivos vazios de verdade, porque a configuração confere se eles existem.
func setInter(t *testing.T) {
	t.Helper()
	setRequired(t)
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "inter.crt"), filepath.Join(dir, "inter.key")
	for _, f := range []string{cert, key} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GATEWAY_ENV", "dev")
	t.Setenv("GATEWAY_BANK", "inter")
	t.Setenv("GATEWAY_INTER_ENV", "sandbox")
	t.Setenv("GATEWAY_INTER_CLIENT_ID", "id-de-teste")
	t.Setenv("GATEWAY_INTER_CLIENT_SECRET", "segredo-de-teste")
	t.Setenv("GATEWAY_INTER_CERT_FILE", cert)
	t.Setenv("GATEWAY_INTER_KEY_FILE", key)
	t.Setenv("GATEWAY_INTER_PIX_KEY", "12345678000190")
	t.Setenv("GATEWAY_INTER_ACCOUNT", "")
	t.Setenv("GATEWAY_INTER_WEBHOOK_TOKEN", "token-do-webhook")
	t.Setenv("GATEWAY_PUBLIC_URL", "http://localhost:8080")
}

func TestInterLoads(t *testing.T) {
	setInter(t)
	t.Setenv("GATEWAY_INTER_ACCOUNT", "1234567")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	in := cfg.Inter
	if in.Env != "sandbox" || in.ClientID != "id-de-teste" || in.ClientSecret != "segredo-de-teste" ||
		in.PixKey != "12345678000190" || in.Account != "1234567" || in.WebhookToken != "token-do-webhook" ||
		!strings.HasSuffix(in.CertFile, "inter.crt") || !strings.HasSuffix(in.KeyFile, "inter.key") {
		t.Fatalf("Inter = %+v", in)
	}
	if cfg.PublicURL != "http://localhost:8080" {
		t.Fatalf("PublicURL = %q", cfg.PublicURL)
	}
	if err := config.CheckBank(cfg); err != nil {
		t.Fatalf("CheckBank = %v", err)
	}
}

func TestInterRequiresEachVariable(t *testing.T) {
	for _, name := range []string{
		"GATEWAY_INTER_CLIENT_ID", "GATEWAY_INTER_CLIENT_SECRET", "GATEWAY_INTER_CERT_FILE",
		"GATEWAY_INTER_KEY_FILE", "GATEWAY_INTER_PIX_KEY", "GATEWAY_INTER_WEBHOOK_TOKEN", "GATEWAY_PUBLIC_URL",
	} {
		t.Run(name, func(t *testing.T) {
			setInter(t)
			t.Setenv(name, "")
			_, err := config.Load()
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("sem %s: Load() = %v", name, err)
			}
		})
	}
}

func TestInterErrorsNeverShowSecrets(t *testing.T) {
	setInter(t)
	t.Setenv("GATEWAY_INTER_ENV", "homologacao")
	t.Setenv("GATEWAY_PUBLIC_URL", "nao-e-url")
	_, err := config.Load()
	if err == nil {
		t.Fatal("Load() aceitou valores inválidos")
	}
	for _, secret := range []string{"segredo-de-teste", "token-do-webhook"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("o erro mostra um segredo: %v", err)
		}
	}
}

func TestInterEnvAcceptsOnlySandboxOrProd(t *testing.T) {
	setInter(t)
	t.Setenv("GATEWAY_INTER_ENV", "homologacao")
	_, err := config.Load()
	if err == nil || !strings.Contains(err.Error(), "GATEWAY_INTER_ENV") {
		t.Fatalf("Load() = %v", err)
	}
}

func TestInterCertificateMustExist(t *testing.T) {
	setInter(t)
	t.Setenv("GATEWAY_INTER_CERT_FILE", filepath.Join(t.TempDir(), "nao-existe.crt"))
	_, err := config.Load()
	if err == nil || !strings.Contains(err.Error(), "GATEWAY_INTER_CERT_FILE") {
		t.Fatalf("Load() = %v", err)
	}
}

func TestProdRequiresInterProduction(t *testing.T) {
	setInter(t)
	t.Setenv("GATEWAY_ENV", "prod")
	t.Setenv("GATEWAY_PUBLIC_URL", "https://gateway.example")
	_, err := config.Load()
	if err == nil || !strings.Contains(err.Error(), "GATEWAY_INTER_ENV") {
		t.Fatalf("prod com o sandbox do Inter: Load() = %v", err)
	}
	t.Setenv("GATEWAY_INTER_ENV", "prod")
	if _, err := config.Load(); err != nil {
		t.Fatalf("prod com o Inter de produção: Load() = %v", err)
	}
}

func TestProdRequiresHTTPSPublicURL(t *testing.T) {
	setInter(t)
	t.Setenv("GATEWAY_ENV", "prod")
	t.Setenv("GATEWAY_INTER_ENV", "prod")
	t.Setenv("GATEWAY_PUBLIC_URL", "http://gateway.example")
	_, err := config.Load()
	if err == nil || !strings.Contains(err.Error(), "GATEWAY_PUBLIC_URL") {
		t.Fatalf("Load() = %v", err)
	}
}

func TestSimulatedIgnoresInterVariables(t *testing.T) {
	setRequired(t)
	t.Setenv("GATEWAY_BANK", "simulated")
	t.Setenv("GATEWAY_INTER_CLIENT_ID", "")
	t.Setenv("GATEWAY_PUBLIC_URL", "")
	if _, err := config.Load(); err != nil {
		t.Fatalf("banco simulado sem as variáveis do Inter: Load() = %v", err)
	}
}

func TestCheckBankRejectsUnknown(t *testing.T) {
	err := config.CheckBank(config.Config{BankProvider: "nubank", Env: "dev"})
	if err == nil || !strings.Contains(err.Error(), "inter") {
		t.Fatalf("CheckBank(nubank) = %v", err)
	}
}
