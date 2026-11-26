package subscription

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// RequestCancel ends the subscription at the end of the paid period.
func (s *Service) RequestCancel(ctx context.Context, a entities.Application, customerRef string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadForApp(ctx, tx, a, customerRef)
		if err != nil {
			return err
		}
		old := sub.Version
		if err := sub.RequestCancel(); err != nil {
			return err
		}
		if err := s.Autopay.CancelLive(ctx, tx, sub.ID); err != nil {
			return err
		}
		if err := s.Repo.Save(ctx, tx, sub, old); err != nil {
			return err
		}
		return s.Events.Publish(ctx, tx, a, "subscription.cancel_requested", sub, nil)
	})
}
