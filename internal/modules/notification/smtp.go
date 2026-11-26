package notification

import (
	"context"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
)

// SMTPSender manda por um servidor SMTP (STARTTLS quando o servidor oferece).
type SMTPSender struct {
	Host, User, Pass, From string
	Port                   int
}

// Send escreve um e-mail em HTML.
func (s SMTPSender) Send(_ context.Context, e Email) error {
	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	var auth smtp.Auth
	if s.User != "" {
		auth = smtp.PlainAuth("", s.User, s.Pass, s.Host)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s <%s>\r\n", mime.QEncoding.Encode("utf-8", e.FromName), s.From)
	fmt.Fprintf(&b, "Reply-To: %s\r\n", e.ReplyTo)
	fmt.Fprintf(&b, "To: %s\r\n", e.To)
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", e.Subject))
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n")
	b.WriteString(e.HTML)
	if err := smtp.SendMail(addr, auth, s.From, []string{e.To}, []byte(b.String())); err != nil {
		return fmt.Errorf("smtp: enviar: %w", err)
	}
	return nil
}

// AlertFunc monta o alerta dos consumidores: um e-mail para a SyncForge com a fila, o id
// da mensagem, a routing key e o erro, nunca o corpo.
func AlertFunc(sender Sender, to, queue string, logger *slog.Logger) func(context.Context, rabbitmq.Message, error) {
	return func(ctx context.Context, msg rabbitmq.Message, err error) {
		if logger != nil {
			logger.Error("mensagem na DLQ", "queue", queue, "id", msg.ID, "key", msg.RoutingKey, "err", err)
		}
		if to == "" {
			return
		}
		html := fmt.Sprintf("<p>Uma mensagem foi para a DLQ.</p><ul><li>fila: %s</li><li>id: %s</li><li>chave: %s</li><li>tentativas: %d</li><li>erro: %s</li></ul>",
			queue, msg.ID, msg.RoutingKey, msg.Attempt, err)
		_ = sender.Send(ctx, Email{FromName: "Gateway SyncForge", ReplyTo: to, To: to, Subject: "[gateway] mensagem na DLQ: " + msg.RoutingKey, HTML: html})
	}
}
