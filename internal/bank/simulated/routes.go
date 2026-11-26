package simulated

import (
	"errors"
	"net/http"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/clock"
	"github.com/Syncforge-Company/gateway-golang/internal/server"
)

// RegisterDevRoutes adds the /dev/bank routes, which play the customer and the bank
// with the simulated bank. The simulated bank's notices reach the same queue a real
// webhook would.
func RegisterDevRoutes(mux *http.ServeMux, sim *Bank, clk clock.Clock) {
	// The simulated bank itself, for the worker and the scheduler (other processes).
	mux.Handle("/dev/bank/api/", http.StripPrefix("/dev/bank/api", Handler(sim)))
	mux.HandleFunc("POST /dev/bank/charges/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var err error
		switch r.PathValue("action") {
		case "pay":
			err = sim.Pay(id, clk.Now())
		case "fail":
			err = sim.FailInsufficientFunds(id)
		case "cancel-by-payer":
			err = sim.CancelByPayer(id)
		default:
			server.WriteError(w, http.StatusNotFound, "not_found", "Ação desconhecida.")
			return
		}
		devAnswer(w, err)
	})
	mux.HandleFunc("POST /dev/bank/recurrences/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var err error
		switch r.PathValue("action") {
		case "authorize":
			err = sim.Authorize(id)
		case "decline":
			err = sim.Decline(id)
		case "revoke":
			err = sim.Revoke(id)
		default:
			server.WriteError(w, http.StatusNotFound, "not_found", "Ação desconhecida.")
			return
		}
		devAnswer(w, err)
	})
}

func devAnswer(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		server.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	case errors.Is(err, bank.ErrNotFound):
		server.WriteError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		server.WriteError(w, http.StatusConflict, "invalid_state", err.Error())
	}
}
