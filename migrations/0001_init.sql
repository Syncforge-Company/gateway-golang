-- +goose Up

CREATE TABLE applications (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug                text NOT NULL UNIQUE,
    name                text NOT NULL,
    secret_sealed       bytea NOT NULL,
    events_url          text NOT NULL,
    sender_name         text NOT NULL,
    reply_to            text NOT NULL,
    panel_url           text NOT NULL,
    invoice_description text NOT NULL,
    policy              jsonb NOT NULL DEFAULT '{}',
    active              boolean NOT NULL DEFAULT true,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE subscriptions (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id       uuid NOT NULL REFERENCES applications(id),
    customer_ref         text NOT NULL,
    customer_name        text NOT NULL,
    document             text NOT NULL,
    email                text NOT NULL,
    plan                 text NOT NULL,
    period               text NOT NULL,
    price_cents          bigint NOT NULL DEFAULT 0,
    custom_price         boolean NOT NULL DEFAULT false,
    status               text NOT NULL,
    pay_method           text NOT NULL DEFAULT 'invoice',
    trial_ends_at        timestamptz,
    current_period_end   timestamptz,
    anchor_day           int NOT NULL DEFAULT 0,
    cancel_at_period_end boolean NOT NULL DEFAULT false,
    canceled_at          timestamptz,
    version              bigint NOT NULL DEFAULT 1,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    UNIQUE (application_id, customer_ref)
);
CREATE INDEX subscriptions_status_idx ON subscriptions (application_id, status);

-- Um teste grátis por documento em cada aplicação.
CREATE TABLE trial_documents (
    application_id uuid NOT NULL REFERENCES applications(id),
    document       text NOT NULL,
    customer_ref   text NOT NULL,
    used_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (application_id, document)
);

CREATE TABLE invoices (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id  uuid NOT NULL REFERENCES applications(id),
    subscription_id uuid NOT NULL REFERENCES subscriptions(id),
    plan            text NOT NULL,
    period          text NOT NULL,
    amount_cents    bigint NOT NULL,
    method          text NOT NULL,
    due_date        timestamptz NOT NULL,
    period_start    timestamptz NOT NULL,
    period_end      timestamptz NOT NULL,
    status          text NOT NULL,
    bank_charge_id  text,
    pix_copy_paste  text NOT NULL DEFAULT '',
    boleto_line     text NOT NULL DEFAULT '',
    boleto_url      text NOT NULL DEFAULT '',
    paid_at         timestamptz,
    retries         int NOT NULL DEFAULT 0,
    failed_at       timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX invoices_bank_charge_id_key ON invoices (bank_charge_id) WHERE bank_charge_id IS NOT NULL;
CREATE INDEX invoices_status_due_idx ON invoices (status, due_date);
CREATE INDEX invoices_subscription_idx ON invoices (subscription_id);

-- Autorizações do Pix Automático. No máximo uma viva (pendente ou autorizada) por assinatura.
CREATE TABLE recurrences (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id     uuid NOT NULL REFERENCES applications(id),
    subscription_id    uuid NOT NULL REFERENCES subscriptions(id),
    bank_recurrence_id text,
    plan               text NOT NULL,
    period             text NOT NULL,
    amount_cents       bigint NOT NULL,
    first_due_date     timestamptz NOT NULL,
    pay_first_now      boolean NOT NULL DEFAULT false,
    status             text NOT NULL,
    expires_at         timestamptz NOT NULL,
    authorized_at      timestamptz,
    ended_at           timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX recurrences_bank_id_key ON recurrences (bank_recurrence_id) WHERE bank_recurrence_id IS NOT NULL;
CREATE UNIQUE INDEX recurrences_one_live_key ON recurrences (subscription_id) WHERE status IN ('pending', 'authorized');

CREATE TABLE outbox (
    id           uuid PRIMARY KEY,
    seq          bigint GENERATED ALWAYS AS IDENTITY, -- ordem de publicação (o created_at é o mesmo para uma transação inteira)
    routing_key  text NOT NULL,
    payload      jsonb NOT NULL,
    headers      jsonb NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz
);
CREATE INDEX outbox_unpublished_idx ON outbox (seq) WHERE published_at IS NULL;

CREATE TABLE inbox (
    consumer     text NOT NULL,
    message_id   uuid NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer, message_id)
);

-- Cada lembrete sai no máximo uma vez por dia por assinatura.
CREATE TABLE reminders_sent (
    subscription_id uuid NOT NULL REFERENCES subscriptions(id),
    kind            text NOT NULL,
    day             date NOT NULL,
    PRIMARY KEY (subscription_id, kind, day)
);

-- +goose Down
DROP TABLE reminders_sent;
DROP TABLE inbox;
DROP TABLE outbox;
DROP TABLE recurrences;
DROP TABLE invoices;
DROP TABLE trial_documents;
DROP TABLE subscriptions;
DROP TABLE applications;
