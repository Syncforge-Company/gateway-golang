package autopay

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// SubscribeAutomatic começa uma assinatura com Pix Automático: o QR só autoriza (teste
// com 3 dias ou mais pela frente) ou também paga o primeiro período. Um pedido pendente
// é devolvido de novo, em vez de um segundo.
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
		// Uma assinatura ativa troca a forma de pagamento em outra rota; uma em atraso paga a
		// fatura aberta (uma segunda fatura seria paga sem renovar nada).
		if sub.Status == entities.StatusActive || sub.Status == entities.StatusPastDue {
			return utils.ErrInvalidTransition
		}
		auth, err = s.newRecurrence(ctx, tx, a, sub, in.Plan, in.Period, in.Price, entities.PlanAutopay(sub, in.Period, s.now()))
		return err
	})
	return auth, err
}
