package utils

import (
	"time"
	_ "time/tzdata" // embeds the time zone database: no dependency on the host's
)

// Manaus is the time zone of every due date.
var Manaus = mustLoad("America/Manaus")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// Pix Automático rules from the Banco Central regulation, as known when this was
// written. To confirm against the guide and the Inter documentation in phase 3:
// https://www.bcb.gov.br/content/estabilidadefinanceira/pix/automatico/guia_pix_automatico.pdf
const (
	AutoLeadMinDays     = 2  // a charge must reach the bank at least 2 days before the due date
	AutoLeadMaxDays     = 10 // and at most 10 days before
	AutoMaxRetries      = 3  // new attempts after a failed debit
	AutoRetryWindowDays = 7  // all of them within 7 days after the due date
)

// Choices of the spec (not regulation).
const (
	AutoAuthorizationValidDays    = 7 // validity of the authorization QR in the simulated bank
	AutoAuthorizeOnlyMinTrialDays = 3 // with fewer trial days left, the QR pays the first period too
)
