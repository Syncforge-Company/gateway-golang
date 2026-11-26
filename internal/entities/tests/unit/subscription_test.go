package unit

import (
	"errors"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var (
	customer   = entities.Customer{Ref: "1", Name: "Loja Exemplo", Document: "12345678000190", Email: "financeiro@exemplo.com"}
	policy14   = utils.Policy{TrialDays: 14, InvoiceLeadDays: 5, GraceDays: 3, DueReminderDays: 3, TrialReminderDays: []int{3, 1}}
	noonManaus = func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, utils.Manaus) }
)

func mustTrial(t *testing.T, now time.Time, pol utils.Policy) entities.Subscription {
	t.Helper()
	s, err := entities.NewTrial("app-a", customer, "plus", now, pol)
	if err != nil {
		t.Fatalf("NewTrial: %v", err)
	}
	return s
}

func TestTrialStartsWithPolicyDays(t *testing.T) {
	for _, days := range []int{14, 7} {
		pol := policy14
		pol.TrialDays = days
		s := mustTrial(t, noonManaus(2027, 3, 1), pol)
		if s.Status != entities.StatusTrialing || s.Version != 1 || s.PayMethod != entities.PayInvoice || s.PriceCents != 0 {
			t.Errorf("NewTrial(%d) = %+v", days, s)
		}
		if want := date(2027, 3, 1+days); !s.TrialEndsAt.Equal(want) {
			t.Errorf("TrialEndsAt = %s, want %s", s.TrialEndsAt, want)
		}
	}
}

func TestNoTrialWhenPolicyZero(t *testing.T) {
	pol := policy14
	pol.TrialDays = 0
	if _, err := entities.NewTrial("app-b", customer, "plus", noonManaus(2027, 3, 1), pol); !errors.Is(err, utils.ErrNoTrial) {
		t.Fatalf("err = %v, want ErrNoTrial", err)
	}
}

func TestNewWithoutTrialStartsExpired(t *testing.T) {
	s := entities.NewWithoutTrial("app-b", customer, "pro", noonManaus(2027, 3, 1))
	if s.Status != entities.StatusTrialExpired || s.Version != 1 || s.PayMethod != entities.PayInvoice {
		t.Fatalf("NewWithoutTrial = %+v", s)
	}
	if !s.TrialEndsAt.Equal(date(2027, 3, 1)) {
		t.Errorf("TrialEndsAt = %s", s.TrialEndsAt)
	}
}

func TestExpireTrialBeforeEndFails(t *testing.T) {
	s := mustTrial(t, noonManaus(2027, 3, 1), policy14)
	if err := s.ExpireTrial(noonManaus(2027, 3, 14)); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Fatalf("early ExpireTrial err = %v", err)
	}
	if err := s.ExpireTrial(date(2027, 3, 15)); err != nil || s.Status != entities.StatusTrialExpired {
		t.Fatalf("ExpireTrial at end: err=%v status=%s", err, s.Status)
	}
}

func TestActivateFromEachAllowedState(t *testing.T) {
	paid := noonManaus(2027, 3, 10)
	for _, from := range []entities.Status{entities.StatusTrialing, entities.StatusTrialExpired, entities.StatusPastDue, entities.StatusCanceled} {
		s := mustTrial(t, noonManaus(2027, 3, 1), policy14)
		s.Status = from
		if err := s.Activate(paid, paid, "plus", utils.PeriodMonthly, 6000); err != nil || s.Status != entities.StatusActive {
			t.Errorf("Activate from %s: err=%v status=%s", from, err, s.Status)
		}
	}
	s := mustTrial(t, noonManaus(2027, 3, 1), policy14)
	s.Status = entities.StatusActive
	if err := s.Activate(paid, paid, "plus", utils.PeriodMonthly, 6000); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Errorf("Activate from active err = %v", err)
	}
}

func TestActivateSetsAnchorAndPeriodEnd(t *testing.T) {
	s := mustTrial(t, noonManaus(2027, 1, 20), policy14)
	paid := noonManaus(2027, 1, 31)
	if err := s.Activate(paid, paid, "plus", utils.PeriodMonthly, 6000); err != nil {
		t.Fatal(err)
	}
	if s.AnchorDay != 31 || !s.CurrentPeriodEnd.Equal(date(2027, 2, 28)) {
		t.Errorf("anchor=%d end=%s", s.AnchorDay, s.CurrentPeriodEnd)
	}
	if s.Plan != "plus" || s.Period != utils.PeriodMonthly || s.PriceCents != 6000 {
		t.Errorf("plan/period/price not set: %+v", s)
	}
}

func TestActivateFromTrialEndKeepsTrialDays(t *testing.T) {
	s := mustTrial(t, noonManaus(2027, 3, 6), policy14) // termina em 20/03
	if err := s.Activate(noonManaus(2027, 3, 18), date(2027, 3, 20), "plus", utils.PeriodMonthly, 6000); err != nil {
		t.Fatal(err)
	}
	if !s.CurrentPeriodEnd.Equal(date(2027, 4, 20)) {
		t.Errorf("end = %s, want 20/04/2027", s.CurrentPeriodEnd)
	}
}

