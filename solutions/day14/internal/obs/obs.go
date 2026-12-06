// Package obs sets up payd's logging and metrics.
package obs

import (
	"io"
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// NewLogger returns a JSON logger at level, writing to w.
func NewLogger(w io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level}))
}

// Metrics are payd's Prometheus metrics. HTTP metrics follow the RED
// method: Rate and Errors from the counter, Duration from the histogram.
type Metrics struct {
	Registry *prometheus.Registry
	Requests *prometheus.CounterVec   // payd_http_requests_total{route, code}
	Duration *prometheus.HistogramVec // payd_http_request_duration_seconds{route}
	InFlight prometheus.Gauge         // payd_http_requests_in_flight
	Webhooks *prometheus.CounterVec   // payd_webhook_deliveries_total{outcome}
}

// NewMetrics registers payd's metrics, plus the Go runtime and process
// collectors, on a fresh registry (not the global default one, so tests can
// create as many as they like).
func NewMetrics() *Metrics {
	m := &Metrics{
		Registry: prometheus.NewRegistry(),
		Requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "payd_http_requests_total",
			Help: "HTTP requests by route pattern and status code.",
		}, []string{"route", "code"}),
		Duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "payd_http_request_duration_seconds",
			Help:    "HTTP request latency by route pattern.",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5},
		}, []string{"route"}),
		InFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "payd_http_requests_in_flight",
			Help: "HTTP requests being served.",
		}),
		Webhooks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "payd_webhook_deliveries_total",
			Help: "Webhook delivery attempts by outcome.",
		}, []string{"outcome"}),
	}
	m.Registry.MustRegister(
		m.Requests, m.Duration, m.InFlight, m.Webhooks,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return m
}
