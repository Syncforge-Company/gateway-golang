package event

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Recurrences é o que o publicador precisa para descrever o Pix Automático de uma
// assinatura (o autopay.Repository tem). Declarada aqui, onde é usada, para este pacote
// não importar o módulo autopay, que publica eventos ele mesmo.
type Recurrences interface {
	LiveFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, error)
	LastFor(ctx context.Context, tx pgx.Tx, subID string) (entities.Recurrence, error)
}

// Publisher põe os eventos no outbox, na transação de quem chama.
type Publisher struct {
	Recurrences Recurrences
	Clock       clock.Clock
}

// AutopayOf devolve a recorrência viva, ou a última; nil quando nunca houve uma.
func (p *Publisher) AutopayOf(ctx context.Context, tx pgx.Tx, subID string) (*entities.Recurrence, error) {
	r, err := p.Recurrences.LiveFor(ctx, tx, subID)
	if errors.Is(err, database.ErrNotFound) {
		r, err = p.Recurrences.LastFor(ctx, tx, subID)
	}
	if errors.Is(err, database.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// Publish põe um evento no outbox, na transação de quem chama.
func (p *Publisher) Publish(ctx context.Context, tx pgx.Tx, a entities.Application, typ string, sub entities.Subscription, inv *entities.Invoice) error {
	autopay, err := p.AutopayOf(ctx, tx, sub.ID)
	if err != nil {
		return err
	}
	ev := Event{
		EventID: utils.NewUUID(), Type: typ, OccurredAt: p.Clock.Now().UTC(), ApplicationID: a.ID, Application: a.Slug,
		CustomerRef: sub.Customer.Ref, Version: sub.Version, Subscription: SnapshotOf(sub, autopay),
	}
	if inv != nil {
		ev.Invoice = InvoiceSnapshotOf(*inv)
	}
	_, err = outbox.Add(ctx, tx, typ, ev)
	return err
}
