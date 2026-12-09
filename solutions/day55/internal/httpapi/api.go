// Package httpapi is payd's merchant-facing REST API and its admin
// endpoints.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/pprof"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"example.com/payd/internal/idempotency"
	"example.com/payd/internal/merchant"
	"example.com/payd/internal/money"
	"example.com/payd/internal/obs"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/shed"
)

// MaxBodyBytes caps request bodies.
const MaxBodyBytes = 64 << 10

var (
	errBadRequest = errors.New("bad request")
	errTooLarge   = errors.New("request body too large")
)

// RateLimiter decides whether key may make a request now, and if not, when.
type RateLimiter interface {
	Allow(key string) (bool, time.Duration)
}

// Config is everything the API needs.
type Config struct {
	Payments    *payment.Service
	Merchants   *merchant.Directory
	Limiter     RateLimiter // *ratelimit.Limiter, or *ratelimit.Distributed across replicas
	Shed        *shed.Limiter
	Idempotency idempotency.Store
	Metrics     *obs.Metrics
	Logger      *slog.Logger
}

// New returns the public API handler with its middleware.
func New(cfg Config) http.Handler {
	idem := cfg.Idempotency
	if idem == nil {
		idem = idempotency.NewMemStore()
	}
	a := &api{svc: cfg.Payments, idem: idem, log: cfg.Logger}
	mux := http.NewServeMux() // our own mux: never http.DefaultServeMux
	mux.HandleFunc("POST /v1/payments", a.idempotent(a.createPayment))
	mux.HandleFunc("GET /v1/payments/{id}", a.getPayment)
	mux.HandleFunc("POST /v1/payments/{id}/capture", a.idempotent(a.capture))
	mux.HandleFunc("POST /v1/payments/{id}/void", a.idempotent(a.void))
	mux.HandleFunc("POST /v1/payments/{id}/refunds", a.idempotent(a.refund))
	mux.HandleFunc("GET /v1/balance", a.balance)
	mux.HandleFunc("POST /v1/payouts", a.idempotent(a.createPayout))

	return Chain(mux,
		RequestID(),
		Observe(cfg.Metrics, cfg.Logger, mux),
		Recover(cfg.Logger),
		Shed(cfg.Shed),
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
	svc  *payment.Service
	idem idempotency.Store
	log  *slog.Logger
}

type idemRecordKey struct{}

func idemRecordFrom(ctx context.Context) (idempotency.Record, bool) {
	rec, ok := ctx.Value(idemRecordKey{}).(idempotency.Record)
	return rec, ok
}

// idempotent requires Idempotency-Key on write endpoints, detects body
// mismatches (422) and concurrent duplicates (409), replays completed
// responses, and persists recovery points so retries after a timeout or crash
// resume instead of charging twice.
func (a *api) idempotent(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m, _ := MerchantFrom(r.Context())
		key := r.Header.Get("Idempotency-Key")
		if key == "" || len(key) > idempotency.MaxKeyBytes {
			writeError(w, r, a.log, fmt.Errorf("%w: Idempotency-Key header is required (1..%d bytes)", errBadRequest, idempotency.MaxKeyBytes))
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				writeError(w, r, a.log, errTooLarge)
				return
			}
			writeError(w, r, a.log, fmt.Errorf("%w: %v", errBadRequest, err)) //nolint:errorlint // %v on purpose: keep read errors internal
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))

		fp := idempotency.Fingerprint(r.Method, r.URL.Path, raw)
		rec, replayed, err := a.idem.Acquire(r.Context(), string(m.ID), key, fp)
		if err != nil {
			writeError(w, r, a.log, err)
			return
		}
		if replayed {
			writeReplayed(w, rec.Response)
			return
		}

		done := false
		defer func() {
			if !done {
				_ = a.idem.Release(context.WithoutCancel(r.Context()), string(m.ID), key)
			}
		}()

		ctx := context.WithValue(r.Context(), idemRecordKey{}, rec)
		ctx = payment.WithRecovery(ctx, func(ctx context.Context, point, paymentID, acquirer string) {
			_ = a.idem.Checkpoint(context.WithoutCancel(ctx), string(m.ID), key, idempotency.Point(point), paymentID, acquirer)
		})

		cw := &captureWriter{header: make(http.Header)}
		next(cw, r.WithContext(ctx))
		if cw.status == 0 {
			cw.status = http.StatusOK
		}
		if cw.status < http.StatusInternalServerError {
			if err := a.idem.Complete(context.WithoutCancel(r.Context()), string(m.ID), key, idempotency.Response{
				Status:   cw.status,
				Location: cw.header.Get("Location"),
				Body:     cw.body.Bytes(),
			}); err != nil {
				writeError(w, r, a.log, err)
				return
			}
			done = true
		}

		maps.Copy(w.Header(), cw.header)
		w.WriteHeader(cw.status)
		_, _ = w.Write(cw.body.Bytes())
	}
}

func writeReplayed(w http.ResponseWriter, resp *idempotency.Response) {
	if resp.Location != "" {
		w.Header().Set("Location", resp.Location)
	}
	if resp.Status >= http.StatusBadRequest {
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(resp.Status)
	_, _ = w.Write(resp.Body)
}

type captureWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *captureWriter) Header() http.Header { return c.header }
func (c *captureWriter) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
}
func (c *captureWriter) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	return c.body.Write(b)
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
	rec, _ := idemRecordFrom(r.Context())
	p, err := a.svc.Create(r.Context(), payment.CreateRequest{
		MerchantID: string(m.ID), FeeBPS: m.FeeBPS, Amount: amount, Source: req.Source,
		Capture: capture, IdempotencyKey: r.Header.Get("Idempotency-Key"),
		PaymentID: rec.PaymentID, Acquirer: rec.Acquirer,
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
	ctx := r.Context()
	if rec, ok := idemRecordFrom(ctx); ok && rec.PaymentID != "" {
		ctx = payment.WithPayoutID(ctx, rec.PaymentID)
	}
	po, err := a.svc.Payout(ctx, string(m.ID), amount)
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
