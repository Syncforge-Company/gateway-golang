package subscription

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// View is everything an application may read about one customer.
type View struct {
	Subscription entities.Subscription
	Invoices     []entities.Invoice
	Autopay      *entities.Recurrence // the live recurrence, or the last one; nil if there never was one
}

// GetSubscription returns the customer's subscription, invoices and Pix Automático.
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
