-- +goose Up
-- Quando cada rotina rodou pela última vez (o scheduler publica job.<nome> quando ela vence).
CREATE TABLE scheduler_runs (
    name        text PRIMARY KEY,
    last_run_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE scheduler_runs;
