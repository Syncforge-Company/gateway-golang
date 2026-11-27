package inter

import (
	"context"
	"fmt"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

// O Pix Automático do Inter vem na etapa 2: até lá, as recorrências respondem
// bank.ErrNotSupported e o checkout não oferece a forma (Supports).

var _ bank.Provider = (*Client)(nil)

var errAutopay = fmt.Errorf("%w: o Pix Automático ainda não está disponível com o Inter", bank.ErrNotSupported)

// Supports diz as formas que o adaptador faz: Pix e boleto.
func (c *Client) Supports(m entities.Method) bool {
	return m == entities.MethodPix || m == entities.MethodBoleto
}

// CreateRecurrence ainda não existe no Inter (etapa 2).
func (c *Client) CreateRecurrence(context.Context, bank.RecurrenceRequest) (bank.Recurrence, error) {
	return bank.Recurrence{}, errAutopay
}

// GetRecurrence ainda não existe no Inter (etapa 2).
func (c *Client) GetRecurrence(context.Context, string) (bank.Recurrence, error) {
	return bank.Recurrence{}, errAutopay
}

// CancelRecurrence ainda não existe no Inter (etapa 2).
func (c *Client) CancelRecurrence(context.Context, string) error { return errAutopay }

// ScheduleCharge ainda não existe no Inter (etapa 2).
func (c *Client) ScheduleCharge(context.Context, bank.ScheduleRequest) (bank.Charge, error) {
	return bank.Charge{}, errAutopay
}

// RetryCharge ainda não existe no Inter (etapa 2).
func (c *Client) RetryCharge(context.Context, string) error { return errAutopay }
