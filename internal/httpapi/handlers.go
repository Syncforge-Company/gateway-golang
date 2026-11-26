package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Syncforge-Company/gateway-golang/internal/app"
	"github.com/Syncforge-Company/gateway-golang/internal/bank"
	"github.com/Syncforge-Company/gateway-golang/internal/bank/simulated"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/messaging/outbox"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// badRequest is a validation problem, answered with 400 and its message.
type badRequest string

func (b badRequest) Error() string { return string(b) }

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return badRequest("corpo JSON inválido")
	}
	return nil
}

func (s *Server) invalid(w http.ResponseWriter, r *http.Request, err error) bool {
	var br badRequest
	if errors.As(err, &br) {
		writeError(w, http.StatusBadRequest, "invalid_request", br.Error())
		return true
	}
	if err != nil {
		s.fail(w, r, err)
		return true
	}
	return false
}

type customerIn struct {
	Name     string `json:"name"`
	Document string `json:"document"`
	Email    string `json:"email"`
}

func (c customerIn) customer(ref string) (entities.Customer, error) {
	if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Document) == "" {
		return entities.Customer{}, badRequest("customer precisa de name, document e email")
	}
	// The e-mail goes into the e-mail headers: only one plain address, nothing around it
	// (no line breaks, display name or list).
	if addr, err := mail.ParseAddress(c.Email); err != nil || addr.Address != c.Email || addr.Name != "" {
		return entities.Customer{}, badRequest("customer.email precisa ser um endereço de e-mail simples")
	}
	return entities.Customer{Ref: ref, Name: c.Name, Document: c.Document, Email: c.Email}, nil
}

func planPeriod(plan, period string) (utils.PlanCode, utils.Period, error) {
	p, err := utils.ParsePlanCode(plan)
	if err != nil {
		return "", "", badRequest(err.Error())
	}
	per, err := utils.ParsePeriod(period)
	if err != nil {
		return "", "", badRequest(err.Error())
	}
	return p, per, nil
}

type authorizationOut struct {
	QR           string               `json:"qr"`
	ExpiresAt    time.Time            `json:"expires_at"`
	FirstDueDate time.Time            `json:"first_due_date"`
	PayFirstNow  bool                 `json:"pay_first_now"`
	FirstInvoice *app.InvoiceSnapshot `json:"first_invoice"`
}

func authorizationOf(a app.AutopayAuthorization) authorizationOut {
	out := authorizationOut{QR: a.QR, ExpiresAt: a.ExpiresAt, FirstDueDate: a.Recurrence.FirstDueDate, PayFirstNow: a.Recurrence.PayFirstNow}
	if a.FirstInvoice != nil {
		out.FirstInvoice = app.InvoiceSnapshotOf(*a.FirstInvoice)
	}
	return out
}

func (s *Server) trial(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Customer customerIn `json:"customer"`
		Plan     string     `json:"plan"`
	}
	if s.invalid(w, r, decode(r, &in)) {
		return
	}
	c, err := in.Customer.customer(r.PathValue("ref"))
	if s.invalid(w, r, err) {
		return
	}
	plan, err := utils.ParsePlanCode(in.Plan)
	if s.invalid(w, r, wrapBad(err)) {
		return
	}
	sub, err := s.Service.StartTrial(r.Context(), ApplicationFrom(r.Context()), app.StartTrialInput{Customer: c, Plan: plan})
	if s.invalid(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"subscription": app.SnapshotOf(sub, nil)})
}

func wrapBad(err error) error {
	if err == nil {
		return nil
	}
	return badRequest(err.Error())
}

