package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"math"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"example.com/payd/internal/merchant"
	"example.com/payd/internal/obs"
	"example.com/payd/internal/shed"
)

// Middleware wraps a handler. Chain applies them outermost first.
type Middleware func(http.Handler) http.Handler

func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

type ctxKey int

const (
	requestIDKey ctxKey = iota
	merchantKey
)

// RequestID reuses a well-formed incoming X-Request-Id or generates one,
// echoes it in the response, and stores it in the request context.
func RequestID() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get("X-Request-Id")
			if !validRequestID(id) {
				var b [12]byte
				_, _ = rand.Read(b[:]) // crypto/rand.Read never fails on supported platforms
				id = hex.EncodeToString(b[:])
			}
			w.Header().Set("X-Request-Id", id)
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
		})
	}
}

// validRequestID accepts short IDs of safe characters, so a client can't
// inject newlines or huge values into our logs.
func validRequestID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		switch {
		case c == '-', c == '_', c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		default:
			return false
		}
	}
	return true
}

// RequestIDFrom returns the request's ID, or "".
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// statusRecorder captures the status code a handler writes.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Observe records RED metrics and writes one access-log line per request.
// The route label is the matched ServeMux pattern ("POST /v1/payments"),
// never the raw path: raw paths contain IDs and would explode the number
// of time series.
//
// The pattern comes from router.Handler(r), not r.Pattern: ServeMux sets
// Pattern on the *Request it receives, and middleware between here and the
// mux (Authenticate) passes down a copy made by r.WithContext, so this
// outer r would never see it.
func Observe(m *obs.Metrics, log *slog.Logger, router *http.ServeMux) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			m.InFlight.Inc()
			defer m.InFlight.Dec()

			rec := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)
			if rec.status == 0 {
				rec.status = http.StatusOK
			}

			_, route := router.Handler(r)
			if route == "" {
				route = "unmatched"
			}
			elapsed := time.Since(start)
			m.Requests.WithLabelValues(route, strconv.Itoa(rec.status)).Inc()
			m.Duration.WithLabelValues(route).Observe(elapsed.Seconds())

			attrs := []slog.Attr{
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.String("route", route),
				slog.Int("status", rec.status),
				slog.Duration("duration", elapsed),
				slog.String("request_id", RequestIDFrom(r.Context())),
			}
			if mid, ok := MerchantFrom(r.Context()); ok {
				attrs = append(attrs, slog.String("merchant", string(mid.ID)))
			}
			log.LogAttrs(r.Context(), slog.LevelInfo, "request", attrs...)
		})
	}
}

// Recover turns a panic in a handler into a 500 problem response and a log
// line with the stack, instead of a dropped connection. net/http would
// recover anyway, but it would just close the connection.
func Recover(log *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				v := recover()
				if v == nil {
					return
				}
				if v == http.ErrAbortHandler { //nolint:errorlint // a sentinel panic value, compared as net/http does
					panic(v) // the documented way to abort a response
				}
				log.ErrorContext(r.Context(), "panic", slog.Any("panic", v),
					slog.String("stack", string(debug.Stack())),
					slog.String("request_id", RequestIDFrom(r.Context())))
				writeProblem(w, r, http.StatusInternalServerError, "internal", "Internal error", "")
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// Shed refuses requests with 503 and Retry-After when l has no slot free
// and no room in its queue. It runs before authentication: under overload
// even checking an API key is work to avoid. A nil l sheds nothing.
func Shed(l *shed.Limiter) Middleware {
	return func(next http.Handler) http.Handler {
		if l == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			release, err := l.Acquire(r.Context())
			if err != nil {
				if r.Context().Err() != nil {
					return // the client has gone
				}
				w.Header().Set("Retry-After", "1")
				writeProblem(w, r, http.StatusServiceUnavailable, "overloaded", "Server is overloaded", "")
				return
			}
			defer release()
			next.ServeHTTP(w, r)
		})
	}
}

// Authenticate requires "Authorization: Bearer <api key>" and stores the
// merchant in the request context.
func Authenticate(dir *merchant.Directory, log *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || key == "" {
				w.Header().Set("WWW-Authenticate", `Bearer realm="payd"`)
				writeProblem(w, r, http.StatusUnauthorized, "unauthorized", "Missing or invalid API key", "")
				return
			}
			m, err := dir.Authenticate(r.Context(), key)
			if err != nil {
				if !isUnauthorized(err) {
					log.ErrorContext(r.Context(), "authenticate", slog.Any("error", err))
					writeProblem(w, r, http.StatusServiceUnavailable, "unavailable", "Try again later", "")
					return
				}
				w.Header().Set("WWW-Authenticate", `Bearer realm="payd"`)
				writeProblem(w, r, http.StatusUnauthorized, "unauthorized", "Missing or invalid API key", "")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), merchantKey, m)))
		})
	}
}

// MerchantFrom returns the authenticated merchant.
func MerchantFrom(ctx context.Context) (merchant.Merchant, bool) {
	m, ok := ctx.Value(merchantKey).(merchant.Merchant)
	return m, ok
}

// RateLimit applies the per-merchant limiter. It must run after
// Authenticate.
func RateLimit(l RateLimiter) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			m, ok := MerchantFrom(r.Context())
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			if allowed, retry := l.Allow(string(m.ID)); !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
				writeProblem(w, r, http.StatusTooManyRequests, "rate-limited", "Too many requests", "")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
