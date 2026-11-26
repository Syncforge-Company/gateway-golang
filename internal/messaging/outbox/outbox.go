// O pacote outbox implementa o outbox transacional: a mensagem é gravada na mesma
// transação da mudança que ela anuncia, e o relay a entrega depois. Se o RabbitMQ
// estiver fora do ar, nada se perde: a mensagem espera no banco de dados.
package outbox

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Add grava uma mensagem para publicar com esta routing key e devolve o id dela, que
// viaja como o MessageId do AMQP e deixa os consumidores pularem repetições.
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
