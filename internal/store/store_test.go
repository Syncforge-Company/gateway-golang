package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/store"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var (
	ctx   = context.Background()
	st    = store.Store{}
	now   = time.Date(2027, 3, 10, 12, 0, 0, 0, utils.Manaus)
	cust1 = entities.Customer{Ref: "1", Name: "Cliente Um", Document: "11122233344", Email: "um@example.test"}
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
	tx(t, pool, func(tx pgx.Tx) error { return st.InsertSubscription(ctx, tx, &s) })
	if s.ID == "" {
		t.Fatal("InsertSubscription did not set the id")
	}
	return s
}

func TestClaimTrialDocumentTwiceFails(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	tx(t, pool, func(tx pgx.Tx) error { return st.ClaimTrialDocument(ctx, tx, a, "11122233344", "1") })
	err := database.WithTx(ctx, pool, func(tx pgx.Tx) error {
		return st.ClaimTrialDocument(ctx, tx, a, "11122233344", "2")
	})
	if !errors.Is(err, store.ErrTrialUsed) {
		t.Fatalf("second claim err = %v, want ErrTrialUsed", err)
	}
}

func TestSameDocumentTrialsInTwoApps(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	b := testdb.InsertApp(t, pool, "b")
	tx(t, pool, func(tx pgx.Tx) error { return st.ClaimTrialDocument(ctx, tx, a, "11122233344", "1") })
	tx(t, pool, func(tx pgx.Tx) error { return st.ClaimTrialDocument(ctx, tx, b, "11122233344", "1") })
}

func TestStoreScopesByApplication(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	b := testdb.InsertApp(t, pool, "b")
	s := newSub(t, pool, a, cust1)

	tx(t, pool, func(tx pgx.Tx) error {
		got, err := st.GetSubscriptionForUpdate(ctx, tx, a, "1")
		if err != nil || got.ID != s.ID || got.Customer.Email != cust1.Email || got.Status != entities.StatusTrialExpired {
			t.Errorf("A sees its customer: %+v, %v", got, err)
		}
		if _, err := st.GetSubscriptionForUpdate(ctx, tx, b, "1"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("B sees A's customer: err = %v", err)
		}
		if invs, err := st.InvoicesFor(ctx, tx, b, s.ID); err != nil || len(invs) != 0 {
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
	tx(t, pool, func(tx pgx.Tx) error { return st.UpdateSubscription(ctx, tx, s, old) })

	err := database.WithTx(ctx, pool, func(tx pgx.Tx) error { return st.UpdateSubscription(ctx, tx, s, old) })
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale update err = %v, want ErrConflict", err)
	}

	tx(t, pool, func(tx pgx.Tx) error {
		got, err := st.GetSubscriptionByIDForUpdate(ctx, tx, s.ID)
		if err != nil || got.Status != entities.StatusActive || got.Version != s.Version || got.PriceCents != 6000 || got.AnchorDay != 10 {
			t.Errorf("after update: %+v %v", got, err)
		}
		if !got.CurrentPeriodEnd.Equal(s.CurrentPeriodEnd) {
			t.Errorf("CurrentPeriodEnd = %s, want %s", got.CurrentPeriodEnd, s.CurrentPeriodEnd)
		}
		return nil
	})
}

func TestOpenInvoicesDueBefore(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	b := testdb.InsertApp(t, pool, "b")
	sa := newSub(t, pool, a, cust1)
	sb := newSub(t, pool, b, cust1)

	mk := func(s entities.Subscription, due time.Time, status entities.InvoiceStatus, charge string) {
		inv := entities.Invoice{ApplicationID: s.ApplicationID, SubscriptionID: s.ID, Plan: "plus", Period: utils.PeriodMonthly,
			AmountCents: 6000, Method: entities.MethodPix, DueDate: due, PeriodStart: due, PeriodEnd: due.AddDate(0, 1, 0),
			Status: status, BankChargeID: charge}
		tx(t, pool, func(tx pgx.Tx) error { return st.InsertInvoice(ctx, tx, &inv) })
	}
	mk(sa, now.AddDate(0, 0, -2), entities.InvoiceOpen, "c1")
	mk(sa, now.AddDate(0, 0, 2), entities.InvoiceOpen, "c2")
	mk(sa, now.AddDate(0, 0, -3), entities.InvoicePaid, "c3")
	mk(sb, now.AddDate(0, 0, -2), entities.InvoiceOpen, "c4")

	tx(t, pool, func(tx pgx.Tx) error {
		invs, err := st.OpenInvoicesDueBefore(ctx, tx, a, now)
		if err != nil || len(invs) != 1 || invs[0].BankChargeID != "c1" {
			t.Errorf("OpenInvoicesDueBefore = %+v, %v", invs, err)
		}
		inv, err := st.GetInvoiceByChargeForUpdate(ctx, tx, "c4")
		if err != nil || inv.ApplicationID != b {
			t.Errorf("GetInvoiceByChargeForUpdate = %+v, %v", inv, err)
		}
		return nil
	})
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
	tx(t, pool, func(tx pgx.Tx) error { return st.InsertRecurrence(ctx, tx, &first) })

	second := rec()
	err := database.WithTx(ctx, pool, func(tx pgx.Tx) error { return st.InsertRecurrence(ctx, tx, &second) })
	if err == nil {
		t.Fatal("a second live recurrence was accepted")
	}

	if _, err := first.Cancel(now); err != nil {
		t.Fatal(err)
	}
	tx(t, pool, func(tx pgx.Tx) error { return st.UpdateRecurrence(ctx, tx, first) })
	third := rec()
	tx(t, pool, func(tx pgx.Tx) error { return st.InsertRecurrence(ctx, tx, &third) })

	tx(t, pool, func(tx pgx.Tx) error {
		live, err := st.LiveRecurrenceFor(ctx, tx, s.ID)
		if err != nil || live.ID != third.ID {
			t.Errorf("LiveRecurrenceFor = %+v, %v", live, err)
		}
		return nil
	})
}

func TestReminderOncePerDay(t *testing.T) {
	pool := testdb.Fresh(t)
	a := testdb.InsertApp(t, pool, "a")
	s := newSub(t, pool, a, cust1)
	tx(t, pool, func(tx pgx.Tx) error {
		first, err := st.MarkReminderSent(ctx, tx, s.ID, "trial_ending", now)
		if err != nil || !first {
			t.Errorf("first = %v %v", first, err)
		}
		again, err := st.MarkReminderSent(ctx, tx, s.ID, "trial_ending", now)
		if err != nil || again {
			t.Errorf("again = %v %v", again, err)
		}
		return nil
	})
}
