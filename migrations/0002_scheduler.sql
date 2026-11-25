-- +goose Up
-- When each routine last ran (the scheduler publishes job.<name> when it is due).
CREATE TABLE scheduler_runs (
    name        text PRIMARY KEY,
    last_run_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE scheduler_runs;
