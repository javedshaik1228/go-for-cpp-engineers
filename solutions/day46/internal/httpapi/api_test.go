package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/payd/internal/httpapi"
	"example.com/payd/internal/idempotency"
	"example.com/payd/internal/ledger"
	"example.com/payd/internal/merchant"
	"example.com/payd/internal/obs"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/ratelimit"
	"example.com/payd/internal/risk"
	"example.com/payd/internal/sim"
)

const (
	key42 = "payd_sk_test_m42_0123456789abcdef"
	key77 = "payd_sk_test_m77_0123456789abcdef"
)

type env struct {
	h       http.Handler
	bank    *sim.Acquirer
	metrics *obs.Metrics
	idem    idempotency.Store
	seq     atomic.Int64
}

func newEnv(t *testing.T, limiter *ratelimit.Limiter) *env {
	t.Helper()
	bank := sim.NewAcquirer("a1")
	dir := merchant.NewDirectory(merchant.NewMemSource(
		merchant.Merchant{ID: "m42", Name: "Shop 42", APIKeyHash: merchant.HashKey(key42), FeeBPS: 300},
		merchant.Merchant{ID: "m77", Name: "Shop 77", APIKeyHash: merchant.HashKey(key77), FeeBPS: 250},
	), 100, time.Minute)
	if limiter == nil {
		limiter = ratelimit.New(1000, 1000)
	}
	m := obs.NewMetrics()
	idem := idempotency.NewMemStore()
	svc := &payment.Service{
		Risk:     &risk.Engine{Checkers: []risk.Checker{sim.Rules("rules", 0)}, DeclineAt: 80, Timeout: time.Second},
		Acquirer: bank,
		Ledger:   ledger.NewMemStore(),
		Payments: payment.NewMemRepository(),
	}
	h := httpapi.New(httpapi.Config{
		Payments: svc, Merchants: dir, Limiter: limiter, Idempotency: idem, Metrics: m,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return &env{h: h, bank: bank, metrics: m, idem: idem}
}

type response struct {
	code   int
	header http.Header
	body   map[string]any
	raw    string
}

func (e *env) do(t *testing.T, method, path, key, body string, headers ...string) response {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, path, rd)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	hasIdem := false
	for i := 0; i+1 < len(headers); i += 2 {
		if strings.EqualFold(headers[i], "Idempotency-Key") {
			hasIdem = true
		}
		if headers[i+1] != "" {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	if method == http.MethodPost && !hasIdem {
		req.Header.Set("Idempotency-Key", "auto-"+strconv.FormatInt(e.seq.Add(1), 10))
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	res := response{code: rec.Code, header: rec.Header(), raw: rec.Body.String()}
	if strings.Contains(rec.Header().Get("Content-Type"), "json") {
		if err := json.Unmarshal(rec.Body.Bytes(), &res.body); err != nil {
			t.Errorf("%s %s: invalid JSON body %q: %v", method, path, rec.Body.String(), err) // not Fatal: callers run in goroutines
		}
	}
	return res
}

func (r response) str(k string) string { s, _ := r.body[k].(string); return s }
func (r response) num(k string) int64  { f, _ := r.body[k].(float64); return int64(f) }

func TestCreateAndCapture(t *testing.T) {
	e := newEnv(t, nil)
	r := e.do(t, "POST", "/v1/payments", key42, `{"amount": 10000, "currency": "JPY", "source": "tok_ok"}`)
	if r.code != http.StatusCreated {
		t.Fatalf("create: %d %s", r.code, r.raw)
	}
	id := r.str("id")
	if !strings.HasPrefix(id, "pay_") || r.str("status") != "captured" || r.num("amount_captured") != 10000 {
		t.Errorf("create body = %v", r.body)
	}
	if r.header.Get("Location") != "/v1/payments/"+id {
		t.Errorf("Location = %q", r.header.Get("Location"))
	}

	got := e.do(t, "GET", "/v1/payments/"+id, key42, "")
	if got.code != http.StatusOK || got.str("id") != id || got.str("currency") != "JPY" {
		t.Errorf("get: %d %v", got.code, got.body)
	}

	// The merchant is owed ¥10,000 minus the 3% fee.
	b := e.do(t, "GET", "/v1/balance", key42, "")
	bs, _ := b.body["balances"].([]any)
	if b.code != 200 || len(bs) != 1 {
		t.Fatalf("balance: %d %s", b.code, b.raw)
	}
	if first, _ := bs[0].(map[string]any); first["amount"] != float64(9700) || first["currency"] != "JPY" {
		t.Errorf("balance = %v, want JPY 9700", bs)
	}
	if e.bank.Charges() != 1 {
		t.Errorf("bank charges = %d", e.bank.Charges())
	}
}

func TestAuthorizeCaptureRefundLifecycle(t *testing.T) {
	e := newEnv(t, nil)
	r := e.do(t, "POST", "/v1/payments", key42, `{"amount": 5000, "currency": "USD", "source": "tok_ok", "capture": false}`)
	if r.code != 201 || r.str("status") != "authorized" {
		t.Fatalf("create: %d %v", r.code, r.body)
	}
	id := r.str("id")

	steps := []struct {
		path, body string
		code       int
		status     string
	}{
		{"/capture", `{"amount": 4000}`, 200, "captured"},
		{"/capture", `{}`, 409, ""}, // already captured
		{"/refunds", `{"amount": 1500}`, 201, "partially_refunded"},
		{"/refunds", `{"amount": 3000}`, 400, ""}, // only 2500 left
		{"/refunds", `{"amount": 2500}`, 201, "refunded"},
		{"/void", ``, 409, ""},
	}
	for _, s := range steps {
		res := e.do(t, "POST", "/v1/payments/"+id+s.path, key42, s.body)
		if res.code != s.code {
			t.Fatalf("POST %s %s: %d %s, want %d", s.path, s.body, res.code, res.raw, s.code)
		}
		if s.status != "" && res.str("status") != s.status {
			t.Errorf("POST %s: status %q, want %q", s.path, res.str("status"), s.status)
		}
		if res.code >= 400 && res.header.Get("Content-Type") != "application/problem+json" {
			t.Errorf("errors must be problem+json, got %q", res.header.Get("Content-Type"))
		}
	}
}

func TestVoid(t *testing.T) {
	e := newEnv(t, nil)
	r := e.do(t, "POST", "/v1/payments", key42, `{"amount": 700, "currency": "INR", "source": "tok_ok", "capture": false}`)
	v := e.do(t, "POST", "/v1/payments/"+r.str("id")+"/void", key42, "")
	if v.code != 200 || v.str("status") != "voided" {
		t.Errorf("void: %d %v", v.code, v.body)
	}
}

func TestDeclines(t *testing.T) {
	e := newEnv(t, nil)
	risky := e.do(t, "POST", "/v1/payments", key42, `{"amount": 100, "currency": "SAR", "source": "tok_risky"}`)
	if risky.code != 201 || risky.str("status") != "declined" {
		t.Errorf("risky: %d %v", risky.code, risky.body)
	}
	declined := e.do(t, "POST", "/v1/payments", key42, `{"amount": 100, "currency": "AED", "source": "tok_decline"}`)
	if declined.code != 201 || declined.str("status") != "failed" || declined.str("failure_reason") == "" {
		t.Errorf("bank decline: %d %v", declined.code, declined.body)
	}
}

func TestAuthentication(t *testing.T) {
	e := newEnv(t, nil)
	for name, key := range map[string]string{"missing": "", "wrong": "payd_sk_test_nope"} {
		r := e.do(t, "GET", "/v1/balance", key, "")
		if r.code != http.StatusUnauthorized || r.header.Get("WWW-Authenticate") == "" {
			t.Errorf("%s key: %d, WWW-Authenticate %q", name, r.code, r.header.Get("WWW-Authenticate"))
		}
		if r.str("type") != "https://payd.example/problems/unauthorized" {
			t.Errorf("%s key: problem = %v", name, r.body)
		}
	}
}

// Merchant m77 can't see m42's payment, and gets the same 404 as for an ID
// that doesn't exist at all.
func TestMerchantIsolation(t *testing.T) {
	e := newEnv(t, nil)
	r := e.do(t, "POST", "/v1/payments", key42, `{"amount": 10000, "currency": "JPY", "source": "tok_ok"}`)
	other := e.do(t, "GET", "/v1/payments/"+r.str("id"), key77, "")
	missing := e.do(t, "GET", "/v1/payments/pay_does-not-exist", key77, "")
	if other.code != 404 || missing.code != 404 || other.str("title") != missing.str("title") {
		t.Errorf("other merchant: %d %v; missing: %d %v", other.code, other.body, missing.code, missing.body)
	}
	refund := e.do(t, "POST", "/v1/payments/"+r.str("id")+"/refunds", key77, `{"amount": 1}`)
	if refund.code != 404 {
		t.Errorf("refund of another merchant's payment: %d", refund.code)
	}
}

func TestRequestValidation(t *testing.T) {
	e := newEnv(t, nil)
	tests := []struct {
		name, body string
		code       int
	}{
		{"malformed", `{"amount": 10`, 400},
		{"unknown field", `{"amount": 1, "currency": "JPY", "source": "tok_ok", "amout": 2}`, 400},
		{"wrong type", `{"amount": "10", "currency": "JPY", "source": "tok_ok"}`, 400},
		{"trailing data", `{"amount": 1, "currency": "JPY", "source": "tok_ok"} {"x": 1}`, 400},
		{"unknown currency", `{"amount": 1, "currency": "EUR", "source": "tok_ok"}`, 400},
		{"zero amount", `{"amount": 0, "currency": "JPY", "source": "tok_ok"}`, 400},
		{"negative amount", `{"amount": -5, "currency": "JPY", "source": "tok_ok"}`, 400},
		{"missing source", `{"amount": 1, "currency": "JPY"}`, 400},
		{"too large", `{"amount": 1, "currency": "JPY", "source": "` + strings.Repeat("x", httpapi.MaxBodyBytes) + `"}`, 413},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := e.do(t, "POST", "/v1/payments", key42, tt.body)
			if r.code != tt.code {
				t.Errorf("%d %s, want %d", r.code, r.raw, tt.code)
			}
		})
	}
	if e.bank.Calls() != 0 {
		t.Errorf("invalid requests reached the bank %d times", e.bank.Calls())
	}
}

func TestRateLimit(t *testing.T) {
	e := newEnv(t, ratelimit.New(1, 2))
	for i := range 2 {
		if r := e.do(t, "GET", "/v1/balance", key42, ""); r.code != 200 {
			t.Fatalf("request %d: %d", i+1, r.code)
		}
	}
	r := e.do(t, "GET", "/v1/balance", key42, "")
	if r.code != http.StatusTooManyRequests || r.header.Get("Retry-After") != "1" {
		t.Errorf("third request: %d, Retry-After %q", r.code, r.header.Get("Retry-After"))
	}
	// Limits are per merchant.
	if r := e.do(t, "GET", "/v1/balance", key77, ""); r.code != 200 {
		t.Errorf("another merchant was limited: %d", r.code)
	}
}

func TestAcquirerUnavailable(t *testing.T) {
	e := newEnv(t, nil)
	e.bank.SetFailureRate(1)
	r := e.do(t, "POST", "/v1/payments", key42, `{"amount": 100, "currency": "JPY", "source": "tok_ok"}`)
	if r.code != http.StatusServiceUnavailable || r.header.Get("Retry-After") == "" {
		t.Errorf("%d %s, want 503 with Retry-After", r.code, r.raw)
	}
}

func TestRequestID(t *testing.T) {
	e := newEnv(t, nil)
	r := e.do(t, "GET", "/v1/balance", key42, "", "X-Request-Id", "abc-123")
	if r.header.Get("X-Request-Id") != "abc-123" {
		t.Errorf("a valid incoming request ID must be echoed, got %q", r.header.Get("X-Request-Id"))
	}
	r = e.do(t, "GET", "/v1/balance", key42, "", "X-Request-Id", "bad id\nwith newline")
	if id := r.header.Get("X-Request-Id"); id == "" || strings.ContainsAny(id, " \n") {
		t.Errorf("an invalid request ID must be replaced, got %q", id)
	}
}

func TestRecover(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	h := httpapi.Chain(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("nil map write")
	}), httpapi.RequestID(), httpapi.Recover(log))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/boom", nil))
	if rec.Code != 500 || rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("panic: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(logs.String(), "nil map write") || !strings.Contains(logs.String(), "stack") {
		t.Errorf("the panic and its stack must be logged: %s", logs.String())
	}
}

