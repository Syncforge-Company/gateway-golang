package subscription

import (
	"net/http"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/event"
	"github.com/Syncforge-Company/gateway-golang/internal/server"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Controller answers the applications' routes about a customer. Every route is
// authenticated by HMAC (server.Authenticate); the Pix Automático requests go to the
// autopay module.
type Controller struct {
	Service *Service
	Server  *server.Server
}

// RegisterRoutes adds /v1/customers/{ref}/...
func (ctl *Controller) RegisterRoutes(mux *http.ServeMux) {
	ctl.Server.Authed(mux, "POST /v1/customers/{ref}/trial", ctl.trial)
	ctl.Server.Authed(mux, "POST /v1/customers/{ref}/subscribe", ctl.subscribe)
	ctl.Server.Authed(mux, "PUT /v1/customers/{ref}/pay-method", ctl.payMethod)
	ctl.Server.Authed(mux, "POST /v1/customers/{ref}/cancel", ctl.cancel)
	ctl.Server.Authed(mux, "GET /v1/customers/{ref}/subscription", ctl.subscription)
	ctl.Server.Authed(mux, "PUT /v1/customers/{ref}/price", ctl.price)
	ctl.Server.Authed(mux, "POST /v1/customers/{ref}/migrate", ctl.migrate)
}

func (ctl *Controller) trial(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Customer customerIn `json:"customer"`
		Plan     string     `json:"plan"`
	}
	if ctl.Server.Invalid(w, r, server.Decode(r, &in)) {
		return
	}
	c, err := in.Customer.customer(r.PathValue("ref"))
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	plan, err := utils.ParsePlanCode(in.Plan)
	if ctl.Server.Invalid(w, r, server.WrapBad(err)) {
		return
	}
	sub, err := ctl.Service.StartTrial(r.Context(), server.ApplicationFrom(r.Context()), StartTrialInput{Customer: c, Plan: plan})
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	server.WriteJSON(w, http.StatusCreated, map[string]any{"subscription": event.SnapshotOf(sub, nil)})
}

func (ctl *Controller) subscribe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Customer   customerIn `json:"customer"`
		Plan       string     `json:"plan"`
		Period     string     `json:"period"`
		PriceCents int64      `json:"price_cents"`
		PayMethod  string     `json:"pay_method"`
		Method     string     `json:"method"`
	}
	if ctl.Server.Invalid(w, r, server.Decode(r, &in)) {
		return
	}
	c, err := in.Customer.customer(r.PathValue("ref"))
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	plan, period, err := planPeriod(in.Plan, in.Period)
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	if in.PriceCents <= 0 {
		ctl.Server.Invalid(w, r, server.BadRequest("price_cents deve ser maior que zero"))
		return
	}
	if in.PayMethod == "" {
		in.PayMethod = string(entities.PayInvoice)
	}
	payMethod, err := entities.ParsePayMethod(in.PayMethod)
	if ctl.Server.Invalid(w, r, server.WrapBad(err)) {
		return
	}
	a := server.ApplicationFrom(r.Context())
	input := SubscribeInput{Customer: c, Plan: plan, Period: period, Price: utils.Cents(in.PriceCents)}

	if payMethod == entities.PayAutomatic {
		auth, err := ctl.Service.Autopay.SubscribeAutomatic(r.Context(), a, autopay.SubscribeInput{
			Customer: input.Customer, Plan: input.Plan, Period: input.Period, Price: input.Price,
		})
		if ctl.Server.Invalid(w, r, err) {
			return
		}
		server.WriteJSON(w, http.StatusCreated, map[string]any{"authorization": authorizationOf(auth)})
		return
	}
	if in.Method == "" {
		in.Method = string(entities.MethodPix)
	}
	input.Method, err = entities.ParseInvoiceMethod(in.Method)
	if ctl.Server.Invalid(w, r, server.WrapBad(err)) {
		return
	}
	inv, _, err := ctl.Service.Subscribe(r.Context(), a, input)
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	server.WriteJSON(w, http.StatusCreated, map[string]any{"invoice": event.InvoiceSnapshotOf(inv)})
}

