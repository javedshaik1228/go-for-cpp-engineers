package obs_test

import (
	"bytes"
	"testing"
	"time"

	"example.com/payd/internal/obs"
)

func TestTailWatcherCapturesFlightTraceOnSlowOp(t *testing.T) {
	tw := obs.NewTailWatcher(time.Second, 1<<20, 10*time.Millisecond)
	if err := tw.Start(); err != nil {
		t.Fatalf("FlightRecorder Start: %v", err)
	}
	defer tw.Stop()

	if !tw.Enabled() {
		t.Fatal("expected TailWatcher.Enabled() to be true")
	}

	var buf bytes.Buffer
	captured, err := tw.RecordDuration(2*time.Millisecond, &buf)
	if err != nil || captured {
		t.Fatalf("fast op = (%v, %v), want (false, nil)", captured, err)
	}

	// Simulate work before triggering the slow-tail snapshot.
	time.Sleep(15 * time.Millisecond)
	captured, err = tw.RecordDuration(25*time.Millisecond, &buf)
	if err != nil || !captured {
		t.Fatalf("slow op = (%v, %v), want (true, nil)", captured, err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("go 1.")) {
		t.Errorf("unexpected flight trace header: %q", buf.Bytes()[:min(16, buf.Len())])
	}

	// Second slow op does not overwrite/re-capture within the same window.
	var extra bytes.Buffer
	captured, err = tw.RecordDuration(30*time.Millisecond, &extra)
	if err != nil || captured {
		t.Fatalf("second slow op = (%v, %v), want (false, nil)", captured, err)
	}
}
