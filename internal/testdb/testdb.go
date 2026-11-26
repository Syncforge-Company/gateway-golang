// O pacote testdb dá aos testes de integração um banco novo e migrado. Os testes que
// o usam são pulados sem GATEWAY_TEST_DATABASE_URL e precisam rodar um pacote por vez
// (o make itest passa -p 1), porque cada um recria o schema.
package testdb

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
)

// URL devolve a URL do banco de teste, pulando o teste sem ela.
func URL(t testing.TB) string {
	t.Helper()
	url := os.Getenv("GATEWAY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("GATEWAY_TEST_DATABASE_URL não definida: teste de integração pulado")
	}
	return url
}

// Fresh apaga tudo, aplica as migrations e devolve um pool fechado no fim do teste.
func Fresh(t testing.TB) *pgxpool.Pool {
	t.Helper()
	url := URL(t)
	ctx := context.Background()

	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("testdb: recriar o schema: %v", err)
	}
	if err := database.Migrate(ctx, url); err != nil {
		t.Fatalf("testdb: migrations: %v", err)
	}
	return pool
}

// InsertApp cria uma linha de aplicação mínima (segredo cifrado falso) e devolve o id.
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

// AMQPURL devolve a URL do RabbitMQ de teste, pulando o teste sem ela.
func AMQPURL(t testing.TB) string {
	t.Helper()
	url := os.Getenv("GATEWAY_TEST_AMQP_URL")
	if url == "" {
		t.Skip("GATEWAY_TEST_AMQP_URL não definida: teste de integração pulado")
	}
	return url
}
