package outbox

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Publisher is what the relay needs from the broker (declared here, where it is used).
type Publisher interface {
	Publish(ctx context.Context, exchange, routingKey, messageID string, body []byte, headers map[string]any) error
}

// Relay reads unpublished rows and publishes them. Several relays can run together:
// FOR UPDATE SKIP LOCKED gives each one different rows.
type Relay struct {
	Pool      *pgxpool.Pool
	Publisher Publisher
	Exchange  string        // gateway.events in production
	Batch     int           // rows per transaction (50)
	Interval  time.Duration // pause when there is nothing to publish (500ms)
	Logger    *slog.Logger
}

// Run publishes until ctx is canceled.
func (r *Relay) Run(ctx context.Context) error {
	interval := r.Interval
	if interval == 0 {
		interval = 500 * time.Millisecond
	}
	for {
		n, err := r.PublishBatch(ctx)
		if err != nil && r.Logger != nil && ctx.Err() == nil {
			r.Logger.Error("relay: lote não publicado, tento de novo", "err", err)
		}
		if n > 0 && err == nil {
			continue // there may be more waiting
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// PublishBatch publishes up to Batch rows in one transaction and marks them. If any
// publish fails, the transaction is rolled back and the rows wait for the next try
// (a row already published may go again: consumers are idempotent).
func (r *Relay) PublishBatch(ctx context.Context) (int, error) {
	batch := r.Batch
	if batch == 0 {
		batch = 50
	}
	tx, err := r.Pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("relay: transação: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	rows, err := tx.Query(ctx, `SELECT id, routing_key, payload FROM outbox WHERE published_at IS NULL
		ORDER BY created_at LIMIT $1 FOR UPDATE SKIP LOCKED`, batch)
	if err != nil {
		return 0, fmt.Errorf("relay: ler: %w", err)
	}
	type row struct {
		id, key string
		body    []byte
	}
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.key, &r.body); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	for _, p := range pending {
		if err := r.Publisher.Publish(ctx, r.Exchange, p.key, p.id, p.body, nil); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `UPDATE outbox SET published_at = now() WHERE id = $1`, p.id); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("relay: commit: %w", err)
	}
	return len(pending), nil
}
