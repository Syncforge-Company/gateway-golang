// Package scheduler fires the periodic routines without the system's cron. It only
// publishes commands (job.<name>) to the outbox; the worker does the work. An advisory
// lock in Postgres keeps two schedulers from firing the same routine.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
)

// Job is one routine and how often it runs.
type Job struct {
	Name  string
	Every time.Duration
}

// Jobs are the gateway's routines.
var Jobs = []Job{
	{"generate_invoices", time.Hour},
	{"send_reminders", time.Hour},
	{"expire_trials", time.Hour},
	{"mark_overdue", time.Hour},
	{"cancel_overdue", time.Hour},
	{"end_canceled_periods", time.Hour},
	{"retry_charges", time.Hour},
	{"expire_authorizations", time.Hour},
	{"reconcile", 24 * time.Hour},
}

// Scheduler checks the routines every Tick (one minute).
type Scheduler struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Jobs   []Job
	Tick   time.Duration
	Logger *slog.Logger
}

// Run checks the routines until ctx is canceled.
func (s *Scheduler) Run(ctx context.Context) error {
	tick := s.Tick
	if tick == 0 {
		tick = time.Minute
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		if err := s.RunOnce(ctx); err != nil && s.Logger != nil && ctx.Err() == nil {
			s.Logger.Error("scheduler: rodada com erro", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// RunOnce publishes every routine that is due, each in its own transaction.
func (s *Scheduler) RunOnce(ctx context.Context) error {
	var errs []error
	for _, j := range s.Jobs {
		errs = append(errs, s.fire(ctx, j))
	}
	return errors.Join(errs...)
}

// fire takes the routine's lock for the transaction (pg_try_advisory_xact_lock: no
// waiting, released at commit). Without the lock, another scheduler has it: skip.
func (s *Scheduler) fire(ctx context.Context, j Job) error {
	return database.WithTx(ctx, s.Pool, func(tx pgx.Tx) error {
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext($1))`, "job:"+j.Name).Scan(&locked); err != nil {
			return fmt.Errorf("scheduler: trava %s: %w", j.Name, err)
		}
		if !locked {
			return nil
		}
		now := s.Clock.Now()
		var last time.Time
		err := tx.QueryRow(ctx, `SELECT last_run_at FROM scheduler_runs WHERE name = $1`, j.Name).Scan(&last)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil && now.Sub(last) < j.Every {
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO scheduler_runs (name, last_run_at) VALUES ($1, $2)
			ON CONFLICT (name) DO UPDATE SET last_run_at = EXCLUDED.last_run_at`, j.Name, now); err != nil {
			return err
		}
		_, err = outbox.Add(ctx, tx, "job."+j.Name, map[string]any{"name": j.Name, "at": now.UTC()})
		return err
	})
}
