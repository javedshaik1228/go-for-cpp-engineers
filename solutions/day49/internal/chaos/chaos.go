//go:build chaos

// Package chaos injects latency, errors, allocations, and temporary stalled
// goroutines at named injection points during chaos exercises. Built only with
// -tags=chaos.
package chaos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"
)

const Enabled = true

// ErrInjected is returned when a point's error_rate triggers.
var ErrInjected = errors.New("chaos: injected fault")

// Fault describes what to inject when execution hits Point.
type Fault struct {
	Point      string  `json:"point"`
	LatencyMS  int     `json:"latency_ms,omitempty"`
	ErrorRate  float64 `json:"error_rate,omitempty"`
	HoldMS     int     `json:"hold_ms,omitempty"`     // spawns a short-lived parked goroutine (lab 1)
	AllocBytes int     `json:"alloc_bytes,omitempty"` // allocates temporary heap bytes (lab 2)
}

// Injector stores per-point fault rules controlled via /debug/chaos.
type Injector struct {
	mu     sync.RWMutex
	faults map[string]Fault
	sink   []byte // keeps latest alloc alive briefly when AllocBytes > 0
}

func New() *Injector { return &Injector{faults: make(map[string]Fault)} }

func (i *Injector) Set(f Fault) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.faults[f.Point] = f
}

func (i *Injector) Clear(point string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if point == "" {
		clear(i.faults)
		i.sink = nil
		return
	}
	delete(i.faults, point)
}

func (i *Injector) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /debug/chaos", func(w http.ResponseWriter, _ *http.Request) {
		i.mu.RLock()
		defer i.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(i.faults)
	})
	mux.HandleFunc("POST /debug/chaos", func(w http.ResponseWriter, r *http.Request) {
		var f Fault
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil || f.Point == "" {
			http.Error(w, "invalid chaos fault body", http.StatusBadRequest)
			return
		}
		i.Set(f)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /debug/chaos", func(w http.ResponseWriter, r *http.Request) {
		i.Clear(r.URL.Query().Get("point"))
		w.WriteHeader(http.StatusNoContent)
	})
}

func (i *Injector) Inject(ctx context.Context, point string) error {
	if i == nil {
		return nil
	}
	i.mu.RLock()
	f, ok := i.faults[point]
	i.mu.RUnlock()
	if !ok {
		return nil
	}
	if f.HoldMS > 0 {
		d := time.Duration(f.HoldMS) * time.Millisecond
		go func() {
			t := time.NewTimer(d)
			defer t.Stop()
			<-t.C
		}()
	}
	if f.AllocBytes > 0 {
		buf := make([]byte, f.AllocBytes)
		i.mu.Lock()
		i.sink = buf
		i.mu.Unlock()
	}
	if f.LatencyMS > 0 {
		t := time.NewTimer(time.Duration(f.LatencyMS) * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
	if f.ErrorRate > 0 && (f.ErrorRate >= 1 || rand.Float64() < f.ErrorRate) {
		return fmt.Errorf("%w (%s)", ErrInjected, point)
	}
	return nil
}
