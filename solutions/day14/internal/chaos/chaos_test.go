//go:build chaos

package chaos_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.uber.org/goleak"

	"example.com/payd/internal/chaos"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestInjectorEnabledAndControlsFaults(t *testing.T) {
	if !chaos.Enabled {
		t.Fatal("chaos.Enabled must be true under -tags=chaos")
	}
	inj := chaos.New()
	mux := http.NewServeMux()
	inj.RegisterRoutes(mux)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/debug/chaos",
		bytes.NewBufferString(`{"point":"acquirer.authorize","error_rate":1,"latency_ms":5,"hold_ms":10,"alloc_bytes":1024}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST /debug/chaos = %d, want 204", rec.Code)
	}

	if err := inj.Inject(t.Context(), "acquirer.authorize"); !errors.Is(err, chaos.ErrInjected) {
		t.Errorf("Inject = %v, want ErrInjected", err)
	}
	// Let the short HoldMS goroutine exit cleanly for goleak.
	time.Sleep(25 * time.Millisecond)

	// Cancelled ctx aborts injected latency promptly.
	inj.Set(chaos.Fault{Point: "stall", LatencyMS: 5000})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err := inj.Inject(ctx, "stall"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelled stall = %v, want DeadlineExceeded", err)
	}

	delReq := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/debug/chaos?point=acquirer.authorize", nil)
	delRec := httptest.NewRecorder()
	mux.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /debug/chaos = %d", delRec.Code)
	}
	if err := inj.Inject(t.Context(), "acquirer.authorize"); err != nil {
		t.Errorf("Inject after delete = %v, want nil", err)
	}
}
