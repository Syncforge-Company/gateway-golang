package integration

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/jobs"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
)

var ctx = context.Background()

func jobRows(t *testing.T, pool *pgxpool.Pool, key string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE routing_key = $1`, key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var testJobs = []jobs.Job{{Name: "generate_invoices", Every: time.Hour}, {Name: "reconcile", Every: 24 * time.Hour}}

func TestJobRunsWhenDue(t *testing.T) {
	pool := testdb.Fresh(t)
	clk := clock.NewManual(time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC))
	s := &jobs.Scheduler{Pool: pool, Clock: clk, Jobs: testJobs}
	if err := s.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if jobRows(t, pool, "job.generate_invoices") != 1 || jobRows(t, pool, "job.reconcile") != 1 {
		t.Fatal("jobs not published on the first run")
	}
	clk.Advance(time.Hour)
	_ = s.RunOnce(ctx)
	if jobRows(t, pool, "job.generate_invoices") != 2 || jobRows(t, pool, "job.reconcile") != 1 {
		t.Fatal("after 1h only the hourly job runs again")
	}
}

func TestJobSkippedBeforeInterval(t *testing.T) {
	pool := testdb.Fresh(t)
	clk := clock.NewManual(time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC))
	s := &jobs.Scheduler{Pool: pool, Clock: clk, Jobs: testJobs}
	_ = s.RunOnce(ctx)
	clk.Advance(30 * time.Minute)
	_ = s.RunOnce(ctx)
	if jobRows(t, pool, "job.generate_invoices") != 1 {
		t.Fatal("ran again before the interval")
	}
}

func TestTwoSchedulersOneRun(t *testing.T) {
	pool := testdb.Fresh(t)
	clk := clock.NewManual(time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC))
	a := &jobs.Scheduler{Pool: pool, Clock: clk, Jobs: testJobs}
	b := &jobs.Scheduler{Pool: pool, Clock: clk, Jobs: testJobs}
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(2)
		go func() { defer wg.Done(); _ = a.RunOnce(ctx) }()
		go func() { defer wg.Done(); _ = b.RunOnce(ctx) }()
	}
	wg.Wait()
	if n := jobRows(t, pool, "job.generate_invoices"); n != 1 {
		t.Fatalf("generate_invoices published %d times", n)
	}
}

func TestDefaultJobsCoverEveryRoutine(t *testing.T) {
	want := map[string]time.Duration{
		"generate_invoices": time.Hour, "send_reminders": time.Hour, "expire_trials": time.Hour, "mark_overdue": time.Hour,
		"cancel_overdue": time.Hour, "end_canceled_periods": time.Hour, "retry_charges": time.Hour,
		"expire_authorizations": time.Hour, "reconcile": 24 * time.Hour,
	}
	if len(jobs.Jobs) != len(want) {
		t.Fatalf("jobs = %v", jobs.Jobs)
	}
	for _, j := range jobs.Jobs {
		if want[j.Name] != j.Every {
			t.Errorf("%s every %s", j.Name, j.Every)
		}
	}
}

// O scheduler marca o batimento a cada rodada que deu certo.
func TestSchedulerBeatsEachRound(t *testing.T) {
	pool := testdb.Fresh(t)
	var beats atomic.Int32
	s := &jobs.Scheduler{Pool: pool, Clock: clock.NewManual(time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)), Jobs: testJobs,
		Tick: 20 * time.Millisecond, Heartbeat: func() { beats.Add(1) }}
	run, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_ = s.Run(run)
	if beats.Load() < 2 {
		t.Fatalf("batimentos = %d", beats.Load())
	}
}
