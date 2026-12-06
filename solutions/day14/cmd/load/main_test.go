package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRunLoadSummarizesRequests(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/payments" || r.Header.Get("Idempotency-Key") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	client := srv.Client()
	t.Cleanup(client.CloseIdleConnections)

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	res := runLoad(ctx, client, config{
		URL:      srv.URL,
		APIKey:   "payd_sk_test_dev_m42",
		Workers:  2,
		Duration: 50 * time.Millisecond,
		Amount:   1000,
		Currency: "USD",
		Source:   "tok_ok",
	})
	if res.Statuses[http.StatusCreated] == 0 {
		t.Fatalf("got 0 HTTP 201 responses: %+v", res)
	}
	if res.Errors != 0 {
		t.Errorf("unexpected transport errors: %d", res.Errors)
	}
	if res.P99 < res.P50 || res.Max < res.P99 {
		t.Errorf("invalid percentile order: p50=%v p99=%v max=%v", res.P50, res.P99, res.Max)
	}
}
