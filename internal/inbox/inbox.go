// Package inbox records which messages each consumer already processed, in the same
// transaction as the effect: a redelivered message is skipped (idempotent consumer).
package inbox

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Seen reports whether this consumer already processed the message.
func Seen(ctx context.Context, tx pgx.Tx, consumer, messageID string) (bool, error) {
	var seen bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inbox WHERE consumer = $1 AND message_id = $2)`,
		consumer, messageID).Scan(&seen)
	if err != nil {
		return false, fmt.Errorf("inbox: consultar: %w", err)
	}
	return seen, nil
}

// Mark records that the consumer processed the message. Two consumers racing on the
// same message collide on the primary key, and the loser's transaction is undone.
func Mark(ctx context.Context, tx pgx.Tx, consumer, messageID string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO inbox (consumer, message_id) VALUES ($1, $2)`, consumer, messageID); err != nil {
		return fmt.Errorf("inbox: marcar: %w", err)
	}
	return nil
}
