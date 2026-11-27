-- +goose Up
-- O endereço do cliente (opcional; o boleto exige): logradouro, número, complemento,
-- bairro, cidade, UF e CEP, num jsonb só, nulo quando a aplicação não mandou.
ALTER TABLE subscriptions ADD COLUMN customer_address jsonb;
ALTER TABLE checkout_sessions ADD COLUMN customer_address jsonb;

-- +goose Down
ALTER TABLE checkout_sessions DROP COLUMN customer_address;
ALTER TABLE subscriptions DROP COLUMN customer_address;
