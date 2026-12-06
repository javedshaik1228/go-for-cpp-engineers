// Package webhook manages merchant webhook deliveries, idempotent event
// enqueueing from the broker, HMAC-SHA256 signing, and leased delivery dispatch.
package webhook

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"example.com/payd/internal/broker"
)

const (
	StatusPending    = "pending"
	StatusDelivered  = "delivered"
	StatusDeadLetter = "dead_letter"
)

// ErrNotFound is returned when a delivery doesn't exist (or cannot transition,
// such as replaying a non-dead-lettered delivery).
var ErrNotFound = errors.New("webhook: delivery not found")

// EventEnvelope is the JSON payload stored in outbox messages and delivered to
// merchants.
type EventEnvelope struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	CreatedAt time.Time       `json:"created_at"`
	Data      json.RawMessage `json:"data"`
}

// Delivery is one queued webhook delivery for a merchant.
type Delivery struct {
	ID            string
	EventID       string
	MerchantID    string
	EventType     string
	Payload       []byte
	Status        string
	Attempts      int
	NextAttemptAt time.Time
	LeaseUntil    *time.Time
	LastError     string
	CreatedAt     time.Time
	DeliveredAt   *time.Time
}

// Store persists webhook deliveries, deduplicating by EventID and coordinating
// leased workers with backoff and dead-lettering.
type Store interface {
	// Enqueue stores d if d.EventID hasn't been seen yet. Returns inserted=true
	// for a new event and (false, nil) for a duplicate.
	Enqueue(ctx context.Context, d Delivery) (inserted bool, err error)
	List(ctx context.Context, merchantID string) ([]Delivery, error)
	Claim(ctx context.Context, limit int, leaseFor time.Duration) ([]Delivery, error)
	ReleaseLease(ctx context.Context, id string) error
	MarkDelivered(ctx context.Context, id string) error
	ScheduleRetry(ctx context.Context, id string, nextAt time.Time, lastErr string) error
	DeadLetter(ctx context.Context, id, lastErr string) error
	Replay(ctx context.Context, id string) error
}

// MemStore is an in-memory webhook Store, safe for concurrent use.
type MemStore struct {
	mu      sync.Mutex
	byEvent map[string]Delivery
	byID    map[string]string // delivery ID -> event ID
	order   []string
	now     func() time.Time
}

var _ Store = (*MemStore)(nil)

func NewMemStore(now ...func() time.Time) *MemStore {
	clock := time.Now
	if len(now) > 0 && now[0] != nil {
		clock = now[0]
	}
	return &MemStore{
		byEvent: make(map[string]Delivery),
		byID:    make(map[string]string),
		now:     clock,
	}
}

func cloneDelivery(d Delivery) Delivery {
	d.Payload = bytes.Clone(d.Payload)
	if d.LeaseUntil != nil {
		t := *d.LeaseUntil
		d.LeaseUntil = &t
	}
	if d.DeliveredAt != nil {
		t := *d.DeliveredAt
		d.DeliveredAt = &t
	}
	return d
}

func (s *MemStore) Enqueue(_ context.Context, d Delivery) (bool, error) {
	if d.EventID == "" || d.MerchantID == "" {
		return false, errors.New("webhook: event_id and merchant_id are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.byEvent[d.EventID]; exists {
		return false, nil
	}
	if d.ID == "" {
		d.ID = "whd_" + d.EventID
	}
	if d.Status == "" {
		d.Status = StatusPending
	}
	now := s.now()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = now
	}
	if d.NextAttemptAt.IsZero() {
		d.NextAttemptAt = d.CreatedAt
	}
	stored := cloneDelivery(d)
	s.byEvent[d.EventID] = stored
	s.byID[d.ID] = d.EventID
	s.order = append(s.order, d.EventID)
	return true, nil
}

func (s *MemStore) List(_ context.Context, merchantID string) ([]Delivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Delivery
	for _, eid := range s.order {
		d := s.byEvent[eid]
		if merchantID == "" || d.MerchantID == merchantID {
			out = append(out, cloneDelivery(d))
		}
	}
	return out, nil
}

