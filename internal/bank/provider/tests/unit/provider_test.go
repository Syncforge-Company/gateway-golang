package unit

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank/inter"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/provider"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
)

// certFiles grava um certificado e uma chave válidos (autoassinados) para o Inter.
func certFiles(t *testing.T) (string, string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "teste"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	kder, _ := x509.MarshalECPrivateKey(key)
	dir := t.TempDir()
	cert, keyFile := filepath.Join(dir, "inter.crt"), filepath.Join(dir, "inter.key")
	_ = os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	_ = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600)
	return cert, keyFile
}

func TestRemoteSimulated(t *testing.T) {
	b, err := provider.Remote(config.Config{BankProvider: "simulated", SimBankURL: "http://api:8080/dev/bank/api"})
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := b.(*simulated.Client); !ok || c.BaseURL != "http://api:8080/dev/bank/api" {
		t.Fatalf("banco = %#v", b)
	}
}

func TestRemoteInter(t *testing.T) {
	cert, key := certFiles(t)
	b, err := provider.Remote(config.Config{BankProvider: "inter", PublicURL: "https://gateway.example",
		Inter: config.Inter{Env: "sandbox", ClientID: "id", ClientSecret: "s", CertFile: cert, KeyFile: key, PixKey: "k"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := b.(*inter.Client); !ok {
		t.Fatalf("banco = %T", b)
	}
}

func TestRemoteInterWithBadCertificate(t *testing.T) {
	_, err := provider.Remote(config.Config{BankProvider: "inter",
		Inter: config.Inter{Env: "sandbox", CertFile: "/nao/existe.crt", KeyFile: "/nao/existe.key"}})
	if err == nil {
		t.Fatal("aceitou um certificado que não existe")
	}
}

func TestRemoteUnknown(t *testing.T) {
	if _, err := provider.Remote(config.Config{BankProvider: "nubank"}); err == nil {
		t.Fatal("aceitou um banco que não existe")
	}
}
