// Package slo tracks a service level objective and its error budget, and
// decides when to page with multiwindow, multi-burn-rate alerts (Google SRE
// workbook, chapter 5).
//
// An SLO of 99.9% good requests over 30 days allows 0.1% bad ones: that
// allowance is the error budget. The burn rate is how fast it's being spent:
// a burn rate of 1 uses exactly the budget over the window; 14.4 uses 2% of
// a 30-day budget in an hour. Alerting on burn rate rather than on raw
// error counts pages for what threatens the objective, and nothing else.
//
// Production does this in Prometheus (deploy/prometheus/slo-rules.yaml);
// this package is the same arithmetic in Go, testable in a synctest bubble
// and usable inside payd, for example to stop optional work while the
// budget burns.
package slo

import (
	"fmt"
	"sync"
	"time"
)

// Objective is a target share of good events over a rolling window.
type Objective struct {
	Name   string
	Target float64       // for example 0.999
	Window time.Duration // for example 30 days
}

// Budget is the share of events allowed to be bad: 1 - Target.
func (o Objective) Budget() float64 { return 1 - o.Target }

type bucket struct {
	index     int64 // which bucket of time this slot holds now
	good, bad uint64
}

// Tracker counts good and bad events in time buckets covering the
// objective's window. It's safe for concurrent use.
type Tracker struct {
	obj  Objective
	size time.Duration

	mu      sync.Mutex
	buckets []bucket // a ring: slot = index % len
}

// NewTracker returns a tracker for o that counts in buckets of the given
// size (a minute is typical). Shorter look-back periods than one bucket
// aren't measurable.
func NewTracker(o Objective, size time.Duration) *Tracker {
	if o.Target <= 0 || o.Target >= 1 || o.Window <= 0 || size <= 0 || size > o.Window {
		panic(fmt.Sprintf("slo: bad objective %+v or bucket %v", o, size))
	}
	n := int((o.Window + size - 1) / size)
	return &Tracker{obj: o, size: size, buckets: make([]bucket, n)}
}

func (t *Tracker) index(at time.Time) int64 { return at.UnixNano() / int64(t.size) }

// Record counts one event now.
func (t *Tracker) Record(good bool) {
	if good {
		t.Add(1, 0)
	} else {
		t.Add(0, 1)
	}
}

// Add counts good and bad events now.
func (t *Tracker) Add(good, bad uint64) {
	i := t.index(time.Now())
	t.mu.Lock()
	defer t.mu.Unlock()
	b := &t.buckets[i%int64(len(t.buckets))]
	if b.index != i {
		*b = bucket{index: i} // the slot held an older bucket: reuse it
	}
	b.good += good
	b.bad += bad
}

// counts sums the buckets covering the last d, the current one included.
func (t *Tracker) counts(d time.Duration) (good, bad uint64) {
	now := t.index(time.Now())
	k := min(int64((d+t.size-1)/t.size), int64(len(t.buckets)))
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := now - k + 1; i <= now; i++ {
		if b := t.buckets[i%int64(len(t.buckets))]; b.index == i {
			good += b.good
			bad += b.bad
		}
	}
	return good, bad
}

// ErrorRate returns the share of bad events over the last d (0 with none).
func (t *Tracker) ErrorRate(d time.Duration) float64 {
	good, bad := t.counts(d)
	if good+bad == 0 {
		return 0
	}
	return float64(bad) / float64(good+bad)
}

// BurnRate returns how many times faster than sustainable the budget was
// spent over the last d.
func (t *Tracker) BurnRate(d time.Duration) float64 {
	return t.ErrorRate(d) / t.obj.Budget()
}

// BudgetRemaining returns the share of the window's error budget left:
// 1 when nothing failed, 0 when it's spent, negative when overspent.
func (t *Tracker) BudgetRemaining() float64 {
	good, bad := t.counts(t.obj.Window)
	if good+bad == 0 {
		return 1
	}
	allowed := t.obj.Budget() * float64(good+bad)
	return 1 - float64(bad)/allowed
}

// Alert fires when the burn rate is above Burn over both the Long window
// (the problem is big enough) and the Short one (it's still happening, so
// the alert clears soon after a fix).
type Alert struct {
	Severity    string
	Long, Short time.Duration
	Burn        float64
}

func (a Alert) String() string {
	return fmt.Sprintf("%s: burn > %g over %v and %v", a.Severity, a.Burn, a.Long, a.Short)
}

// Alerts are the workbook's recommendations for a 30-day window: page at
// 2% of the budget in an hour or 5% in six hours, ticket at 10% in three
// days.
var Alerts = []Alert{
	{Severity: "page", Long: time.Hour, Short: 5 * time.Minute, Burn: 14.4},
	{Severity: "page", Long: 6 * time.Hour, Short: 30 * time.Minute, Burn: 6},
	{Severity: "ticket", Long: 72 * time.Hour, Short: 6 * time.Hour, Burn: 1},
}

// Firing returns the alerts whose conditions hold now.
func (t *Tracker) Firing(alerts []Alert) []Alert {
	var out []Alert
	for _, a := range alerts {
		if t.BurnRate(a.Long) > a.Burn && t.BurnRate(a.Short) > a.Burn {
			out = append(out, a)
		}
	}
	return out
}
