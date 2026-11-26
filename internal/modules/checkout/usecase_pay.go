package checkout

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Pay registra a forma de pagamento escolhida na tela e cria o pagamento pelos casos de
// uso de sempre: Subscribe para Pix e boleto, SubscribeAutomatic para o Pix Automático.
// A sessão fica travada durante a escolha, então dois cliques ao mesmo tempo dão um
// pagamento só. Pedir de novo a mesma forma devolve o mesmo pagamento.
func (s *Service) Pay(ctx context.Context, id string, m entities.Method) (View, error) {
	err := s.tx(ctx, func(tx pgx.Tx) error {
		sess, err := s.Repo.GetForUpdate(ctx, tx, id)
		if err != nil {
			return err
		}
		again, err := sess.Choose(m, s.now())
		if err != nil || again {
			return err
		}
		a, err := s.application(ctx, sess)
		if err != nil {
			return err
		}
		if m == entities.MethodAutomatic {
			auth, err := s.Autopay.SubscribeAutomatic(ctx, a, autopay.SubscribeInput{
				Customer: sess.Customer, Plan: sess.Plan, Period: sess.Period, Price: sess.PriceCents,
			})
			if err != nil {
				return err
			}
			r := auth.Recurrence
			if r.AmountCents != sess.PriceCents || r.Plan != sess.Plan || r.Period != sess.Period {
				return utils.ErrInvalidTransition // já havia um pedido de Pix Automático com outro valor
			}
			expires := auth.ExpiresAt
			sess.RecurrenceID, sess.AuthorizationQR, sess.AuthorizationExpiresAt, sess.InvoiceID = r.ID, auth.QR, &expires, ""
			if auth.FirstInvoice != nil {
				sess.InvoiceID = auth.FirstInvoice.ID
			}
		} else {
			inv, _, err := s.Subscriptions.Subscribe(ctx, a, subscription.SubscribeInput{
				Customer: sess.Customer, Plan: sess.Plan, Period: sess.Period, Price: sess.PriceCents, Method: m,
			})
			if err != nil {
				return err
			}
			if inv.AmountCents != sess.PriceCents || inv.Plan != sess.Plan || inv.Period != sess.Period {
				return utils.ErrInvalidTransition // já havia uma fatura em aberto com outro valor
			}
			// uma fatura avulsa que já estava em aberto pode ter a outra forma (Pix ou boleto):
			// a sessão mostra a forma da fatura que o cliente vai pagar de fato
			sess.InvoiceID, sess.Method = inv.ID, inv.Method
		}
		return s.Repo.Update(ctx, tx, sess)
	})
	if err != nil {
		return View{}, err
	}
	return s.Get(ctx, id)
}
