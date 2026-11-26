package rabbitmq

import (
	"context"
	"errors"
	"fmt"
	"sync"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Publisher publica com confirmação do broker: Publish só volta depois de o broker
// dizer que recebeu a mensagem.
type Publisher struct {
	mu sync.Mutex
	ch *amqp.Channel
}

// NewPublisher abre um canal no modo de confirmação.
func NewPublisher(conn *amqp.Connection) (*Publisher, error) {
	ch, err := conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("rabbitmq: canal: %w", err)
	}
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		return nil, fmt.Errorf("rabbitmq: modo de confirmação: %w", err)
	}
	return &Publisher{ch: ch}, nil
}

// Publish manda uma mensagem JSON persistente e espera a confirmação do broker.
func (p *Publisher) Publish(ctx context.Context, exchange, routingKey, messageID string, body []byte, headers map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	dc, err := p.ch.PublishWithDeferredConfirmWithContext(ctx, exchange, routingKey, false, false, amqp.Publishing{
		MessageId:    messageID,
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		Headers:      amqp.Table(headers),
		Body:         body,
	})
	if err != nil {
		return fmt.Errorf("rabbitmq: publicar: %w", err)
	}
	ok, err := dc.WaitContext(ctx)
	if err != nil {
		return fmt.Errorf("rabbitmq: confirmação: %w", err)
	}
	if !ok {
		return errors.New("rabbitmq: o broker recusou a mensagem (nack)")
	}
	return nil
}

// Close fecha o canal.
func (p *Publisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ch.Close()
}
