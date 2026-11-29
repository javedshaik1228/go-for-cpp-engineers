// Package merchant is payd's merchant directory: who a merchant is, how
// they authenticate, and where their webhooks go. Lookups are cached; the
// source of truth is behind the Source interface.
package merchant

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"example.com/payd/internal/cache"
)

// ID identifies a merchant, e.g. "m42".
type ID string

// Merchant is one merchant's settings. Treat values as read-only: they're
// shared through the cache.
type Merchant struct {
	ID            ID
	Name          string
	APIKeyHash    [32]byte // SHA-256 of the secret API key; the key itself is never stored
	WebhookURL    string
	WebhookSecret []byte
	FeeBPS        int64 // fee in basis points: 300 is 3%
}

var (
	ErrNotFound     = errors.New("merchant: not found")
	ErrUnauthorized = errors.New("merchant: invalid API key")
)

// HashKey returns the stored form of an API key. API keys are long random
// strings, so a plain SHA-256 is appropriate; passwords would need a slow
// KDF such as Argon2 instead.
func HashKey(apiKey string) [32]byte { return sha256.Sum256([]byte(apiKey)) }

// Source is the source of truth for merchants: a database, or MemSource.
type Source interface {
	ByID(ctx context.Context, id ID) (Merchant, error)
	ByKeyHash(ctx context.Context, hash [32]byte) (Merchant, error)
}

// MemSource is an in-memory Source, safe for concurrent use.
type MemSource struct {
	mu     sync.RWMutex
	byID   map[ID]Merchant
	byHash map[[32]byte]ID
}

// NewMemSource returns a source holding ms.
func NewMemSource(ms ...Merchant) *MemSource {
	s := &MemSource{byID: make(map[ID]Merchant), byHash: make(map[[32]byte]ID)}
	for _, m := range ms {
		s.Put(m)
	}
	return s
}

// Put adds or replaces a merchant.
func (s *MemSource) Put(m Merchant) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.byID[m.ID]; ok {
		delete(s.byHash, old.APIKeyHash)
	}
	s.byID[m.ID] = m
	s.byHash[m.APIKeyHash] = m.ID
}

func (s *MemSource) ByID(_ context.Context, id ID) (Merchant, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.byID[id]
	if !ok {
		return Merchant{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return m, nil
}

func (s *MemSource) ByKeyHash(_ context.Context, hash [32]byte) (Merchant, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.byHash[hash]
	if !ok {
		return Merchant{}, ErrNotFound
	}
	return s.byID[id], nil
}

// Directory caches a Source. Both lookups use a singleflight Loader, so a
// burst of requests from one merchant right after its entry expires costs
// one source query.
type Directory struct {
	byID  *cache.Loader[Merchant]
	byKey *cache.Loader[Merchant]
}

// NewDirectory caches up to size merchants for ttl, per lookup kind.
func NewDirectory(src Source, size int, ttl time.Duration) *Directory {
	return &Directory{
		byID: cache.NewLoader[Merchant](cache.NewLRU[string, Merchant](size, ttl, nil),
			func(ctx context.Context, key string) (Merchant, error) {
				return src.ByID(ctx, ID(key))
			}),
		byKey: cache.NewLoader[Merchant](cache.NewLRU[string, Merchant](size, ttl, nil),
			func(ctx context.Context, key string) (Merchant, error) {
				var h [32]byte
				if _, err := hex.Decode(h[:], []byte(key)); err != nil {
					return Merchant{}, err
				}
				return src.ByKeyHash(ctx, h)
			}),
	}
}

// Get returns the merchant with the given ID.
func (d *Directory) Get(ctx context.Context, id ID) (Merchant, error) {
	return d.byID.Get(ctx, string(id))
}

// Authenticate returns the merchant whose API key this is, or an error
// matching ErrUnauthorized.
func (d *Directory) Authenticate(ctx context.Context, apiKey string) (Merchant, error) {
	if apiKey == "" {
		return Merchant{}, ErrUnauthorized
	}
	h := HashKey(apiKey)
	m, err := d.byKey.Get(ctx, hex.EncodeToString(h[:]))
	if errors.Is(err, ErrNotFound) {
		return Merchant{}, ErrUnauthorized
	}
	if err != nil {
		return Merchant{}, fmt.Errorf("merchant: authenticate: %w", err)
	}
	// The lookup was by hash, so this compare is belt and braces; keep it
	// constant-time anyway so no code path compares secrets with ==.
	if subtle.ConstantTimeCompare(m.APIKeyHash[:], h[:]) != 1 {
		return Merchant{}, ErrUnauthorized
	}
	return m, nil
}

// Invalidate drops m from both caches, e.g. after an API key rotation.
func (d *Directory) Invalidate(m Merchant) {
	d.byID.Forget(string(m.ID))
	d.byKey.Forget(hex.EncodeToString(m.APIKeyHash[:]))
}
