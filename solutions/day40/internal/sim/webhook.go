package sim

import (
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"example.com/payd/internal/webhook"
)

// ReceivedWebhook is one verified webhook delivery stored by WebhookSink.
type ReceivedWebhook struct {
	EventID    string
	Type       string
	Signature  string
	Body       []byte
	ReceivedAt time.Time
}

// WebhookSink simulates a merchant webhook receiver that verifies
// Payd-Signature headers and optionally injects latency or HTTP 500 failures.
type WebhookSink struct {
	secret []byte

	mu          sync.Mutex
	latency     time.Duration
	failureRate float64
	calls       int
	accepted    int
	events      []ReceivedWebhook
	now         func() time.Time
}

func NewWebhookSink(secret []byte, now ...func() time.Time) *WebhookSink {
	clock := time.Now
	if len(now) > 0 && now[0] != nil {
		clock = now[0]
	}
	return &WebhookSink{secret: append([]byte(nil), secret...), now: clock}
}

func (s *WebhookSink) SetLatency(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latency = d
}

func (s *WebhookSink) SetFailureRate(r float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failureRate = r
}

func (s *WebhookSink) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *WebhookSink) Accepted() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepted
}

func (s *WebhookSink) Events() []ReceivedWebhook {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ReceivedWebhook, len(s.events))
	copy(out, s.events)
	return out
}

// Handler returns the HTTP handler serving POST /webhooks/payd plus inspection
// endpoints GET /stats and GET /events.
func (s *WebhookSink) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /webhooks/payd", s.handleWebhook)
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int{
			"calls":    s.Calls(),
			"accepted": s.Accepted(),
		})
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Events())
	})
	return mux
}

func (s *WebhookSink) handleWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.calls++
	lat := s.latency
	rate := s.failureRate
	s.mu.Unlock()

	if lat > 0 {
		t := time.NewTimer(lat)
		select {
		case <-r.Context().Done():
			t.Stop()
			return
		case <-t.C:
		}
	}

	sig := r.Header.Get(webhook.HeaderSignature)
	if err := webhook.Verify(sig, s.secret, body, s.now(), webhook.DefaultTolerance); err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}

	if rate > 0 && (rate >= 1 || rand.Float64() < rate) {
		http.Error(w, "simulated webhook failure", http.StatusInternalServerError)
		return
	}

	var env webhook.EventEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		http.Error(w, "invalid event JSON", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.accepted++
	s.events = append(s.events, ReceivedWebhook{
		EventID:    r.Header.Get(webhook.HeaderEventID),
		Type:       env.Type,
		Signature:  sig,
		Body:       body,
		ReceivedAt: s.now().UTC(),
	})
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"received":true}` + "\n"))
}
