package integration

import (
	"context"
	"os"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
)

// Integração: precisa do Postgres do Compose (make up) e de GATEWAY_TEST_DATABASE_URL (make itest).
func TestOpenAndPing(t *testing.T) {
	url := os.Getenv("GATEWAY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("GATEWAY_TEST_DATABASE_URL não definida (rode make itest)")
	}
	ctx := context.Background()
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer pool.Close()

	if err := database.Ping(ctx, pool); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	var one int
	if err := pool.QueryRow(ctx, "select 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("select 1 = %d, %v", one, err)
	}
}
