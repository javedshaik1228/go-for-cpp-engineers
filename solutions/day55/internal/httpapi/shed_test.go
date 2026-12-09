package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"example.com/payd/internal/httpapi"
	"example.com/payd/internal/shed"
)

func TestShedRefusesWithRetryAfterWhenFull(t *testing.T) {
	l := shed.New(1, 0, time.Second)
	entered, release := make(chan struct{}), make(chan struct{})
	slow := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})
	h := httpapi.Chain(slow, httpapi.Shed(l))

	var wg sync.WaitGroup
	first := httptest.NewRecorder()
	wg.Go(func() {
		h.ServeHTTP(first, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/balance", nil))
	})
	<-entered

	second := httptest.NewRecorder()
	h.ServeHTTP(second, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/balance", nil))
	if second.Code != http.StatusServiceUnavailable || second.Header().Get("Retry-After") != "1" {
		t.Fatalf("while full: %d with Retry-After %q, want 503 and 1", second.Code, second.Header().Get("Retry-After"))
	}
	close(release)
	wg.Wait()
	if first.Code != http.StatusNoContent {
		t.Fatalf("the admitted request got %d", first.Code)
	}
	if l.InFlight() != 0 {
		t.Fatal("the slot must be released after the handler returns")
	}
}

func TestShedNilLimiterPassesEverythingThrough(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	rec := httptest.NewRecorder()
	httpapi.Chain(ok, httpapi.Shed(nil)).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if rec.Code != http.StatusTeapot {
		t.Fatalf("got %d", rec.Code)
	}
}
