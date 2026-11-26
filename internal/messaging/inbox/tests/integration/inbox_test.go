package integration

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/inbox"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
)

func TestSeenAfterMark(t *testing.T) {
	pool := testdb.Fresh(t)
	ctx := context.Background()
	const id = "6f1c5f3e-2f5a-4c55-9d6b-1b2c3d4e5f60"
	err := database.WithTx(ctx, pool, func(tx pgx.Tx) error {
		seen, err := inbox.Seen(ctx, tx, "worker", id)
		if err != nil || seen {
			t.Errorf("before Mark: seen=%v err=%v", seen, err)
		}
		if err := inbox.Mark(ctx, tx, "worker", id); err != nil {
			return err
		}
		seen, _ = inbox.Seen(ctx, tx, "worker", id)
		other, _ := inbox.Seen(ctx, tx, "emails", id)
		if !seen || other {
			t.Errorf("after Mark: seen=%v other consumer=%v", seen, other)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
