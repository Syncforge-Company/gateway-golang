package subscription_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/invoice"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var (
	ctx      = context.Background()
	subs     = subscription.Repository{}
	invoices = invoice.Repository{}
	now      = time.Date(2027, 3, 10, 12, 0, 0, 0, utils.Manaus)
	cust1    = entities.Customer{Ref: "1", Name: "Cliente Um", Document: "11122233344", Email: "um@example.test"}
)

func tx(t *testing.T, pool *pgxpool.Pool, fn func(pgx.Tx) error) {
	t.Helper()
	if err := database.WithTx(ctx, pool, fn); err != nil {
		t.Fatalf("tx: %v", err)
	}
}

func newSub(t *testing.T, pool *pgxpool.Pool, appID string, c entities.Customer) entities.Subscription {
	t.Helper()
	s := entities.NewWithoutTrial(appID, c, "plus", now)
	tx(t, pool, func(tx pgx.Tx) error { return subs.Insert(ctx, tx, &s) })
	if s.ID == "" {
		t.Fatal("Insert did not set the id")
	}
	return s
}

func TestClaimTrialDocumentTwiceFails(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	tx(t, pool, func(tx pgx.Tx) error { return subs.ClaimTrialDocument(ctx, tx, a, "11122233344", "1") })
	err := database.WithTx(ctx, pool, func(tx pgx.Tx) error {
		return subs.ClaimTrialDocument(ctx, tx, a, "11122233344", "2")
	})
	if !errors.Is(err, utils.ErrTrialUsed) {
		t.Fatalf("second claim err = %v, want ErrTrialUsed", err)
	}
}

func TestSameDocumentTrialsInTwoApps(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	b := testdb.InsertApp(t, pool, "b")
	tx(t, pool, func(tx pgx.Tx) error { return subs.ClaimTrialDocument(ctx, tx, a, "11122233344", "1") })
	tx(t, pool, func(tx pgx.Tx) error { return subs.ClaimTrialDocument(ctx, tx, b, "11122233344", "1") })
}

func TestStoreScopesByApplication(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	b := testdb.InsertApp(t, pool, "b")
	s := newSub(t, pool, a, cust1)

	tx(t, pool, func(tx pgx.Tx) error {
		got, err := subs.GetForUpdate(ctx, tx, a, "1")
		if err != nil || got.ID != s.ID || got.Customer.Email != cust1.Email || got.Status != entities.StatusTrialExpired {
			t.Errorf("A sees its customer: %+v, %v", got, err)
		}
		if _, err := subs.GetForUpdate(ctx, tx, b, "1"); !errors.Is(err, database.ErrNotFound) {
			t.Errorf("B sees A's customer: err = %v", err)
		}
		if invs, err := invoices.ListFor(ctx, tx, b, s.ID); err != nil || len(invs) != 0 {
			t.Errorf("B lists A's invoices: %v %v", invs, err)
		}
		return nil
	})
}

func TestUpdateSubscriptionStaleVersionConflicts(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	s := newSub(t, pool, a, cust1)

	old := s.Version
	if err := s.Activate(now, now, "plus", utils.PeriodMonthly, 6000); err != nil {
		t.Fatal(err)
	}
	tx(t, pool, func(tx pgx.Tx) error { return subs.Update(ctx, tx, s, old) })

	err := database.WithTx(ctx, pool, func(tx pgx.Tx) error { return subs.Update(ctx, tx, s, old) })
	if !errors.Is(err, database.ErrConflict) {
		t.Fatalf("stale update err = %v, want ErrConflict", err)
	}

	tx(t, pool, func(tx pgx.Tx) error {
		got, err := subs.GetByIDForUpdate(ctx, tx, s.ID)
		if err != nil || got.Status != entities.StatusActive || got.Version != s.Version || got.PriceCents != 6000 || got.AnchorDay != 10 {
			t.Errorf("after update: %+v %v", got, err)
		}
		if !got.CurrentPeriodEnd.Equal(s.CurrentPeriodEnd) {
			t.Errorf("CurrentPeriodEnd = %s, want %s", got.CurrentPeriodEnd, s.CurrentPeriodEnd)
		}
		return nil
	})
}

func TestReminderOncePerDay(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	s := newSub(t, pool, a, cust1)
	tx(t, pool, func(tx pgx.Tx) error {
		first, err := subs.MarkReminderSent(ctx, tx, s.ID, "trial_ending", now)
		if err != nil || !first {
			t.Errorf("first = %v %v", first, err)
		}
		again, err := subs.MarkReminderSent(ctx, tx, s.ID, "trial_ending", now)
		if err != nil || again {
			t.Errorf("again = %v %v", again, err)
		}
		return nil
	})
}
