package app

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// StartTrialInput is a customer asking for the free trial.
type StartTrialInput struct {
	Customer entities.Customer
	Plan     utils.PlanCode
}

// StartTrial starts the application's free trial: one per document in each application.
func (s *Service) StartTrial(ctx context.Context, a entities.Application, in StartTrialInput) (entities.Subscription, error) {
	sub, err := entities.NewTrial(a.ID, in.Customer, in.Plan, s.now(), s.policy(a))
	if err != nil {
		return entities.Subscription{}, err
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := s.Repo.GetSubscriptionForUpdate(ctx, tx, a.ID, in.Customer.Ref); err == nil {
			return ErrAlreadySubscribed
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := s.Repo.ClaimTrialDocument(ctx, tx, a.ID, in.Customer.Document, in.Customer.Ref); err != nil {
			return err
		}
		if err := s.Repo.InsertSubscription(ctx, tx, &sub); err != nil {
			return err
		}
		return s.publish(ctx, tx, a, "subscription.trial_started", sub, nil)
	})
	return sub, err
}