func (s *Server) subscribe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Customer   customerIn `json:"customer"`
		Plan       string     `json:"plan"`
		Period     string     `json:"period"`
		PriceCents int64      `json:"price_cents"`
		PayMethod  string     `json:"pay_method"`
		Method     string     `json:"method"`
	}
	if s.invalid(w, r, decode(r, &in)) {
		return
	}
	c, err := in.Customer.customer(r.PathValue("ref"))
	if s.invalid(w, r, err) {
		return
	}
	plan, period, err := planPeriod(in.Plan, in.Period)
	if s.invalid(w, r, err) {
		return
	}
	if in.PriceCents <= 0 {
		s.invalid(w, r, badRequest("price_cents deve ser maior que zero"))
		return
	}
	if in.PayMethod == "" {
		in.PayMethod = string(entities.PayInvoice)
	}
	payMethod, err := entities.ParsePayMethod(in.PayMethod)
	if s.invalid(w, r, wrapBad(err)) {
		return
	}
	a := ApplicationFrom(r.Context())
	input := app.SubscribeInput{Customer: c, Plan: plan, Period: period, Price: utils.Cents(in.PriceCents)}

	if payMethod == entities.PayAutomatic {
		auth, err := s.Service.SubscribeAutomatic(r.Context(), a, input)
		if s.invalid(w, r, err) {
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"authorization": authorizationOf(auth)})
		return
	}
	if in.Method == "" {
		in.Method = string(entities.MethodPix)
	}
	input.Method, err = entities.ParseInvoiceMethod(in.Method)
	if s.invalid(w, r, wrapBad(err)) {
		return
	}
	inv, _, err := s.Service.Subscribe(r.Context(), a, input)
	if s.invalid(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"invoice": app.InvoiceSnapshotOf(inv)})
}

func (s *Server) payMethod(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PayMethod string `json:"pay_method"`
	}
	if s.invalid(w, r, decode(r, &in)) {
		return
	}
	m, err := entities.ParsePayMethod(in.PayMethod)
	if s.invalid(w, r, wrapBad(err)) {
		return
	}
	auth, err := s.Service.ChangePayMethod(r.Context(), ApplicationFrom(r.Context()), r.PathValue("ref"), m)
	if s.invalid(w, r, err) {
		return
	}
	if auth == nil {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"authorization": authorizationOf(*auth)})
}

func (s *Server) view(w http.ResponseWriter, r *http.Request, status int, extra map[string]any) {
	v, err := s.Service.GetSubscription(r.Context(), ApplicationFrom(r.Context()), r.PathValue("ref"))
	if s.invalid(w, r, err) {
		return
	}
	invoices := make([]*app.InvoiceSnapshot, 0, len(v.Invoices))
	for _, inv := range v.Invoices {
		invoices = append(invoices, app.InvoiceSnapshotOf(inv))
	}
	out := map[string]any{"customer_ref": v.Subscription.Customer.Ref, "subscription": app.SnapshotOf(v.Subscription, v.Autopay), "invoices": invoices}
	for k, val := range extra {
		out[k] = val
	}
	writeJSON(w, status, out)
}

func (s *Server) subscription(w http.ResponseWriter, r *http.Request) {
	s.view(w, r, http.StatusOK, nil)
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	if s.invalid(w, r, s.Service.RequestCancel(r.Context(), ApplicationFrom(r.Context()), r.PathValue("ref"))) {
		return
	}
	s.view(w, r, http.StatusOK, nil)
}

func (s *Server) price(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PriceCents int64  `json:"price_cents"`
		Period     string `json:"period"`
	}
	if s.invalid(w, r, decode(r, &in)) {
		return
	}
	period, err := utils.ParsePeriod(in.Period)
	if s.invalid(w, r, wrapBad(err)) {
		return
	}
	if in.PriceCents <= 0 {
		s.invalid(w, r, badRequest("price_cents deve ser maior que zero"))
		return
	}
	auth, err := s.Service.SetCustomPrice(r.Context(), ApplicationFrom(r.Context()), r.PathValue("ref"), utils.Cents(in.PriceCents), period)
	if s.invalid(w, r, err) {
		return
	}
	var extra map[string]any
	if auth != nil {
		extra = map[string]any{"authorization": authorizationOf(*auth)}
	}
	s.view(w, r, http.StatusOK, extra)
}

