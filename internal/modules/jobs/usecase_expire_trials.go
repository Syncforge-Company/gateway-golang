package jobs

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// ExpireTrials encerra os testes cujo último dia passou.
func (s *Service) ExpireTrials(ctx context.Context) error {
	return s.Apps.ForEach(ctx, s.Defaults, func(a entities.Application, _ utils.Policy) error {
		now := s.now()
		subs, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Subscriptions.TrialsEndingBefore(ctx, tx, a.ID, now)
		})
		if err != nil {
			return err
		}
		return s.eachSub(ctx, subs, func(tx pgx.Tx, sub *entities.Subscription) error {
			old := sub.Version
			if err := sub.ExpireTrial(now); err != nil {
				return nil // não está mais em teste: nada a fazer
			}
			if err := s.Subscriptions.Save(ctx, tx, *sub, old); err != nil {
				return err
			}
			return s.Events.Publish(ctx, tx, a, "subscription.trial_expired", *sub, nil)
		})
	})
}
