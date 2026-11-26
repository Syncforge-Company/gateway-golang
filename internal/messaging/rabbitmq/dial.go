package rabbitmq

import (
	"fmt"
	"net/url"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Dial conecta ao RabbitMQ. O erro diz o host, nunca a senha.
func Dial(rawURL string) (*amqp.Connection, error) {
	conn, err := amqp.Dial(rawURL)
	if err != nil {
		host := "?"
		if u, perr := url.Parse(rawURL); perr == nil {
			host = u.Host
		}
		return nil, fmt.Errorf("rabbitmq: sem conexão com %s", host)
	}
	return conn, nil
}
