package outbox

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Publisher é o que o relay precisa do broker (declarado aqui, onde é usado).
type Publisher interface {
	Publish(ctx context.Context, exchange, routingKey, messageID string, body []byte, headers map[string]any) error
}

// Relay lê as linhas não publicadas e as publica. Vários relays podem rodar juntos: o
// FOR UPDATE SKIP LOCKED dá linhas diferentes a cada um.
type Relay struct {
	Pool      *pgxpool.Pool
	Publisher Publisher
	Exchange  string        // gateway.events em produção
	Batch     int           // linhas por transação (50)
	Interval  time.Duration // pausa quando não há nada para publicar (500ms)
	Logger    *slog.Logger
	Heartbeat func() // chamado a cada volta que deu certo (healthcheck); pode ser nil
}

// Run publica até ctx ser cancelado.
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
		if err == nil && r.Heartbeat != nil {
			r.Heartbeat()
		}
		if n > 0 && err == nil {
			continue // pode haver mais esperando
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// PublishBatch publica até Batch linhas numa transação e as marca. Se alguma
// publicação falha, a transação é desfeita e as linhas esperam a próxima vez (uma
// linha já publicada pode ir de novo: os consumidores são idempotentes).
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
		ORDER BY seq LIMIT $1 FOR UPDATE SKIP LOCKED`, batch)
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
