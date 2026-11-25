package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/platform/postgres"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
)

func TestMigrateCreatesTables(t *testing.T) {
	pool := testdb.Fresh(t)
	var n int
	err := pool.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.tables WHERE table_name IN ('applications','subscriptions','invoices','recurrences','outbox','inbox')`).Scan(&n)
	if err != nil || n != 6 {
		t.Fatalf("tables = %d, err = %v", n, err)
	}
}

func TestWithTxRollsBackOnError(t *testing.T) {
	pool := testdb.Fresh(t)
	ctx := context.Background()
	boom := errors.New("boom")

	err := postgres.WithTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO inbox (consumer, message_id) VALUES ('t', gen_random_uuid())`); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("WithTx err = %v, want boom", err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM inbox`).Scan(&n)
	if n != 0 {
		t.Fatalf("rows after rollback = %d", n)
	}

	func() {
		defer func() { _ = recover() }()
		_ = postgres.WithTx(ctx, pool, func(tx pgx.Tx) error {
			_, _ = tx.Exec(ctx, `INSERT INTO inbox (consumer, message_id) VALUES ('t', gen_random_uuid())`)
			panic("panic inside tx")
		})
	}()
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM inbox`).Scan(&n)
	if n != 0 {
		t.Fatalf("rows after panic = %d", n)
	}
}
