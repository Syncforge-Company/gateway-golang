package subscription

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// SetCustomPrice define um preço especial que vale em toda renovação. No Pix Automático
// o valor autorizado é fixo, então o cliente precisa autorizar o novo: a autorização
// devolvida traz o QR (nil quando a assinatura não é automática).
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
