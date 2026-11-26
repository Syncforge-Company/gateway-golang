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

// SMTPSender sends through an SMTP server (STARTTLS when offered).
type SMTPSender struct {
	Host, User, Pass, From string
	Port                   int
}

// Send writes one HTML e-mail.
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

// AlertFunc builds the consumers' alert: an e-mail to the SyncForge with the queue,
// the message id, the routing key and the error, never the body.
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
