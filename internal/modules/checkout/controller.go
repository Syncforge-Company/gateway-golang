package checkout

import (
	"net/http"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/server"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

// Controller atende as rotas do checkout: a da aplicação, assinada com HMAC, e as
// públicas, que a tela de checkout chama do navegador (com CORS só para o endereço da
// tela).
type Controller struct {
	Service *Service
	Server  *server.Server
}

// RegisterRoutes adiciona POST /v1/checkout/sessions e as rotas /checkout/sessions/{id}.
func (ctl *Controller) RegisterRoutes(mux *http.ServeMux) {
	ctl.Server.Authed(mux, "POST /v1/checkout/sessions", ctl.create)
	mux.Handle("GET /checkout/sessions/{id}", ctl.cors(ctl.get))
	mux.Handle("POST /checkout/sessions/{id}/pay", ctl.cors(ctl.pay))
	mux.Handle("OPTIONS /checkout/sessions/{id}", ctl.cors(nil))
	mux.Handle("OPTIONS /checkout/sessions/{id}/pay", ctl.cors(nil))
}

// cors libera o navegador que vem do endereço da tela. O preflight (OPTIONS) responde
// 204 sem chamar nada.
func (ctl *Controller) cors(h http.HandlerFunc) http.Handler {
	allowed := originOf(ctl.Service.BaseURL)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Origin")
		if origin := r.Header.Get("Origin"); origin != "" && origin == allowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions || h == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h(w, r)
	})
}

func (ctl *Controller) create(w http.ResponseWriter, r *http.Request) {
	var in createIn
	if ctl.Server.Invalid(w, r, server.Decode(r, &in)) {
		return
	}
	c, err := entities.NewCustomer(in.Customer.Ref, in.Customer.Name, in.Customer.Document, in.Customer.Email)
	if err == nil {
		c, err = c.WithAddress(in.Customer.Address)
	}
	if ctl.Server.Invalid(w, r, server.WrapBad(err)) {
		return
	}
	plan, err := utils.ParsePlanCode(in.Plan)
	if ctl.Server.Invalid(w, r, server.WrapBad(err)) {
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
	methods, err := parseMethods(in.Methods)
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	sess, err := ctl.Service.Create(r.Context(), server.ApplicationFrom(r.Context()), CreateInput{
		Customer: c, Plan: plan, Period: period, Price: utils.Cents(in.PriceCents), Methods: methods,
		SuccessURL: in.SuccessURL, CancelURL: in.CancelURL,
	})
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	server.WriteJSON(w, http.StatusCreated, createOut{ID: sess.ID, URL: ctl.Service.URL(sess.ID), ExpiresAt: sess.ExpiresAt})
}

func (ctl *Controller) get(w http.ResponseWriter, r *http.Request) {
	v, err := ctl.Service.Get(r.Context(), r.PathValue("id"))
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	server.WriteJSON(w, http.StatusOK, sessionOf(v))
}

func (ctl *Controller) pay(w http.ResponseWriter, r *http.Request) {
	var in payIn
	r.Body = http.MaxBytesReader(w, r.Body, server.MaxBody)
	if ctl.Server.Invalid(w, r, server.Decode(r, &in)) {
		return
	}
	methods, err := parseMethods([]string{in.Method})
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	v, err := ctl.Service.Pay(r.Context(), r.PathValue("id"), methods[0])
	if ctl.Server.Invalid(w, r, err) {
		return
	}
	server.WriteJSON(w, http.StatusOK, sessionOf(v))
}

// parseMethods aceita "pix", "boleto" e "automatic".
func parseMethods(raw []string) ([]entities.Method, error) {
	var out []entities.Method
	for _, m := range raw {
		if m != string(entities.MethodPix) && m != string(entities.MethodBoleto) && m != string(entities.MethodAutomatic) {
			return nil, server.BadRequest("forma de pagamento inválida: use pix, boleto ou automatic")
		}
		out = append(out, entities.Method(m))
	}
	return out, nil
}
