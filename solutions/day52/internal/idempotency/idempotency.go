// Package idempotency stores Idempotency-Key records, request fingerprints,
// recovery points and completed HTTP responses so retried writes neither
// charge twice nor lose in-progress work after a crash.
package idempotency

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"
)

var (
	// ErrInFlight means another request with the same key is still running.
	ErrInFlight = errors.New("idempotency: request in flight")
	// ErrKeyMismatch means the key was already used for a different request.
	ErrKeyMismatch = errors.New("idempotency: key reused with different request")
	// ErrNotFound means no record exists for (merchantID, key).
	ErrNotFound = errors.New("idempotency: key not found")
	// ErrInvalidKey means the key is empty or exceeds MaxKeyBytes.
	ErrInvalidKey = errors.New("idempotency: invalid key")
)

// MaxKeyBytes caps Idempotency-Key header length.
const MaxKeyBytes = 255

// DefaultLockTimeout is how long an incomplete in-flight lock holds before a
// retry assumes the previous worker crashed and takes over.
const DefaultLockTimeout = 30 * time.Second

// Point names a durable checkpoint along a write request.
type Point string

const (
	PointStarted     Point = "started"
	PointCreated     Point = "created"
	PointAuthorizing Point = "authorizing"
	PointAuthorized  Point = "authorized"
	PointCompleted   Point = "completed"
)

// Response is the stored HTTP answer replayed on a matching retry.
type Response struct {
	Status   int
	Location string
	Body     []byte
}

// Record is one idempotency entry scoped by (MerchantID, Key).
type Record struct {
	MerchantID    string
	Key           string
	Fingerprint   [32]byte
	RecoveryPoint Point
	PaymentID     string
	Acquirer      string
	Response      *Response // non-nil when completed
	InFlight      bool
	LockedAt      time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Config configures a Store. Zero fields take defaults.
type Config struct {
	LockTimeout time.Duration
	Now         func() time.Time
}

func (c Config) lockTimeout() time.Duration {
	if c.LockTimeout > 0 {
		return c.LockTimeout
	}
	return DefaultLockTimeout
}

func (c Config) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Fingerprint returns the SHA-256 digest of method, path and body. Null bytes
// separate method and path from body so boundaries can't collide.
func Fingerprint(method, path string, body []byte) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(method))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(path))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(body)
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

// Store persists idempotency keys and recovery points. MemStore implements it
// in memory and pgstore.Idempotency in Postgres.
type Store interface {
	// Acquire claims (merchantID, key) for fp.
	//   - New key: inserts PointStarted with InFlight=true and returns (rec, false, nil).
	//   - Completed key with matching fp: returns (rec, true, nil) for replay.
	//   - Matching fp, currently locked and fresh: returns ErrInFlight (409).
	//   - Matching fp, incomplete and released or stale: reacquires lock and returns (rec, false, nil) to resume.
	//   - Different fp: returns ErrKeyMismatch (422).
	Acquire(ctx context.Context, merchantID, key string, fp [32]byte) (Record, bool, error)

	// Checkpoint updates the recovery point, payment/resource ID, and acquirer
	// while keeping non-empty prior paymentID/acquirer values intact.
	Checkpoint(ctx context.Context, merchantID, key string, point Point, paymentID, acquirer string) error

	// Complete stores the final HTTP response, sets PointCompleted, and clears
	// the in-flight lock.
	Complete(ctx context.Context, merchantID, key string, resp Response) error

	// Release clears the in-flight lock without completing, keeping the latest
	// recovery point, payment ID and acquirer so the next retry resumes.
	Release(ctx context.Context, merchantID, key string) error
}