func (s *MemStore) Claim(_ context.Context, limit int, leaseFor time.Duration) ([]Delivery, error) {
	if limit <= 0 {
		limit = 32
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	var candidates []Delivery
	for _, eid := range s.order {
		d := s.byEvent[eid]
		if d.Status != StatusPending {
			continue
		}
		if d.NextAttemptAt.After(now) {
			continue
		}
		if d.LeaseUntil != nil && d.LeaseUntil.After(now) {
			continue
		}
		candidates = append(candidates, d)
	}
	slices.SortFunc(candidates, func(a, b Delivery) int {
		if c := a.NextAttemptAt.Compare(b.NextAttemptAt); c != 0 {
			return c
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	lease := now.Add(leaseFor)
	out := make([]Delivery, 0, len(candidates))
	for _, c := range candidates {
		d := s.byEvent[c.EventID]
		t := lease
		d.LeaseUntil = &t
		s.byEvent[c.EventID] = d
		out = append(out, cloneDelivery(d))
	}
	return out, nil
}

func (s *MemStore) updateByID(id string, fn func(*Delivery, time.Time) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	eid, ok := s.byID[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	d := s.byEvent[eid]
	if !fn(&d, s.now()) {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	s.byEvent[eid] = d
	return nil
}

func (s *MemStore) ReleaseLease(_ context.Context, id string) error {
	return s.updateByID(id, func(d *Delivery, _ time.Time) bool {
		if d.Status == StatusPending {
			d.LeaseUntil = nil
		}
		return true
	})
}

func (s *MemStore) MarkDelivered(_ context.Context, id string) error {
	return s.updateByID(id, func(d *Delivery, now time.Time) bool {
		if d.Status != StatusPending {
			return false
		}
		d.Attempts++
		d.Status = StatusDelivered
		d.LeaseUntil = nil
		d.LastError = ""
		t := now
		d.DeliveredAt = &t
		return true
	})
}

func (s *MemStore) ScheduleRetry(_ context.Context, id string, nextAt time.Time, lastErr string) error {
	return s.updateByID(id, func(d *Delivery, _ time.Time) bool {
		if d.Status != StatusPending {
			return false
		}
		d.Attempts++
		d.NextAttemptAt = nextAt
		d.LeaseUntil = nil
		d.LastError = lastErr
		return true
	})
}

func (s *MemStore) DeadLetter(_ context.Context, id, lastErr string) error {
	return s.updateByID(id, func(d *Delivery, _ time.Time) bool {
		if d.Status != StatusPending {
			return false
		}
		d.Attempts++
		d.Status = StatusDeadLetter
		d.LeaseUntil = nil
		d.LastError = lastErr
		return true
	})
}

func (s *MemStore) Replay(_ context.Context, id string) error {
	return s.updateByID(id, func(d *Delivery, now time.Time) bool {
		if d.Status != StatusDeadLetter {
			return false
		}
		d.Status = StatusPending
		d.Attempts = 0
		d.NextAttemptAt = now
		d.LeaseUntil = nil
		d.LastError = ""
		d.DeliveredAt = nil
		return true
	})
}

// Enqueuer consumes payment events from a broker group and enqueues webhook
// deliveries idempotently (deduplicated by EventID).
type Enqueuer struct {
	Store      Store
	OnEnqueued func() // optional; wakes the Dispatcher right after a new enqueue
	Logger     *slog.Logger
}

// Consume runs the consumer loop until ctx cancels or consumer closes.
func (e *Enqueuer) Consume(ctx context.Context, c *broker.Consumer) error {
	for {
		d, err := c.Poll(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, broker.ErrClosed) {
				return nil
			}
			return err
		}
		if err := e.Handle(ctx, d.Key, d.Value); err != nil {
			if e.Logger != nil {
				e.Logger.WarnContext(ctx, "webhook enqueue failed", "error", err)
			}
			d.Nack()
			continue
		}
		d.Ack()
	}
}

// Handle processes one raw broker message, inserting a Delivery if its EventID
// has not been processed yet.
func (e *Enqueuer) Handle(ctx context.Context, merchantID string, payload []byte) error {
	var env EventEnvelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return fmt.Errorf("webhook: decode event: %w", err)
	}
	inserted, err := e.Store.Enqueue(ctx, Delivery{
		ID:         "whd_" + env.ID,
		EventID:    env.ID,
		MerchantID: merchantID,
		EventType:  env.Type,
		Payload:    payload,
		Status:     StatusPending,
		CreatedAt:  env.CreatedAt,
	})
	if err != nil {
		return err
	}
	if inserted && e.OnEnqueued != nil {
		e.OnEnqueued()
	}
	return nil
}
