// O pacote subscription é a assinatura do cliente numa aplicação: o teste grátis,
// assinar com fatura avulsa, ler, cancelar, o preço especial e trazer um cliente que já
// paga. O controller dele atende /v1/customers/{ref}/... e manda os pedidos do Pix
// Automático para o módulo autopay. Os casos de uso estão nos arquivos usecase_*.go.
package subscription

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Service guarda os casos de uso da assinatura.
type Service struct {
	Pool     *pgxpool.Pool
	Repo     Repository
	Invoices *invoice.Service
	Autopay  *autopay.Service
	Events   *event.Publisher
	Clock    clock.Clock
	Defaults utils.Policy
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, fn)
}

func (s *Service) policy(a entities.Application) utils.Policy { return a.Policy(s.Defaults) }

func customerNotFound(err error) error {
	if errors.Is(err, database.ErrNotFound) {
		return utils.ErrCustomerNotFound
	}
	return err
}

// loadForApp trava a assinatura do cliente na aplicação da chamada.
func (s *Service) loadForApp(ctx context.Context, tx pgx.Tx, a entities.Application, ref string) (entities.Subscription, error) {
	sub, err := s.Repo.GetForUpdate(ctx, tx, a.ID, ref)
	return sub, customerNotFound(err)
}

// loadOrCreate trava a assinatura do cliente e a cria (já sem teste) quando o cliente é novo.
func (s *Service) loadOrCreate(ctx context.Context, tx pgx.Tx, a entities.Application, c entities.Customer, plan utils.PlanCode) (entities.Subscription, error) {
	sub, err := s.Repo.GetForUpdate(ctx, tx, a.ID, c.Ref)
	if errors.Is(err, database.ErrNotFound) {
		sub = entities.NewWithoutTrial(a.ID, c, plan, s.now())
		err = s.Repo.Insert(ctx, tx, &sub)
		return sub, err
	}
	if err == nil && c.Address != nil && (sub.Customer.Address == nil || *sub.Customer.Address != *c.Address) {
		// o cliente que já tinha assinatura (em teste, por exemplo) mandou o endereço agora
		sub.Customer.Address = c.Address
		err = s.Repo.SetCustomerAddress(ctx, tx, sub.ID, c.Address)
	}
	return sub, err
}
