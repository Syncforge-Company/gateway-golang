package autopay

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// SubscribeAutomatic starts a Pix Automático subscription: the QR only authorizes
// (trial with 3 or more days left) or also pays the first period. A pending request
// is returned again instead of a second one.
func (s *Service) SubscribeAutomatic(ctx context.Context, a entities.Application, in SubscribeInput) (Authorization, error) {
	var auth Authorization
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sub, err := s.loadOrCreate(ctx, tx, a, in.Customer, in.Plan)
		if err != nil {
			return err
		}
		live, ok, err := s.Live(ctx, tx, sub.ID)
		if err != nil {
			return err
		}
		if ok {
			if live.Status == entities.RecurrenceAuthorized {
				return utils.ErrAlreadyAutomatic
			}
			auth, err = s.pendingAuthorization(ctx, tx, live)
			return err
		}
		// An active subscription changes its method instead; a past-due one pays the open
		// invoice (a second invoice would be paid without renewing anything).
		if sub.Status == entities.StatusActive || sub.Status == entities.StatusPastDue {
			return utils.ErrInvalidTransition
		}
		auth, err = s.newRecurrence(ctx, tx, a, sub, in.Plan, in.Period, in.Price, entities.PlanAutopay(sub, in.Period, s.now()))
		return err
	})
	return auth, err
}
