package subscription

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// SetCustomPrice sets a special price that holds on every renewal. On Pix Automático
// the authorized amount is fixed, so the customer must authorize the new one: the
// returned authorization carries the QR (nil when the subscription is not automatic).
func (s *Service) SetCustomPrice(ctx context.Context, a entities.Application, customerRef string, price utils.Cents, period utils.Period) (*autopay.Authorization, error) {
	var auth *autopay.Authorization
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadForApp(ctx, tx, a, customerRef)
		if err != nil {
			return err
		}
		old := sub.Version
		sub.SetCustomPrice(price, period)
		auth, err = s.Autopay.Replace(ctx, tx, a, sub)
		if err != nil {
			return err
		}
		if err := s.Repo.Save(ctx, tx, sub, old); err != nil {
			return err
		}
		return s.Events.Publish(ctx, tx, a, "subscription.plan_changed", sub, nil)
	})
	return auth, err
}