func TestMetrics(t *testing.T) {
	e := newEnv(t, nil)
	e.do(t, "POST", "/v1/payments", key42, `{"amount": 10000, "currency": "JPY", "source": "tok_ok"}`)
	e.do(t, "GET", "/v1/payments/pay_nope", key42, "")

	admin := httpapi.Admin(e.metrics, func() bool { return true })
	rec := httptest.NewRecorder()
	admin.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`payd_http_requests_total{code="201",route="POST /v1/payments"} 1`,
		`payd_http_requests_total{code="404",route="GET /v1/payments/{id}"} 1`,
		`payd_http_request_duration_seconds_count{route="POST /v1/payments"} 1`,
		`go_goroutines`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics is missing %q", want)
		}
	}
	if strings.Contains(body, "pay_nope") {
		t.Error("raw paths must never become label values")
	}
}

func TestAdminProbes(t *testing.T) {
	ready := false
	admin := httpapi.Admin(obs.NewMetrics(), func() bool { return ready })
	get := func(path string) int {
		rec := httptest.NewRecorder()
		admin.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", path, nil))
		return rec.Code
	}
	if get("/livez") != 200 || get("/readyz") != 503 {
		t.Errorf("before ready: livez %d, readyz %d", get("/livez"), get("/readyz"))
	}
	ready = true
	if get("/readyz") != 200 || get("/debug/pprof/") != 200 {
		t.Errorf("after ready: readyz %d, pprof %d", get("/readyz"), get("/debug/pprof/"))
	}
}
