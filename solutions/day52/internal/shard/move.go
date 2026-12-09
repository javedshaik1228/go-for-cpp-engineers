package shard

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// Store is one node's copy of a shard. MemStore is the in-memory one.
type Store interface {
	Get(key string) (string, bool)
	Put(key, value string)
	// PutIfAbsent writes key only if it has no value yet, and reports
	// whether it wrote.
	PutIfAbsent(key, value string) bool
	// Keys returns the keys present now, sorted.
	Keys() []string
}

// MemStore is a Store in a map, safe for concurrent use.
type MemStore struct {
	mu   sync.RWMutex
	data map[string]string
}

// NewMemStore returns an empty store.
func NewMemStore() *MemStore { return &MemStore{data: make(map[string]string)} }

func (s *MemStore) Get(key string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.data[key]
	return v, ok
}

func (s *MemStore) Put(key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = value
}

func (s *MemStore) PutIfAbsent(key, value string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data[key]; ok {
		return false
	}
	s.data[key] = value
	return true
}

func (s *MemStore) Keys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.data))
	for k := range s.data {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Phase is where a Move stands.
type Phase int

const (
	Serving Phase = iota // the old node serves everything
	Copying              // writes go to both; the old node serves reads
	Moved                // the new node serves everything
)

func (p Phase) String() string {
	return [...]string{"serving", "copying", "moved"}[p]
}

// ErrNotCopied is returned by Cutover before Copy has finished.
var ErrNotCopied = errors.New("shard: cutover before the copy finished")

// Move hands a shard from one node to another while it keeps serving:
//
//  1. Copy turns on dual writes, then copies every existing key across.
//     The copy uses PutIfAbsent, so it never overwrites a newer value that
//     a dual write already put on the new node.
//  2. Cutover switches reads and writes to the new node, which by then has
//     every key and every write made since the copy began.
//
// Move is safe for concurrent use.
type Move struct {
	from, to Store

	mu     sync.RWMutex // write lock: phase changes and dual writes
	phase  Phase
	copied bool
}

// NewMove prepares moving a shard from one store to another.
func NewMove(from, to Store) *Move { return &Move{from: from, to: to} }

// Phase returns the move's phase.
func (m *Move) Phase() Phase {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.phase
}

// Get reads key from whichever node serves reads now.
func (m *Move) Get(key string) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.phase == Moved {
		return m.to.Get(key)
	}
	return m.from.Get(key)
}

// Put writes key. While copying it writes both nodes under one lock, so two
// writers to the same key can't leave the nodes holding different values.
func (m *Move) Put(key, value string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.phase {
	case Serving:
		m.from.Put(key, value)
	case Copying:
		m.from.Put(key, value)
		m.to.Put(key, value)
	case Moved:
		m.to.Put(key, value)
	}
}

// Copy starts dual writes and copies every key that existed before them.
// It returns how many keys it copied (keys a dual write got to first are
// skipped). If ctx ends, the copy stops and Copy can be called again.
func (m *Move) Copy(ctx context.Context) (int, error) {
	m.mu.Lock()
	if m.phase == Serving {
		m.phase = Copying
	}
	phase := m.phase
	m.mu.Unlock()
	if phase == Moved {
		return 0, nil
	}

	n := 0
	for _, k := range m.from.Keys() {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		if v, ok := m.from.Get(k); ok && m.to.PutIfAbsent(k, v) {
			n++
		}
	}
	m.mu.Lock()
	m.copied = true
	m.mu.Unlock()
	return n, nil
}

// Cutover moves reads and writes to the new node.
func (m *Move) Cutover() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.copied {
		return ErrNotCopied
	}
	m.phase = Moved
	return nil
}
