package entities

import (
	"errors"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func TestRecurrenceTransitions(t *testing.T) {
	at := noonManaus(2027, 3, 5)
	type step func(r *Recurrence) (bool, error)
	authorize := func(r *Recurrence) (bool, error) { return r.Authorize(at) }
	decline := func(r *Recurrence) (bool, error) { return r.Decline(at) }
	revoke := func(r *Recurrence) (bool, error) { return r.Revoke(at) }
	cancel := func(r *Recurrence) (bool, error) { return r.Cancel(at) }

	cases := []struct {
		name string
		from RecurrenceStatus
		do   step
		want RecurrenceStatus
		err  bool
	}{
		{"authorize pending", RecurrencePending, authorize, RecurrenceAuthorized, false},
		{"decline pending", RecurrencePending, decline, RecurrenceDeclined, false},
		{"revoke authorized", RecurrenceAuthorized, revoke, RecurrenceRevoked, false},
		{"cancel pending", RecurrencePending, cancel, RecurrenceCanceled, false},
		{"cancel authorized", RecurrenceAuthorized, cancel, RecurrenceCanceled, false},
		{"revoke pending", RecurrencePending, revoke, RecurrencePending, true},
		{"authorize declined", RecurrenceDeclined, authorize, RecurrenceDeclined, true},
		{"decline authorized", RecurrenceAuthorized, decline, RecurrenceAuthorized, true},
		{"cancel revoked", RecurrenceRevoked, cancel, RecurrenceRevoked, true},
	}
	for _, c := range cases {
		r := Recurrence{Status: c.from}
		changed, err := c.do(&r)
		if c.err {
			if !errors.Is(err, utils.ErrInvalidTransition) || changed || r.Status != c.from {
				t.Errorf("%s: changed=%v err=%v status=%s", c.name, changed, err, r.Status)
			}
			continue
		}
		if err != nil || !changed || r.Status != c.want {
			t.Errorf("%s: changed=%v err=%v status=%s", c.name, changed, err, r.Status)
		}
		// A mesma transição de novo não faz nada.
		changed, err = c.do(&r)
		if err != nil || changed {
			t.Errorf("%s repeated: changed=%v err=%v", c.name, changed, err)
		}
	}
}

func TestRecurrenceAuthorizeSetsTimestamps(t *testing.T) {
	r := Recurrence{Status: RecurrencePending}
	at := noonManaus(2027, 3, 5)
	_, _ = r.Authorize(at)
	if r.AuthorizedAt == nil || !r.AuthorizedAt.Equal(at) {
		t.Errorf("AuthorizedAt = %v", r.AuthorizedAt)
	}
	_, _ = r.Revoke(at)
	if r.EndedAt == nil {
		t.Error("EndedAt not set on revoke")
	}
	if r.Live() {
		t.Error("revoked recurrence is not live")
	}
}

func TestRecurrenceExpireIfDue(t *testing.T) {
	r := Recurrence{Status: RecurrencePending, ExpiresAt: noonManaus(2027, 3, 12)}
	if r.ExpireIfDue(noonManaus(2027, 3, 11)) || r.Status != RecurrencePending {
		t.Error("expired before ExpiresAt")
	}
	if !r.ExpireIfDue(noonManaus(2027, 3, 12)) || r.Status != RecurrenceDeclined {
		t.Errorf("not expired at ExpiresAt: %s", r.Status)
	}
	a := Recurrence{Status: RecurrenceAuthorized, ExpiresAt: noonManaus(2027, 3, 12)}
	if a.ExpireIfDue(noonManaus(2027, 4, 1)) {
		t.Error("an authorized recurrence never expires")
	}
}
