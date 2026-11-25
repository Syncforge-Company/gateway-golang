// Package outbox implements the transactional outbox: a message is written in the
// same transaction as the change it announces, and the relay delivers it later. If
// RabbitMQ is down, nothing is lost: the message waits in the database.
package outbox

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Add writes a message to publish with this routing key and returns its id, which
// travels as the AMQP MessageId and lets consumers skip repeats.
func Add(ctx context.Context, tx pgx.Tx, routingKey string, payload any) (string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("outbox: serializar: %w", err)
	}
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO outbox (id, routing_key, payload) VALUES (gen_random_uuid(), $1, $2) RETURNING id`,
		routingKey, body).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("outbox: gravar: %w", err)
	}
	return id, nil
}
