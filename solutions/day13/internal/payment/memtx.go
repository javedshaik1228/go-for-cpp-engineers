package payment

import (
	"context"
	"sync"

	"example.com/payd/internal/ledger"
	"example.com/payd/internal/outbox"
)

type snapshotter interface {
	Snapshot() func()
}

// MemTransactor serializes writes over in-memory ledger, payment, and outbox
// stores and restores snapshots on error so partial writes roll back.
type MemTransactor struct {
	mu       sync.Mutex
	ledger   ledger.Store
	payments Repository
	outbox   outbox.Store
}

var _ Transactor = (*MemTransactor)(nil)

func NewMemTransactor(l ledger.Store, p Repository, ob outbox.Store) *MemTransactor {
	return &MemTransactor{ledger: l, payments: p, outbox: ob}
}

func (m *MemTransactor) Run(_ context.Context, fn func(ledger.Store, Repository, outbox.Store) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var rollbacks []func()
	for _, s := range []any{m.ledger, m.payments, m.outbox} {
		if sn, ok := s.(snapshotter); ok {
			rollbacks = append(rollbacks, sn.Snapshot())
		}
	}
	if err := fn(m.ledger, m.payments, m.outbox); err != nil {
		for i := len(rollbacks) - 1; i >= 0; i-- {
			rollbacks[i]()
		}
		return err
	}
	return nil
}
