package checkout

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// Get devolve a sessão para a tela de checkout, com a situação calculada agora: é o que
// a tela consulta de 3 em 3 s enquanto o cliente paga. Só leitura, sem trava.
func (s *Service) Get(ctx context.Context, id string) (View, error) {
	var v View
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sess, err := s.Repo.Get(ctx, tx, id)
		if err != nil {
			return err
		}
		a, err := s.application(ctx, sess)
		if err != nil {
			return err
		}
		v, err = s.view(ctx, tx, sess)
		v.ApplicationName = a.Name
		return err
	})
	return v, err
}

// view calcula a situação e o pagamento da sessão:
//   - open: expired depois de ExpiresAt;
//   - pending, com fatura avulsa: completed quando paga, expired quando cancelada;
//   - pending, com Pix Automático: completed quando autorizado (no QR que paga o primeiro
//     período, o pagamento autoriza), expired quando recusado, revogado ou cancelado.
func (s *Service) view(ctx context.Context, tx pgx.Tx, sess entities.CheckoutSession) (View, error) {
	v := View{Session: sess, Status: sess.Status}
	if sess.Status == entities.CheckoutOpen {
		if sess.Expired(s.now()) {
			v.Status = entities.CheckoutExpired
		}
		return v, nil
	}
	p := &Payment{Method: sess.Method, AuthorizationExpiresAt: sess.AuthorizationExpiresAt}
	v.Payment = p
	var inv *entities.Invoice
	if sess.InvoiceID != "" {
		i, err := s.Invoices.Repo.Get(ctx, tx, sess.InvoiceID)
		if err != nil {
			return v, err
		}
		inv = &i
		due := i.DueDate
		p.PixCopyPaste, p.BoletoLine, p.BoletoURL, p.DueDate = i.PixCopyPaste, i.BoletoLine, i.BoletoURL, &due
	}
	if sess.Method != entities.MethodAutomatic {
		switch {
		case inv == nil:
		case inv.Status == entities.InvoicePaid:
			v.Status = entities.CheckoutCompleted
		case inv.Status == entities.InvoiceCanceled:
			v.Status = entities.CheckoutExpired
		}
		return v, nil
	}
	p.PixCopyPaste = sess.AuthorizationQR
	rec, err := s.Autopay.Repo.Get(ctx, tx, sess.RecurrenceID)
	if err != nil {
		return v, err
	}
	switch rec.Status {
	case entities.RecurrenceAuthorized:
		v.Status = entities.CheckoutCompleted
	case entities.RecurrenceDeclined, entities.RecurrenceRevoked, entities.RecurrenceCanceled:
		v.Status = entities.CheckoutExpired
	}
	return v, nil
}
