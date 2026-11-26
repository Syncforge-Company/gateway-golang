package checkout

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// CreateInput é o que o backend da aplicação manda para abrir um checkout.
type CreateInput struct {
	Customer   entities.Customer
	Plan       utils.PlanCode
	Period     utils.Period
	Price      utils.Cents
	Methods    []entities.Method // vazio quer dizer as três formas
	SuccessURL string
	CancelURL  string
}

// Create abre uma sessão de checkout. As URLs de volta precisam estar no domínio do
// painel da aplicação, e um cliente com assinatura ativa não abre checkout: ele já paga.
func (s *Service) Create(ctx context.Context, a entities.Application, in CreateInput) (entities.CheckoutSession, error) {
	for _, u := range []string{in.SuccessURL, in.CancelURL} {
		if err := a.CheckReturnURL(u, s.Env); err != nil {
			return entities.CheckoutSession{}, err
		}
	}
	sess, err := entities.NewCheckoutSession(a.ID, in.Customer, in.Plan, in.Period, in.Price, in.Methods,
		in.SuccessURL, in.CancelURL, s.now())
	if err != nil {
		return entities.CheckoutSession{}, err
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.Subscriptions.Repo.Get(ctx, tx, a.ID, in.Customer.Ref)
		switch {
		case err == nil && sub.Status == entities.StatusActive:
			return utils.ErrInvalidTransition
		case err != nil && !errors.Is(err, database.ErrNotFound):
			return err
		}
		return s.Repo.Insert(ctx, tx, &sess)
	})
	return sess, err
}
