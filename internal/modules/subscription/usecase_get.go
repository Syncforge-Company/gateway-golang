package subscription

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// View é tudo o que uma aplicação pode ler sobre um cliente.
type View struct {
	Subscription entities.Subscription
	Invoices     []entities.Invoice
	Autopay      *entities.Recurrence // a recorrência viva, ou a última; nil se nunca houve uma
}

// GetSubscription devolve a assinatura, as faturas e o Pix Automático do cliente. É só
// leitura: não trava nenhuma linha, então nunca espera uma rotina que esteja mexendo nela.
func (s *Service) GetSubscription(ctx context.Context, a entities.Application, customerRef string) (View, error) {
	var v View
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.Repo.Get(ctx, tx, a.ID, customerRef)
		if err != nil {
			return customerNotFound(err)
		}
		invs, err := s.Invoices.Repo.ListFor(ctx, tx, a.ID, sub.ID)
		if err != nil {
			return err
		}
		v = View{Subscription: sub, Invoices: invs}
		rec, err := s.Autopay.Repo.CurrentFor(ctx, tx, sub.ID)
		switch {
		case err == nil:
			v.Autopay = &rec
		case !errors.Is(err, database.ErrNotFound):
			return err
		}
		return nil
	})
	return v, err
}
