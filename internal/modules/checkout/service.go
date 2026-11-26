// O pacote checkout é a sessão de checkout: o backend da aplicação pede a sessão numa
// rota assinada (Create), e a tela de checkout mostra a sessão (Get) e escolhe a forma
// de pagamento (Pay) nas rotas públicas. O checkout não tem regra de cobrança própria:
// pagar com Pix ou boleto é o Subscribe do módulo subscription, e com Pix Automático é
// o SubscribeAutomatic do autopay. Os casos de uso estão nos arquivos usecase_*.go.
package checkout

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/application"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Service guarda os casos de uso do checkout.
type Service struct {
	Pool          *pgxpool.Pool
	Repo          Repository
	Subscriptions *subscription.Service
	Autopay       *autopay.Service
	Invoices      *invoice.Service
	Apps          *application.Service
	Clock         clock.Clock
	BaseURL       string // endereço da tela de checkout (GATEWAY_CHECKOUT_URL)
	Env           string // "dev" aceita URLs de volta http:// em hosts locais
}

// Payment é o que o cliente usa para pagar a forma escolhida.
type Payment struct {
	Method                 entities.Method
	PixCopyPaste           string // no Pix Automático, o QR de autorização
	BoletoLine             string
	BoletoURL              string
	DueDate                *time.Time
	AuthorizationExpiresAt *time.Time // só no Pix Automático
}

// View é a sessão como a tela de checkout a vê: a situação já calculada e o pagamento.
type View struct {
	Session         entities.CheckoutSession
	ApplicationName string
	Status          entities.CheckoutStatus
	Payment         *Payment
}

// URL é o endereço da tela para a sessão id.
func (s *Service) URL(id string) string {
	return strings.TrimRight(s.BaseURL, "/") + "/c/" + id
}

// application devolve a aplicação da sessão. Uma aplicação desativada pela SyncForge
// não cobra mais ninguém: o checkout dela fica "não encontrado" para a tela, como as
// rotas assinadas já recusam a aplicação.
func (s *Service) application(ctx context.Context, sess entities.CheckoutSession) (entities.Application, error) {
	a, err := s.Apps.ByID(ctx, sess.ApplicationID)
	if err != nil {
		return entities.Application{}, err
	}
	if !a.Active {
		return entities.Application{}, utils.ErrCheckoutNotFound
	}
	return a, nil
}

func (s *Service) now() time.Time { return s.Clock.Now() }

func (s *Service) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return database.WithTx(ctx, s.Pool, fn)
}
