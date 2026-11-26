package jobs

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
)

// Reconcile pede ao worker para conferir, no banco, toda cobrança em aberto e toda
// recorrência viva: um webhook perdido é corrigido no máximo no dia seguinte.
func (s *Service) Reconcile(ctx context.Context) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		invs, err := s.Invoices.Repo.AllOpen(ctx, tx)
		if err != nil {
			return err
		}
		for _, inv := range invs {
			if _, err := outbox.Add(ctx, tx, "charge.verify", map[string]string{"charge_id": inv.BankChargeID}); err != nil {
				return err
			}
		}
		recs, err := s.Autopay.Repo.AllLive(ctx, tx)
		if err != nil {
			return err
		}
		for _, r := range recs {
			if _, err := outbox.Add(ctx, tx, "recurrence.verify", map[string]string{"recurrence_id": r.BankRecurrenceID}); err != nil {
				return err
			}
		}
		return nil
	})
}
