package jobs

// O scheduler dispara as rotinas periódicas sem o cron do sistema. Ele só publica
// comandos (job.<nome>) no outbox; quem trabalha é o worker. Uma trava consultiva
// (advisory lock) no Postgres impede dois schedulers de dispararem a mesma rotina.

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

// Job é uma rotina e de quanto em quanto tempo ela roda.
type Job struct {
	Name  string
	Every time.Duration
}

// Jobs são as rotinas do gateway.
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

// Scheduler confere as rotinas a cada Tick (um minuto).
type Scheduler struct {
	Pool      *pgxpool.Pool
	Clock     clock.Clock
	Jobs      []Job
	Tick      time.Duration
	Logger    *slog.Logger
	Heartbeat func() // chamado a cada rodada que deu certo (healthcheck); pode ser nil
}

// Run confere as rotinas até ctx ser cancelado.
func (s *Scheduler) Run(ctx context.Context) error {
	tick := s.Tick
	if tick == 0 {
		tick = time.Minute
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		err := s.RunOnce(ctx)
		if err != nil && s.Logger != nil && ctx.Err() == nil {
			s.Logger.Error("scheduler: rodada com erro", "err", err)
		}
		if err == nil && s.Heartbeat != nil {
			s.Heartbeat()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// RunOnce publica cada rotina que venceu, cada uma na sua transação.
func (s *Scheduler) RunOnce(ctx context.Context) error {
	var errs []error
	for _, j := range s.Jobs {
		errs = append(errs, s.fire(ctx, j))
	}
	return errors.Join(errs...)
}

// fire pega a trava da rotina durante a transação (pg_try_advisory_xact_lock: sem
// esperar, solta no commit). Sem a trava, outro scheduler está com ela: pula.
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
