// Package webhook manages merchant webhook deliveries and the idempotent
// broker consumer that enqueues them without duplicating redelivered events.
package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"example.com/payd/internal/broker"
)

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
	ID         string
	EventID    string
	MerchantID string
	EventType  string
	Payload    []byte
	Status     string
	Attempts   int
	CreatedAt  time.Time
}

// Store persists webhook deliveries, deduplicating by EventID.
type Store interface {
	// Enqueue stores d if d.EventID hasn't been seen yet. Returns inserted=true
	// for a new event and (false, nil) for a duplicate.
	Enqueue(ctx context.Context, d Delivery) (inserted bool, err error)
	List(ctx context.Context, merchantID string) ([]Delivery, error)
}

// MemStore is an in-memory webhook Store, safe for concurrent use.
type MemStore struct {
	mu      sync.Mutex
	byEvent map[string]Delivery
	order   []string
	now     func() time.Time
}

var _ Store = (*MemStore)(nil)

func NewMemStore(now ...func() time.Time) *MemStore {
	clock := time.Now
	if len(now) > 0 && now[0] != nil {
		clock = now[0]
	}
	return &MemStore{byEvent: make(map[string]Delivery), now: clock}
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
	if d.Status == "" {
		d.Status = "pending"
	}
	if d.CreatedAt.IsZero() {
		d.CreatedAt = s.now()
	}
	d.Payload = bytes.Clone(d.Payload)
	s.byEvent[d.EventID] = d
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
			cp := d
			cp.Payload = bytes.Clone(d.Payload)
			out = append(out, cp)
		}
	}
	return out, nil
}

// Enqueuer consumes payment events from a broker group and enqueues webhook
// deliveries idempotently (deduplicated by EventID).
type Enqueuer struct {
	Store  Store
	Logger *slog.Logger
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
	_, err := e.Store.Enqueue(ctx, Delivery{
		ID:         "whd_" + env.ID,
		EventID:    env.ID,
		MerchantID: merchantID,
		EventType:  env.Type,
		Payload:    payload,
		Status:     "pending",
		CreatedAt:  env.CreatedAt,
	})
	return err
}
