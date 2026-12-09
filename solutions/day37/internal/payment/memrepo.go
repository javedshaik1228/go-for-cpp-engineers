package payment

import (
	"context"
	"fmt"
	"maps"
	"sync"
)

// MemRepository is an in-memory Repository, safe for concurrent use. It
// stores copies, so callers can't change stored payments by accident.
type MemRepository struct {
	mu sync.RWMutex
	m  map[string]Payment
}

var _ Repository = (*MemRepository)(nil)

func NewMemRepository() *MemRepository {
	return &MemRepository{m: make(map[string]Payment)}
}

func (r *MemRepository) Create(_ context.Context, p *Payment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.m[p.ID]; ok {
		return fmt.Errorf("%w: %s", ErrExists, p.ID)
	}
	p.Version = 1
	r.m[p.ID] = *p
	return nil
}

func (r *MemRepository) Get(_ context.Context, merchantID, id string) (*Payment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.m[id]
	if !ok || p.MerchantID != merchantID {
		// Same error for "doesn't exist" and "belongs to someone else", so
		// IDs can't be probed.
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return &p, nil
}

// Update is a compare-and-swap on Version: it fails with ErrConflict if
// the stored payment changed since p was read.
func (r *MemRepository) Update(_ context.Context, p *Payment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.m[p.ID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, p.ID)
	}
	if cur.Version != p.Version {
		return fmt.Errorf("%w: %s is at version %d, update was based on %d", ErrConflict, p.ID, cur.Version, p.Version)
	}
	p.Version++
	r.m[p.ID] = *p
	return nil
}

// Snapshot captures the repository's current map and returns a restore
// function that rolls back subsequent mutations.
func (r *MemRepository) Snapshot() func() {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m := maps.Clone(r.m)
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.m = m
	}
}
