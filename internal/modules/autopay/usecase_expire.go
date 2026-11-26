package autopay

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// ExpireAuthorizations recusa os QRs que ninguém autorizou a tempo.
func (s *Service) ExpireAuthorizations(ctx context.Context) error {
	return s.Apps.ForEach(ctx, s.Defaults, func(a entities.Application, _ utils.Policy) error {
		now := s.now()
		var recs []entities.Recurrence
		err := s.tx(ctx, func(tx pgx.Tx) error {
			var err error
			recs, err = s.Repo.PendingExpiredBefore(ctx, tx, a.ID, now)
			return err
		})
		if err != nil {
			return err
		}
		var errs []error
		for _, listed := range recs {
			errs = append(errs, s.tx(ctx, func(tx pgx.Tx) error {
				rec, err := s.Repo.GetByBankIDForUpdate(ctx, tx, listed.BankRecurrenceID)
				if err != nil {
					return err
				}
				if !rec.ExpireIfDue(now) {
					return nil
				}
				if err := s.Bank.CancelRecurrence(ctx, rec.BankRecurrenceID); err != nil {
					return fmt.Errorf("banco: cancelar recorrência: %w", err)
				}
				if err := s.Repo.Update(ctx, tx, rec); err != nil {
					return err
				}
				return s.applyRecurrence(ctx, tx, rec)
			}))
		}
		return errors.Join(errs...)
	})
}
