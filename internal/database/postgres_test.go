package database

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestOpenRejectsInvalidURLWithoutLeakingIt(t *testing.T) {
	_, err := Open(context.Background(), "postgres://user:s3cr3t@[bad")
	if err == nil {
		t.Fatal("esperava erro com URL inválida")
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("o erro mostrou a senha: %v", err)
	}
}

func TestOpenFailsWhenDatabaseIsDown(t *testing.T) {
	// Porta 1 do localhost: nada escuta ali, então o ping falha rápido.
	_, err := Open(context.Background(), "postgres://user:s3cr3t@127.0.0.1:1/gateway?connect_timeout=1")
	if err == nil {
		t.Fatal("esperava erro sem banco no ar")
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("o erro mostrou a senha: %v", err)
	}
}

// Integração: precisa do Postgres do Compose (make up) e de GATEWAY_TEST_DATABASE_URL (make itest).
func TestOpenAndPing(t *testing.T) {
	url := os.Getenv("GATEWAY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("GATEWAY_TEST_DATABASE_URL não definida (rode make itest)")
	}
	ctx := context.Background()
	pool, err := Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer pool.Close()

	if err := Ping(ctx, pool); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	var one int
	if err := pool.QueryRow(ctx, "select 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("select 1 = %d, %v", one, err)
	}
}
