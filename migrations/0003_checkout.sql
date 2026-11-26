-- +goose Up
-- Sessões de checkout: o pedido de uma aplicação para o cliente pagar na tela de
-- checkout. Só open e pending são gravadas; completed e expired são calculadas na leitura.
CREATE TABLE checkout_sessions (
    id                       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id           uuid NOT NULL REFERENCES applications(id),
    customer_ref             text NOT NULL,
    customer_name            text NOT NULL,
    document                 text NOT NULL,
    email                    text NOT NULL,
    plan                     text NOT NULL,
    period                   text NOT NULL,
    price_cents              bigint NOT NULL CHECK (price_cents > 0),
    methods                  text[] NOT NULL,
    success_url              text NOT NULL,
    cancel_url               text NOT NULL,
    status                   text NOT NULL CHECK (status IN ('open', 'pending')),
    method                   text,
    invoice_id               uuid REFERENCES invoices(id),
    recurrence_id            uuid REFERENCES recurrences(id),
    authorization_qr         text,
    authorization_expires_at timestamptz,
    expires_at               timestamptz NOT NULL,
    created_at               timestamptz NOT NULL DEFAULT now(),
    updated_at               timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX checkout_sessions_application_idx ON checkout_sessions (application_id);

-- +goose Down
DROP TABLE checkout_sessions;
