package unit

import (
	"errors"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func TestRecurrenceTransitions(t *testing.T) {
	at := noonManaus(2027, 3, 5)
	type step func(r *entities.Recurrence) (bool, error)
	authorize := func(r *entities.Recurrence) (bool, error) { return r.Authorize(at) }
	decline := func(r *entities.Recurrence) (bool, error) { return r.Decline(at) }
	revoke := func(r *entities.Recurrence) (bool, error) { return r.Revoke(at) }
	cancel := func(r *entities.Recurrence) (bool, error) { return r.Cancel(at) }

	cases := []struct {
		name string
		from entities.RecurrenceStatus
		do   step
		want entities.RecurrenceStatus
		err  bool
	}{
		{"authorize pending", entities.RecurrencePending, authorize, entities.RecurrenceAuthorized, false},
		{"decline pending", entities.RecurrencePending, decline, entities.RecurrenceDeclined, false},
		{"revoke authorized", entities.RecurrenceAuthorized, revoke, entities.RecurrenceRevoked, false},
		{"cancel pending", entities.RecurrencePending, cancel, entities.RecurrenceCanceled, false},
		{"cancel authorized", entities.RecurrenceAuthorized, cancel, entities.RecurrenceCanceled, false},
		{"revoke pending", entities.RecurrencePending, revoke, entities.RecurrencePending, true},
		{"authorize declined", entities.RecurrenceDeclined, authorize, entities.RecurrenceDeclined, true},
		{"decline authorized", entities.RecurrenceAuthorized, decline, entities.RecurrenceAuthorized, true},
		{"cancel revoked", entities.RecurrenceRevoked, cancel, entities.RecurrenceRevoked, true},
	}
	for _, c := range cases {
		r := entities.Recurrence{Status: c.from}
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
	r := entities.Recurrence{Status: entities.RecurrencePending}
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
	r := entities.Recurrence{Status: entities.RecurrencePending, ExpiresAt: noonManaus(2027, 3, 12)}
	if r.ExpireIfDue(noonManaus(2027, 3, 11)) || r.Status != entities.RecurrencePending {
		t.Error("expired before ExpiresAt")
	}
	if !r.ExpireIfDue(noonManaus(2027, 3, 12)) || r.Status != entities.RecurrenceDeclined {
		t.Errorf("not expired at ExpiresAt: %s", r.Status)
	}
	a := entities.Recurrence{Status: entities.RecurrenceAuthorized, ExpiresAt: noonManaus(2027, 3, 12)}
	if a.ExpireIfDue(noonManaus(2027, 4, 1)) {
		t.Error("an authorized recurrence never expires")
	}
}
