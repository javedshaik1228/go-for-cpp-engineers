// Package httpapi is payd's merchant-facing REST API and its admin
// endpoints.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"example.com/payd/internal/merchant"
	"example.com/payd/internal/money"
	"example.com/payd/internal/obs"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/ratelimit"
)

// MaxBodyBytes caps request bodies.
const MaxBodyBytes = 64 << 10

var (
	errBadRequest = errors.New("bad request")
	errTooLarge   = errors.New("request body too large")
)

// Config is everything the API needs.
type Config struct {
	Payments  *payment.Service
	Merchants *merchant.Directory
	Limiter   *ratelimit.Limiter
	Metrics   *obs.Metrics
	Logger    *slog.Logger
}

// New returns the public API handler with its middleware.
func New(cfg Config) http.Handler {
	a := &api{svc: cfg.Payments, log: cfg.Logger}
	mux := http.NewServeMux() // our own mux: never http.DefaultServeMux
	mux.HandleFunc("POST /v1/payments", a.createPayment)
	mux.HandleFunc("GET /v1/payments/{id}", a.getPayment)
	mux.HandleFunc("POST /v1/payments/{id}/capture", a.capture)
	mux.HandleFunc("POST /v1/payments/{id}/void", a.void)
	mux.HandleFunc("POST /v1/payments/{id}/refunds", a.refund)
	mux.HandleFunc("GET /v1/balance", a.balance)
	mux.HandleFunc("POST /v1/payouts", a.createPayout)

	return Chain(mux,
		RequestID(),
		Observe(cfg.Metrics, cfg.Logger, mux),
		Recover(cfg.Logger),
		Authenticate(cfg.Merchants, cfg.Logger),
		RateLimit(cfg.Limiter),
	)
}

// Admin returns the admin handler: metrics, probes and pprof. Serve it on
// a loopback-only listener; pprof must never be reachable from outside.
func Admin(m *obs.Metrics, ready func() bool) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{}))
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "ok\n")
	})
	// Registered explicitly: importing net/http/pprof for its side effect
	// would put these on DefaultServeMux, which is easy to expose by mistake.
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}

type api struct {
	svc *payment.Service
	log *slog.Logger
}

// ---- wire types -------------------------------------------------------------

type createPaymentRequest struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Source   string `json:"source"`
	Capture  *bool  `json:"capture"` // optional; defaults to true
}

type amountRequest struct {
	Amount *int64 `json:"amount"` // optional for capture, required for refunds
}

type riskView struct {
	Score int `json:"score"`
}

