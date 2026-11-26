// O pacote inbox registra quais mensagens cada consumidor já processou, na mesma
// transação do efeito: uma mensagem entregue de novo é pulada (consumidor idempotente).
package inbox

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Seen diz se este consumidor já processou a mensagem.
func Seen(ctx context.Context, tx pgx.Tx, consumer, messageID string) (bool, error) {
	var seen bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inbox WHERE consumer = $1 AND message_id = $2)`,
		consumer, messageID).Scan(&seen)
	if err != nil {
		return false, fmt.Errorf("inbox: consultar: %w", err)
	}
	return seen, nil
}

// Mark registra que o consumidor processou a mensagem. Dois consumidores disputando a
// mesma mensagem batem na chave primária, e a transação de quem perdeu é desfeita.
func Mark(ctx context.Context, tx pgx.Tx, consumer, messageID string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO inbox (consumer, message_id) VALUES ($1, $2)`, consumer, messageID); err != nil {
		return fmt.Errorf("inbox: marcar: %w", err)
	}
	return nil
}