func (s *Server) migrate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Customer    customerIn `json:"customer"`
		Plan        string     `json:"plan"`
		Period      string     `json:"period"`
		PriceCents  int64      `json:"price_cents"`
		Custom      bool       `json:"custom"`
		NextDueDate string     `json:"next_due_date"` // YYYY-MM-DD
	}
	if s.invalid(w, r, decode(r, &in)) {
		return
	}
	c, err := in.Customer.customer(r.PathValue("ref"))
	if s.invalid(w, r, err) {
		return
	}
	plan, period, err := planPeriod(in.Plan, in.Period)
	if s.invalid(w, r, err) {
		return
	}
	next, err := time.ParseInLocation("2006-01-02", in.NextDueDate, utils.Manaus)
	if err != nil || in.PriceCents <= 0 {
		s.invalid(w, r, badRequest("next_due_date (AAAA-MM-DD) e price_cents são obrigatórios"))
		return
	}
	err = s.Service.Migrate(r.Context(), ApplicationFrom(r.Context()), app.MigrateInput{
		Customer: c, Plan: plan, Period: period, Price: utils.Cents(in.PriceCents), Custom: in.Custom, NextDueDate: next,
	})
	if s.invalid(w, r, err) {
		return
	}
	s.view(w, r, http.StatusCreated, nil)
}

// bankWebhook only enqueues a check: the body is never trusted to mark anything paid.
func (s *Server) bankWebhook(w http.ResponseWriter, r *http.Request) {
	given := r.Header.Get("X-Webhook-Secret")
	if s.WebhookSecret == "" || subtle.ConstantTimeCompare([]byte(given), []byte(s.WebhookSecret)) != 1 {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Não autorizado.")
		return
	}
	var in struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if s.invalid(w, r, decode(r, &in)) {
		return
	}
	if err := s.enqueueVerify(r, in.Kind, in.ID); s.invalid(w, r, err) {
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
}

func (s *Server) enqueueVerify(r *http.Request, kind, id string) error {
	if id == "" {
		return badRequest("id obrigatório")
	}
	var key string
	var payload map[string]string
	switch kind {
	case "charge":
		key, payload = "charge.verify", map[string]string{"charge_id": id}
	case "recurrence":
		key, payload = "recurrence.verify", map[string]string{"recurrence_id": id}
	default:
		return badRequest(fmt.Sprintf("kind inválido: %q (use charge ou recurrence)", kind))
	}
	return database.WithTx(r.Context(), s.Pool, func(tx pgx.Tx) error {
		_, err := outbox.Add(r.Context(), tx, key, payload)
		return err
	})
}

// devRoutes play the customer and the bank with the simulated bank. The simulated
// bank's notices reach the same queue a real webhook would.
func (s *Server) devRoutes(mux *http.ServeMux) {
	// The simulated bank itself, for the worker and the scheduler (other processes).
	mux.Handle("/dev/bank/api/", http.StripPrefix("/dev/bank/api", simulated.Handler(s.Sim)))
	mux.HandleFunc("POST /dev/bank/charges/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var err error
		switch r.PathValue("action") {
		case "pay":
			err = s.Sim.Pay(id, s.Clock.Now())
		case "fail":
			err = s.Sim.FailInsufficientFunds(id)
		case "cancel-by-payer":
			err = s.Sim.CancelByPayer(id)
		default:
			writeError(w, http.StatusNotFound, "not_found", "Ação desconhecida.")
			return
		}
		devAnswer(w, err)
	})
	mux.HandleFunc("POST /dev/bank/recurrences/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var err error
		switch r.PathValue("action") {
		case "authorize":
			err = s.Sim.Authorize(id)
		case "decline":
			err = s.Sim.Decline(id)
		case "revoke":
			err = s.Sim.Revoke(id)
		default:
			writeError(w, http.StatusNotFound, "not_found", "Ação desconhecida.")
			return
		}
		devAnswer(w, err)
	})
}

func devAnswer(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	case errors.Is(err, bank.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	default:
		writeError(w, http.StatusConflict, "invalid_state", err.Error())
	}
}