type paymentView struct {
	ID             string    `json:"id"`
	Status         string    `json:"status"`
	Amount         int64     `json:"amount"`
	Currency       string    `json:"currency"`
	AmountCaptured int64     `json:"amount_captured"`
	AmountRefunded int64     `json:"amount_refunded"`
	Acquirer       string    `json:"acquirer,omitempty"`
	Risk           riskView  `json:"risk"`
	FailureReason  string    `json:"failure_reason,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type payoutRequest struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type payoutView struct {
	ID        string    `json:"id"`
	Amount    int64     `json:"amount"`
	Currency  string    `json:"currency"`
	CreatedAt time.Time `json:"created_at"`
}

type balanceView struct {
	Balances []amountView `json:"balances"`
}

type amountView struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

func viewOf(p *payment.Payment) paymentView {
	return paymentView{
		ID: p.ID, Status: p.Status.String(),
		Amount: p.Amount.Minor(), Currency: p.Amount.Currency().Code(),
		AmountCaptured: p.Captured.Minor(), AmountRefunded: p.Refunded.Minor(),
		Acquirer: p.Acquirer, Risk: riskView{Score: p.RiskScore}, FailureReason: p.FailureReason,
		CreatedAt: p.CreatedAt.UTC(), UpdatedAt: p.UpdatedAt.UTC(),
	}
}

// ---- handlers ---------------------------------------------------------------

func (a *api) createPayment(w http.ResponseWriter, r *http.Request) {
	m, _ := MerchantFrom(r.Context())
	var req createPaymentRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, a.log, err)
		return
	}
	amount, err := parseAmount(req.Amount, req.Currency)
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	if req.Source == "" {
		writeError(w, r, a.log, fmt.Errorf("%w: source is required", errBadRequest))
		return
	}
	capture := req.Capture == nil || *req.Capture
	p, err := a.svc.Create(r.Context(), payment.CreateRequest{
		MerchantID: string(m.ID), FeeBPS: m.FeeBPS, Amount: amount, Source: req.Source,
		Capture: capture, IdempotencyKey: r.Header.Get("Idempotency-Key"),
	})
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	w.Header().Set("Location", "/v1/payments/"+p.ID)
	writeJSON(w, http.StatusCreated, viewOf(p))
}

func (a *api) getPayment(w http.ResponseWriter, r *http.Request) {
	m, _ := MerchantFrom(r.Context())
	p, err := a.svc.Get(r.Context(), string(m.ID), r.PathValue("id"))
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOf(p))
}

func (a *api) capture(w http.ResponseWriter, r *http.Request) {
	m, _ := MerchantFrom(r.Context())
	var req amountRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, a.log, err)
		return
	}
	p, err := a.svc.Get(r.Context(), string(m.ID), r.PathValue("id"))
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	var amount money.Amount // zero: capture everything
	if req.Amount != nil {
		amount = money.New(*req.Amount, p.Amount.Currency())
	}
	p, err = a.svc.Capture(r.Context(), string(m.ID), p.ID, amount, m.FeeBPS, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOf(p))
}

func (a *api) void(w http.ResponseWriter, r *http.Request) {
	m, _ := MerchantFrom(r.Context())
	p, err := a.svc.Void(r.Context(), string(m.ID), r.PathValue("id"), r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOf(p))
}

func (a *api) refund(w http.ResponseWriter, r *http.Request) {
	m, _ := MerchantFrom(r.Context())
	var req amountRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, a.log, err)
		return
	}
	if req.Amount == nil {
		writeError(w, r, a.log, fmt.Errorf("%w: amount is required", errBadRequest))
		return
	}
	p, err := a.svc.Get(r.Context(), string(m.ID), r.PathValue("id"))
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	p, err = a.svc.Refund(r.Context(), string(m.ID), p.ID, money.New(*req.Amount, p.Amount.Currency()), r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, viewOf(p))
}

func (a *api) balance(w http.ResponseWriter, r *http.Request) {
	m, _ := MerchantFrom(r.Context())
	bs, err := a.svc.Balance(r.Context(), string(m.ID))
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	out := balanceView{Balances: []amountView{}}
	for _, b := range bs {
		out.Balances = append(out.Balances, amountView{Amount: b.Minor(), Currency: b.Currency().Code()})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *api) createPayout(w http.ResponseWriter, r *http.Request) {
	m, _ := MerchantFrom(r.Context())
	var req payoutRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, a.log, err)
		return
	}
	amount, err := parseAmount(req.Amount, req.Currency)
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	po, err := a.svc.Payout(r.Context(), string(m.ID), amount)
	if err != nil {
		writeError(w, r, a.log, err)
		return
	}
	writeJSON(w, http.StatusCreated, payoutView{
		ID: po.ID, Amount: po.Amount.Minor(), Currency: po.Amount.Currency().Code(), CreatedAt: po.CreatedAt.UTC(),
	})
}

// ---- JSON -------------------------------------------------------------------

// decodeJSON reads exactly one JSON object into v: unknown fields, trailing
// data and bodies over MaxBodyBytes are errors. An empty body is allowed
// (all fields optional), so POST /capture works without one.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return errTooLarge
		}
		return fmt.Errorf("%w: %v", errBadRequest, err) //nolint:errorlint // %v on purpose: decoder errors stay an implementation detail
	}
	if dec.More() {
		return fmt.Errorf("%w: unexpected data after the JSON object", errBadRequest)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: unexpected data after the JSON object", errBadRequest)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func parseAmount(minor int64, currency string) (money.Amount, error) {
	c, err := money.LookupCurrency(currency)
	if err != nil {
		return money.Amount{}, err
	}
	if minor <= 0 {
		return money.Amount{}, fmt.Errorf("%w: amount must be positive", errBadRequest)
	}
	return money.New(minor, c), nil
}
