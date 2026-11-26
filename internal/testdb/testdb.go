// Package testdb gives integration tests a fresh, migrated database. Tests that use it
// are skipped when GATEWAY_TEST_DATABASE_URL is not set, and must run one package at a
// time (make itest passes -p 1), because each one recreates the schema.
package testdb

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/platform/postgres"
)

// URL returns the test database URL, skipping the test without it.
func URL(t testing.TB) string {
	t.Helper()
	url := os.Getenv("GATEWAY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("GATEWAY_TEST_DATABASE_URL não definida: teste de integração pulado")
	}
	return url
}

// Fresh drops everything, applies the migrations and returns a pool closed at the end.
func Fresh(t testing.TB) *pgxpool.Pool {
	t.Helper()
	url := URL(t)
	ctx := context.Background()

	pool, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("testdb: recriar o schema: %v", err)
	}
	if err := postgres.Migrate(ctx, url); err != nil {
		t.Fatalf("testdb: migrations: %v", err)
	}
	return pool
}

// InsertApp creates a bare application row (fake sealed secret) and returns its id.
func InsertApp(t testing.TB, pool *pgxpool.Pool, slug string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(context.Background(), `
		INSERT INTO applications (slug, name, secret_sealed, events_url, sender_name, reply_to, panel_url, invoice_description)
		VALUES ($1, $1, '\x00', 'https://example.test/events', $1, 'contato@example.test', 'https://example.test', 'Licença '||$1)
		RETURNING id`, slug).Scan(&id)
	if err != nil {
		t.Fatalf("testdb: inserir aplicação %s: %v", slug, err)
	}
	return id
}

// AMQPURL returns the test RabbitMQ URL, skipping the test without it.
func AMQPURL(t testing.TB) string {
	t.Helper()
	url := os.Getenv("GATEWAY_TEST_AMQP_URL")
	if url == "" {
		t.Skip("GATEWAY_TEST_AMQP_URL não definida: teste de integração pulado")
	}
	return url
}
