package simulated

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/bank"
)

// The simulated bank lives in the api's memory, but the worker and the scheduler are
// other processes. Handler exposes the bank.Provider operations as JSON, and Client is a
// bank.Provider that calls them: every process sees the same simulated bank, as they
// would all see the same real bank.

// errorCodes maps the port's errors to stable codes on the wire.
var errorCodes = map[string]error{
	"not_found":         bank.ErrNotFound,
	"not_authorized":    bank.ErrNotAuthorized,
	"outside_window":    bank.ErrOutsideWindow,
	"retry_not_allowed": bank.ErrRetryNotAllowed,
}

func codeOf(err error) string {
	for code, e := range errorCodes {
		if errors.Is(err, e) {
			return code
		}
	}
	return "error"
}

// Handler serves the bank's operations (mounted by the api under /dev/bank/api/).
func Handler(b *Bank) http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any, err error) {
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			status := http.StatusConflict
			if errors.Is(err, bank.ErrNotFound) {
				status = http.StatusNotFound
			}
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": codeOf(err), "message": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(v)
	}
	decode := func(r *http.Request, v any) error { return json.NewDecoder(r.Body).Decode(v) }

	mux.HandleFunc("POST /charges", func(w http.ResponseWriter, r *http.Request) {
		var req bank.ChargeRequest
		if err := decode(r, &req); err != nil {
			reply(w, nil, err)
			return
		}
		c, err := b.CreateCharge(r.Context(), req)
		reply(w, c, err)
	})
	mux.HandleFunc("GET /charges/{id}", func(w http.ResponseWriter, r *http.Request) {
		c, err := b.GetCharge(r.Context(), r.PathValue("id"))
		reply(w, c, err)
	})
	mux.HandleFunc("POST /charges/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]string{}, b.CancelCharge(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("POST /charges/{id}/retry", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]string{}, b.RetryCharge(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("POST /recurrences", func(w http.ResponseWriter, r *http.Request) {
		var req bank.RecurrenceRequest
		if err := decode(r, &req); err != nil {
			reply(w, nil, err)
			return
		}
		rec, err := b.CreateRecurrence(r.Context(), req)
		reply(w, rec, err)
	})
	mux.HandleFunc("GET /recurrences/{id}", func(w http.ResponseWriter, r *http.Request) {
		rec, err := b.GetRecurrence(r.Context(), r.PathValue("id"))
		reply(w, rec, err)
	})
	mux.HandleFunc("POST /recurrences/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]string{}, b.CancelRecurrence(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("POST /schedule", func(w http.ResponseWriter, r *http.Request) {
		var req bank.ScheduleRequest
		if err := decode(r, &req); err != nil {
			reply(w, nil, err)
			return
		}
		c, err := b.ScheduleCharge(r.Context(), req)
		reply(w, c, err)
	})
	return mux
}

// Client is a bank.Provider that talks to Handler over HTTP.
type Client struct {
	BaseURL string // e.g. http://api:8080/dev/bank/api
	HTTP    *http.Client
}

var _ bank.Provider = (*Client)(nil)

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("banco simulado: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var e struct{ Error, Message string }
		_ = json.NewDecoder(res.Body).Decode(&e)
		if known, ok := errorCodes[e.Error]; ok {
			return known
		}
		return fmt.Errorf("banco simulado: %d %s", res.StatusCode, e.Message)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (c *Client) CreateCharge(ctx context.Context, req bank.ChargeRequest) (bank.Charge, error) {
	var out bank.Charge
	return out, c.do(ctx, http.MethodPost, "/charges", req, &out)
}

func (c *Client) GetCharge(ctx context.Context, id string) (bank.Charge, error) {
	var out bank.Charge
	return out, c.do(ctx, http.MethodGet, "/charges/"+id, nil, &out)
}

func (c *Client) CancelCharge(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/charges/"+id+"/cancel", nil, nil)
}

func (c *Client) CreateRecurrence(ctx context.Context, req bank.RecurrenceRequest) (bank.Recurrence, error) {
	var out bank.Recurrence
	return out, c.do(ctx, http.MethodPost, "/recurrences", req, &out)
}

func (c *Client) GetRecurrence(ctx context.Context, id string) (bank.Recurrence, error) {
	var out bank.Recurrence
	return out, c.do(ctx, http.MethodGet, "/recurrences/"+id, nil, &out)
}

func (c *Client) CancelRecurrence(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/recurrences/"+id+"/cancel", nil, nil)
}

func (c *Client) ScheduleCharge(ctx context.Context, req bank.ScheduleRequest) (bank.Charge, error) {
	var out bank.Charge
	return out, c.do(ctx, http.MethodPost, "/schedule", req, &out)
}

func (c *Client) RetryCharge(ctx context.Context, chargeID string) error {
	return c.do(ctx, http.MethodPost, "/charges/"+chargeID+"/retry", nil, nil)
}
