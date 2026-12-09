package idempotency

import (
	"bytes"
	"context"
	"fmt"
	"sync"
)

type keyPair struct {
	merchantID string
	key        string
}

// MemStore is an in-memory Store, safe for concurrent use. It stores copies
// of response bodies so callers can't mutate stored records.
type MemStore struct {
	cfg Config
	mu  sync.Mutex
	m   map[keyPair]Record
}

var _ Store = (*MemStore)(nil)

// NewMemStore returns an empty in-memory idempotency store.
func NewMemStore(cfg ...Config) *MemStore {
	var c Config
	if len(cfg) > 0 {
		c = cfg[0]
	}
	return &MemStore{cfg: c, m: make(map[keyPair]Record)}
}

func (s *MemStore) Acquire(_ context.Context, merchantID, key string, fp [32]byte) (Record, bool, error) {
	if merchantID == "" || key == "" || len(key) > MaxKeyBytes {
		return Record{}, false, ErrInvalidKey
	}
	now := s.cfg.now()
	k := keyPair{merchantID: merchantID, key: key}

	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.m[k]
	if !ok {
		rec = Record{
			MerchantID:    merchantID,
			Key:           key,
			Fingerprint:   fp,
			RecoveryPoint: PointStarted,
			InFlight:      true,
			LockedAt:      now,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		s.m[k] = rec
		return cloneRecord(rec), false, nil
	}
	if rec.Fingerprint != fp {
		return Record{}, false, ErrKeyMismatch
	}
	if rec.Response != nil {
		return cloneRecord(rec), true, nil
	}
	if rec.InFlight && now.Sub(rec.LockedAt) < s.cfg.lockTimeout() {
		return Record{}, false, ErrInFlight
	}
	rec.InFlight = true
	rec.LockedAt = now
	rec.UpdatedAt = now
	s.m[k] = rec
	return cloneRecord(rec), false, nil
}

func (s *MemStore) Checkpoint(_ context.Context, merchantID, key string, point Point, paymentID, acquirer string) error {
	now := s.cfg.now()
	k := keyPair{merchantID: merchantID, key: key}

	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.m[k]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	rec.RecoveryPoint = point
	if paymentID != "" {
		rec.PaymentID = paymentID
	}
	switch {
	case point == PointCreated:
		rec.Acquirer = ""
	case acquirer != "":
		rec.Acquirer = acquirer
	}
	rec.UpdatedAt = now
	s.m[k] = rec
	return nil
}

func (s *MemStore) Complete(_ context.Context, merchantID, key string, resp Response) error {
	now := s.cfg.now()
	k := keyPair{merchantID: merchantID, key: key}

	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.m[k]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	cp := Response{
		Status:   resp.Status,
		Location: resp.Location,
		Body:     bytes.Clone(resp.Body),
	}
	rec.RecoveryPoint = PointCompleted
	rec.Response = &cp
	rec.InFlight = false
	rec.UpdatedAt = now
	s.m[k] = rec
	return nil
}

func (s *MemStore) Release(_ context.Context, merchantID, key string) error {
	now := s.cfg.now()
	k := keyPair{merchantID: merchantID, key: key}

	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.m[k]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	rec.InFlight = false
	rec.UpdatedAt = now
	s.m[k] = rec
	return nil
}

func cloneRecord(r Record) Record {
	if r.Response != nil {
		cp := *r.Response
		cp.Body = bytes.Clone(cp.Body)
		r.Response = &cp
	}
	return r
}
