package unit

import (
	"context"
	"strings"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
)

func TestOpenRejectsInvalidURLWithoutLeakingIt(t *testing.T) {
	_, err := database.Open(context.Background(), "postgres://user:s3cr3t@[bad")
	if err == nil {
		t.Fatal("esperava erro com URL inválida")
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("o erro mostrou a senha: %v", err)
	}
}

func TestOpenFailsWhenDatabaseIsDown(t *testing.T) {
	// Porta 1 do localhost: nada escuta ali, então o ping falha rápido.
	_, err := database.Open(context.Background(), "postgres://user:s3cr3t@127.0.0.1:1/gateway?connect_timeout=1")
	if err == nil {
		t.Fatal("esperava erro sem banco no ar")
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("o erro mostrou a senha: %v", err)
	}
}
