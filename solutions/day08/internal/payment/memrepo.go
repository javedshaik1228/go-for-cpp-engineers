package payment

import (
	"context"
	"fmt"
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
		return fmt.Errorf("payment: %s already exists", p.ID)
	}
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

func (r *MemRepository) Update(_ context.Context, p *Payment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.m[p.ID]; !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, p.ID)
	}
	r.m[p.ID] = *p
	return nil
}
