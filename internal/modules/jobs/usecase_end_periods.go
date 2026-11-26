package jobs

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// EndCanceledPeriods cancela as assinaturas que pediram o cancelamento, quando o período delas termina.
func (s *Service) EndCanceledPeriods(ctx context.Context) error {
	return s.Apps.ForEach(ctx, s.Defaults, func(a entities.Application, _ utils.Policy) error {
		now := s.now()
		subs, err := s.listSubs(ctx, func(tx pgx.Tx) ([]entities.Subscription, error) {
			return s.Subscriptions.EndingPeriodsBefore(ctx, tx, a.ID, now)
		})
		if err != nil {
			return err
		}
		return s.eachSub(ctx, subs, func(tx pgx.Tx, sub *entities.Subscription) error {
			old := sub.Version
			if sub.EndPeriod(now) != nil {
				return nil
			}
			if err := s.Subscriptions.Save(ctx, tx, *sub, old); err != nil {
				return err
			}
			return s.Events.Publish(ctx, tx, a, "subscription.canceled", *sub, nil)
		})
	})
}
