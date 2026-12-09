// Package outbox implements the transactional outbox pattern: domain events
// are appended to the outbox in the same transaction as the state change and
// ledger postings, then published asynchronously to the broker by a Relay.
package outbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"
)

// ErrExists means an outbox message with the same ID already exists.
var ErrExists = errors.New("outbox: message already exists")

// Message is one event waiting to be published (or already published).
type Message struct {
	Seq         int64
	ID          string
	Topic       string
	Key         string
	EventType   string
	Payload     []byte
	CreatedAt   time.Time
	PublishedAt *time.Time
}

// Store persists outbox messages. MemStore implements it in memory and
// pgstore.Outbox in Postgres using FOR UPDATE SKIP LOCKED.
type Store interface {
	Append(ctx context.Context, msg Message) error
	// Drain locks up to limit unpublished messages (skipping rows already
	// claimed by another relay), passes them to fn, and marks them published
	// only if fn returns nil. Returns the number of messages published.
	Drain(ctx context.Context, limit int, fn func(context.Context, []Message) error) (int, error)
	Pending(ctx context.Context) (int, error)
}

// MemStore is an in-memory outbox Store, safe for concurrent use.
type MemStore struct {
	mu       sync.Mutex
	nextSeq  int64
	msgs     []Message
	byID     map[string]int
	inFlight map[string]bool
	now      func() time.Time
}

var _ Store = (*MemStore)(nil)

func NewMemStore(now ...func() time.Time) *MemStore {
	clock := time.Now
	if len(now) > 0 && now[0] != nil {
		clock = now[0]
	}
	return &MemStore{
		byID:     make(map[string]int),
		inFlight: make(map[string]bool),
		now:      clock,
	}
}

func (s *MemStore) Append(_ context.Context, msg Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[msg.ID]; ok {
		return fmt.Errorf("%w: %s", ErrExists, msg.ID)
	}
	s.nextSeq++
	msg.Seq = s.nextSeq
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = s.now()
	}
	msg.Payload = bytes.Clone(msg.Payload)
	s.byID[msg.ID] = len(s.msgs)
	s.msgs = append(s.msgs, msg)
	return nil
}

func (s *MemStore) Drain(ctx context.Context, limit int, fn func(context.Context, []Message) error) (int, error) {
	if limit <= 0 {
		limit = 64
	}
	s.mu.Lock()
	var batch []Message
	for _, m := range s.msgs {
		if m.PublishedAt == nil && !s.inFlight[m.ID] {
			s.inFlight[m.ID] = true
			cp := m
			cp.Payload = bytes.Clone(m.Payload)
			batch = append(batch, cp)
			if len(batch) == limit {
				break
			}
		}
	}
	s.mu.Unlock()

	if len(batch) == 0 {
		return 0, nil
	}
	err := fn(ctx, batch)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for _, m := range batch {
		delete(s.inFlight, m.ID)
		if err == nil {
			idx := s.byID[m.ID]
			t := now
			s.msgs[idx].PublishedAt = &t
		}
	}
	if err != nil {
		return 0, err
	}
	return len(batch), nil
}

func (s *MemStore) Pending(_ context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, m := range s.msgs {
		if m.PublishedAt == nil {
			n++
		}
	}
	return n, nil
}

// Snapshot captures the store's current state and returns a restore function
// that rolls back subsequent mutations.
func (s *MemStore) Snapshot() func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	nextSeq := s.nextSeq
	msgsN := len(s.msgs)
	byID := maps.Clone(s.byID)
	inFlight := maps.Clone(s.inFlight)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.nextSeq = nextSeq
		clear(s.msgs[msgsN:])
		s.msgs = s.msgs[:msgsN]
		s.byID = byID
		s.inFlight = inFlight
	}
}
