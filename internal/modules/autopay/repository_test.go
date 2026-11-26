package autopay_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/subscription"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var (
	ctx         = context.Background()
	subs        = subscription.Repository{}
	recurrences = autopay.Repository{}
	now         = time.Date(2027, 3, 10, 12, 0, 0, 0, utils.Manaus)
	cust1       = entities.Customer{Ref: "1", Name: "Cliente Um", Document: "11122233344", Email: "um@example.test"}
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

func TestOneLiveRecurrencePerSubscription(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	s := newSub(t, pool, a, cust1)

	rec := func() entities.Recurrence {
		return entities.Recurrence{ApplicationID: a, SubscriptionID: s.ID, Plan: "plus", Period: utils.PeriodMonthly,
			AmountCents: 6000, FirstDueDate: now, Status: entities.RecurrencePending, ExpiresAt: now.AddDate(0, 0, 7)}
	}
	first := rec()
	tx(t, pool, func(tx pgx.Tx) error { return recurrences.Insert(ctx, tx, &first) })

	second := rec()
	err := database.WithTx(ctx, pool, func(tx pgx.Tx) error { return recurrences.Insert(ctx, tx, &second) })
	if err == nil {
		t.Fatal("a second live recurrence was accepted")
	}

	if _, err := first.Cancel(now); err != nil {
		t.Fatal(err)
	}
	tx(t, pool, func(tx pgx.Tx) error { return recurrences.Update(ctx, tx, first) })
	third := rec()
	tx(t, pool, func(tx pgx.Tx) error { return recurrences.Insert(ctx, tx, &third) })

	tx(t, pool, func(tx pgx.Tx) error {
		live, err := recurrences.LiveFor(ctx, tx, s.ID)
		if err != nil || live.ID != third.ID {
			t.Errorf("LiveRecurrenceFor = %+v, %v", live, err)
		}
		return nil
	})
}
