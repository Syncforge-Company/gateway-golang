// O pacote rabbitmq guarda as peças do RabbitMQ do gateway: a topologia como código,
// um publicador com confirmação e o consumidor idempotente.
package rabbitmq

import (
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Exchange é onde toda mensagem do gateway é publicada (topic).
const Exchange = "gateway.events"

// Queues liga cada fila às routing keys dela. Cada fila tem um dono.
var Queues = map[string][]string{
	"gateway.billing":  {"job.*"},
	"gateway.charges":  {"charge.verify", "recurrence.verify"},
	"gateway.webhooks": {"subscription.*", "invoice.*"},
	"gateway.emails":   {"subscription.*", "invoice.*"},
}

// RetryStep é uma fila de espera: Q.retry.<Suffix> segura a mensagem por TTL e depois
// a devolve para Q (dead letter).
type RetryStep struct {
	Suffix string
	TTL    time.Duration
}

// DefaultRetrySteps aumentam a espera entre as tentativas: 1 min, 5 min, 30 min, 2 h.
var DefaultRetrySteps = []RetryStep{
	{"1m", time.Minute},
	{"5m", 5 * time.Minute},
	{"30m", 30 * time.Minute},
	{"2h", 2 * time.Hour},
}

// Topology é o conjunto inteiro de exchange, filas, filas de espera e DLQs.
type Topology struct {
	Exchange string
	Queues   map[string][]string
	Retry    []RetryStep
}

// DefaultTopology é a topologia de produção.
func DefaultTopology() Topology {
	return Topology{Exchange: Exchange, Queues: Queues, Retry: DefaultRetrySteps}
}

// RetryQueue dá o nome da fila de espera de um passo.
func RetryQueue(queue, suffix string) string { return queue + ".retry." + suffix }

// DLQ dá o nome da fila de mensagens mortas de uma fila.
func DLQ(queue string) string { return queue + ".dlq" }

// Declare cria tudo (idempotente: declarar de novo com os mesmos argumentos não faz nada).
func (t Topology) Declare(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(t.Exchange, "topic", true, false, false, false, nil); err != nil {
		return fmt.Errorf("rabbitmq: exchange %s: %w", t.Exchange, err)
	}
	for q, keys := range t.Queues {
		if _, err := ch.QueueDeclare(q, true, false, false, false, nil); err != nil {
			return fmt.Errorf("rabbitmq: fila %s: %w", q, err)
		}
		for _, key := range keys {
			if err := ch.QueueBind(q, key, t.Exchange, false, nil); err != nil {
				return fmt.Errorf("rabbitmq: ligar %s a %s: %w", q, key, err)
			}
		}
		for _, step := range t.Retry {
			args := amqp.Table{
				"x-message-ttl":             step.TTL.Milliseconds(),
				"x-dead-letter-exchange":    "",
				"x-dead-letter-routing-key": q,
			}
			if _, err := ch.QueueDeclare(RetryQueue(q, step.Suffix), true, false, false, false, args); err != nil {
				return fmt.Errorf("rabbitmq: fila de espera de %s: %w", q, err)
			}
		}
		if _, err := ch.QueueDeclare(DLQ(q), true, false, false, false, nil); err != nil {
			return fmt.Errorf("rabbitmq: DLQ de %s: %w", q, err)
		}
	}
	return nil
}

// PrefixedTopology é a topologia de produção com um prefixo em todo nome de exchange e
// de fila (os testes rodam um gateway inteiro num broker compartilhado sem tocar nas
// filas de verdade). retry nil quer dizer DefaultRetrySteps.
func PrefixedTopology(prefix string, retry []RetryStep) Topology {
	if retry == nil {
		retry = DefaultRetrySteps
	}
	queues := map[string][]string{}
	for q, keys := range Queues {
		queues[prefix+q] = keys
	}
	return Topology{Exchange: prefix + Exchange, Queues: queues, Retry: retry}
}

// DeclareTopology declara a topologia de produção.
func DeclareTopology(ch *amqp.Channel) error { return DefaultTopology().Declare(ch) }
