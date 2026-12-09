package obs

import (
	"io"
	"runtime/trace"
	"sync"
	"time"
)

// TailWatcher keeps Go's rolling execution-trace FlightRecorder active in
// memory and writes one black-box trace snapshot the first time an operation
// exceeds threshold (or whenever Capture is called directly).
type TailWatcher struct {
	fr        *trace.FlightRecorder
	threshold time.Duration

	mu       sync.Mutex
	captured bool
}

// NewTailWatcher creates a TailWatcher bounded by minAge and maxBytes.
func NewTailWatcher(minAge time.Duration, maxBytes uint64, threshold time.Duration) *TailWatcher {
	return &TailWatcher{
		fr: trace.NewFlightRecorder(trace.FlightRecorderConfig{
			MinAge:   minAge,
			MaxBytes: maxBytes,
		}),
		threshold: threshold,
	}
}

func (tw *TailWatcher) Start() error  { return tw.fr.Start() }
func (tw *TailWatcher) Stop()         { tw.fr.Stop() }
func (tw *TailWatcher) Enabled() bool { return tw.fr.Enabled() }

// RecordDuration captures a single rolling trace snapshot into w when elapsed
// >= threshold. Subsequent slow calls return (false, nil) until Reset.
func (tw *TailWatcher) RecordDuration(elapsed time.Duration, w io.Writer) (bool, error) {
	if elapsed < tw.threshold {
		return false, nil
	}
	tw.mu.Lock()
	if tw.captured {
		tw.mu.Unlock()
		return false, nil
	}
	tw.captured = true
	tw.mu.Unlock()

	if _, err := tw.fr.WriteTo(w); err != nil {
		return false, err
	}
	return true, nil
}
