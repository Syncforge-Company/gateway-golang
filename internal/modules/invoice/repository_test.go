package invoice_test

import (
	"context"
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
		tx(t, pool, func(tx pgx.Tx) error { return invoices.Insert(ctx, tx, &inv) })
	}
	mk(sa, now.AddDate(0, 0, -2), entities.InvoiceOpen, "c1")
	mk(sa, now.AddDate(0, 0, 2), entities.InvoiceOpen, "c2")
	mk(sa, now.AddDate(0, 0, -3), entities.InvoicePaid, "c3")
	mk(sb, now.AddDate(0, 0, -2), entities.InvoiceOpen, "c4")

	tx(t, pool, func(tx pgx.Tx) error {
		invs, err := invoices.OpenDueBefore(ctx, tx, a, now)
		if err != nil || len(invs) != 1 || invs[0].BankChargeID != "c1" {
			t.Errorf("OpenInvoicesDueBefore = %+v, %v", invs, err)
		}
		inv, err := invoices.GetByChargeForUpdate(ctx, tx, "c4")
		if err != nil || inv.ApplicationID != b {
			t.Errorf("GetInvoiceByChargeForUpdate = %+v, %v", inv, err)
		}
		return nil
	})
}