func TestActivateUntilOnlyFromTrialing(t *testing.T) {
	s := mustTrial(t, noonManaus(2027, 3, 1), policy14)
	if err := s.ActivateUntil(date(2027, 3, 15), "plus", utils.PeriodMonthly, 6000); err != nil {
		t.Fatal(err)
	}
	if s.Status != entities.StatusActive || !s.CurrentPeriodEnd.Equal(date(2027, 3, 15)) || s.AnchorDay != 15 || s.PayMethod != entities.PayAutomatic {
		t.Errorf("ActivateUntil = %+v", s)
	}
	e := entities.NewWithoutTrial("app-b", customer, "pro", noonManaus(2027, 3, 1))
	if err := e.ActivateUntil(date(2027, 3, 15), "pro", utils.PeriodMonthly, 3000); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Errorf("from trial_expired err = %v", err)
	}
}

func TestRenewKeepsAnchor(t *testing.T) {
	s := mustTrial(t, noonManaus(2027, 1, 20), policy14)
	paid := noonManaus(2027, 1, 31)
	_ = s.Activate(paid, paid, "plus", utils.PeriodMonthly, 6000) // fim em 28/02, âncora 31
	if err := s.Renew(noonManaus(2027, 2, 28)); err != nil {
		t.Fatal(err)
	}
	if !s.CurrentPeriodEnd.Equal(date(2027, 3, 31)) {
		t.Errorf("end = %s, want 31/03/2027", s.CurrentPeriodEnd)
	}
	s.Status = entities.StatusPastDue
	if err := s.Renew(noonManaus(2027, 4, 2)); err != nil || s.Status != entities.StatusActive {
		t.Errorf("Renew from past_due: err=%v status=%s", err, s.Status)
	}
}

func TestPastDueAndCancelForNonPayment(t *testing.T) {
	s := mustTrial(t, noonManaus(2027, 3, 1), policy14)
	if err := s.MarkPastDue(noonManaus(2027, 3, 2)); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Errorf("MarkPastDue from trialing err = %v", err)
	}
	paid := noonManaus(2027, 3, 2)
	_ = s.Activate(paid, paid, "plus", utils.PeriodMonthly, 6000)
	if err := s.CancelForNonPayment(noonManaus(2027, 4, 5)); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Errorf("CancelForNonPayment from active err = %v", err)
	}
	if err := s.MarkPastDue(noonManaus(2027, 4, 3)); err != nil || s.Status != entities.StatusPastDue {
		t.Fatalf("MarkPastDue: %v %s", err, s.Status)
	}
	if err := s.CancelForNonPayment(noonManaus(2027, 4, 6)); err != nil || s.Status != entities.StatusCanceled || s.CanceledAt == nil {
		t.Fatalf("CancelForNonPayment: %v %+v", err, s)
	}
}

func TestRequestCancelThenEndPeriod(t *testing.T) {
	s := mustTrial(t, noonManaus(2027, 3, 1), policy14)
	if err := s.RequestCancel(); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Errorf("RequestCancel from trialing err = %v", err)
	}
	paid := noonManaus(2027, 3, 2)
	_ = s.Activate(paid, paid, "plus", utils.PeriodMonthly, 6000) // fim em 02/04
	if err := s.RequestCancel(); err != nil || !s.CancelAtPeriodEnd {
		t.Fatalf("RequestCancel: %v", err)
	}
	if err := s.EndPeriod(noonManaus(2027, 4, 1)); !errors.Is(err, utils.ErrInvalidTransition) {
		t.Errorf("EndPeriod before end err = %v", err)
	}
	if err := s.EndPeriod(date(2027, 4, 2)); err != nil || s.Status != entities.StatusCanceled {
		t.Errorf("EndPeriod at end: %v %s", err, s.Status)
	}
}

func TestTransitionsBumpVersion(t *testing.T) {
	s := mustTrial(t, noonManaus(2027, 3, 1), policy14)
	steps := []func() error{
		func() error {
			return s.Activate(noonManaus(2027, 3, 2), noonManaus(2027, 3, 2), "plus", utils.PeriodMonthly, 6000)
		},
		func() error { return s.MarkPastDue(noonManaus(2027, 4, 3)) },
		func() error { return s.Renew(noonManaus(2027, 4, 4)) },
		func() error { return s.RequestCancel() },
		func() error { s.SetCustomPrice(4500, utils.PeriodYearly); return nil },
		func() error { s.SetPayMethod(entities.PayAutomatic); return nil },
	}
	for i, step := range steps {
		before := s.Version
		if err := step(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if s.Version != before+1 {
			t.Errorf("step %d: version %d → %d, want +1", i, before, s.Version)
		}
	}
	v := s.Version
	if err := s.ExpireTrial(noonManaus(2027, 6, 1)); !errors.Is(err, utils.ErrInvalidTransition) || s.Version != v {
		t.Errorf("invalid transition changed version: err=%v %d→%d", err, v, s.Version)
	}
	s.SetPayMethod(entities.PayAutomatic) // mesmo valor: nada muda
	if s.Version != v {
		t.Errorf("SetPayMethod with same value bumped version")
	}
}