func (ctl *Controller) payMethod(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PayMethod string `json:"pay_method"`
	}
	if ctl.Server.Invalid(w, r, server.Decode(r, &in)) {
		return
	}
	m, err := entities.ParsePayMethod(in.PayMethod)
	if ctl.Server.Invalid(w, r, server.WrapBad(err)) {
		return
	}
	auth, err := ctl.Service.Autopay.ChangePayMethod(r.Context(), server.ApplicationFrom(r.Context()), r.PathValue("ref"), m)
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	if auth == nil {
		server.WriteJSON(w, http.StatusOK, map[string]any{})
		return
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"authorization": authorizationOf(*auth)})
}

func (ctl *Controller) view(w http.ResponseWriter, r *http.Request, status int, extra map[string]any) {
	v, err := ctl.Service.GetSubscription(r.Context(), server.ApplicationFrom(r.Context()), r.PathValue("ref"))
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	invoices := make([]*event.InvoiceSnapshot, 0, len(v.Invoices))
	for _, inv := range v.Invoices {
		invoices = append(invoices, event.InvoiceSnapshotOf(inv))
	}
	out := map[string]any{"customer_ref": v.Subscription.Customer.Ref, "subscription": event.SnapshotOf(v.Subscription, v.Autopay), "invoices": invoices}
	for k, val := range extra {
		out[k] = val
	}
	server.WriteJSON(w, status, out)
}

func (ctl *Controller) subscription(w http.ResponseWriter, r *http.Request) {
	ctl.view(w, r, http.StatusOK, nil)
}

func (ctl *Controller) cancel(w http.ResponseWriter, r *http.Request) {
	if ctl.Server.Invalid(w, r, ctl.Service.RequestCancel(r.Context(), server.ApplicationFrom(r.Context()), r.PathValue("ref"))) {
		return
	}
	ctl.view(w, r, http.StatusOK, nil)
}

func (ctl *Controller) price(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PriceCents int64  `json:"price_cents"`
		Period     string `json:"period"`
	}
	if ctl.Server.Invalid(w, r, server.Decode(r, &in)) {
		return
	}
	period, err := utils.ParsePeriod(in.Period)
	if ctl.Server.Invalid(w, r, server.WrapBad(err)) {
		return
	}
	if in.PriceCents <= 0 {
		ctl.Server.Invalid(w, r, server.BadRequest("price_cents deve ser maior que zero"))
		return
	}
	auth, err := ctl.Service.SetCustomPrice(r.Context(), server.ApplicationFrom(r.Context()), r.PathValue("ref"), utils.Cents(in.PriceCents), period)
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	var extra map[string]any
	if auth != nil {
		extra = map[string]any{"authorization": authorizationOf(*auth)}
	}
	ctl.view(w, r, http.StatusOK, extra)
}

func (ctl *Controller) migrate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Customer    customerIn `json:"customer"`
		Plan        string     `json:"plan"`
		Period      string     `json:"period"`
		PriceCents  int64      `json:"price_cents"`
		Custom      bool       `json:"custom"`
		NextDueDate string     `json:"next_due_date"` // YYYY-MM-DD
	}
	if ctl.Server.Invalid(w, r, server.Decode(r, &in)) {
		return
	}
	c, err := in.Customer.customer(r.PathValue("ref"))
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	plan, period, err := planPeriod(in.Plan, in.Period)
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	next, err := time.ParseInLocation("2006-01-02", in.NextDueDate, utils.Manaus)
	if err != nil || in.PriceCents <= 0 {
		ctl.Server.Invalid(w, r, server.BadRequest("next_due_date (AAAA-MM-DD) e price_cents são obrigatórios"))
		return
	}
	err = ctl.Service.Migrate(r.Context(), server.ApplicationFrom(r.Context()), MigrateInput{
		Customer: c, Plan: plan, Period: period, Price: utils.Cents(in.PriceCents), Custom: in.Custom, NextDueDate: next,
	})
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	ctl.view(w, r, http.StatusCreated, nil)
}
