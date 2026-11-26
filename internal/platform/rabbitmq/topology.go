// Package rabbitmq holds the gateway's RabbitMQ pieces: the topology as code, a
// publisher with confirms and the idempotent consumer.
package rabbitmq

import (
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Exchange is where every message of the gateway is published (topic).
const Exchange = "gateway.events"

// Queues maps each queue to the routing keys bound to it. Each queue has one owner.
var Queues = map[string][]string{
	"gateway.billing":  {"job.*"},
	"gateway.charges":  {"charge.verify", "recurrence.verify"},
	"gateway.webhooks": {"subscription.*", "invoice.*"},
	"gateway.emails":   {"subscription.*", "invoice.*"},
}

// RetryStep is one waiting queue: Q.retry.<Suffix> keeps a message for TTL and then
// dead-letters it back to Q.
type RetryStep struct {
	Suffix string
	TTL    time.Duration
}

// DefaultRetrySteps grow the wait between attempts: 1 min, 5 min, 30 min, 2 h.
var DefaultRetrySteps = []RetryStep{
	{"1m", time.Minute},
	{"5m", 5 * time.Minute},
	{"30m", 30 * time.Minute},
	{"2h", 2 * time.Hour},
}

// Topology is the full set of exchange, queues, waiting queues and DLQs.
type Topology struct {
	Exchange string
	Queues   map[string][]string
	Retry    []RetryStep
}

// DefaultTopology is the production topology.
func DefaultTopology() Topology {
	return Topology{Exchange: Exchange, Queues: Queues, Retry: DefaultRetrySteps}
}

// RetryQueue names the waiting queue of a step.
func RetryQueue(queue, suffix string) string { return queue + ".retry." + suffix }

// DLQ names the dead letter queue of a queue.
func DLQ(queue string) string { return queue + ".dlq" }

// Declare creates everything (idempotent: declaring again with the same arguments is a no-op).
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

// PrefixedTopology is the production topology with every exchange and queue name
// prefixed (tests run a whole gateway on a shared broker without touching the real
// queues). retry nil means DefaultRetrySteps.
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

// DeclareTopology declares the production topology.
func DeclareTopology(ch *amqp.Channel) error { return DefaultTopology().Declare(ch) }
