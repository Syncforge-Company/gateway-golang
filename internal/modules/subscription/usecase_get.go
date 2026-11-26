package subscription

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// View é tudo o que uma aplicação pode ler sobre um cliente.
type View struct {
	Subscription entities.Subscription
	Invoices     []entities.Invoice
	Autopay      *entities.Recurrence // a recorrência viva, ou a última; nil se nunca houve uma
}

// GetSubscription devolve a assinatura, as faturas e o Pix Automático do cliente.
func (s *Service) GetSubscription(ctx context.Context, a entities.Application, customerRef string) (View, error) {
	var v View
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadForApp(ctx, tx, a, customerRef)
		if err != nil {
			return err
		}
		invs, err := s.Invoices.Repo.ListFor(ctx, tx, a.ID, sub.ID)
		if err != nil {
			return err
		}
		autopay, err := s.Events.AutopayOf(ctx, tx, sub.ID)
		if err != nil {
			return err
		}
		v = View{Subscription: sub, Invoices: invs, Autopay: autopay}
		return nil
	})
	return v, err
}
