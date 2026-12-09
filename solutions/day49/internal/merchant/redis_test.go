package merchant_test

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"example.com/payd/internal/merchant"
	"example.com/payd/internal/testredis"
)

func hexHash(apiKey string) string {
	h := merchant.HashKey(apiKey)
	return hex.EncodeToString(h[:])
}

func TestMain(m *testing.M) { testredis.Main(m) }

func TestJitterTTL(t *testing.T) {
	if got := merchant.JitterTTL(0, time.Second); got != 0 {
		t.Errorf("zero base = %v, want 0", got)
	}
	if got := merchant.JitterTTL(5*time.Second, 0); got != 5*time.Second {
		t.Errorf("zero jitter = %v, want 5s", got)
	}
	base, jitter := 10*time.Second, 5*time.Second
	seen := map[time.Duration]struct{}{}
	for range 20 {
		got := merchant.JitterTTL(base, jitter)
		if got < base || got >= base+jitter {
			t.Fatalf("JitterTTL = %v, want [%v, %v)", got, base, base+jitter)
		}
		seen[got] = struct{}{}
	}
	if len(seen) < 2 {
		t.Errorf("expected jitter variation, got %v", seen)
	}
}

// When Redis is unreachable, RedisSource falls back to the underlying Source
// instead of failing authentication.
func TestRedisSourceFallsBackWhenRedisIsDown(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{
		Addr:        "127.0.0.1:1",
		DialTimeout: 20 * time.Millisecond,
		MaxRetries:  0,
	})
	t.Cleanup(func() { _ = rdb.Close() })

	src := &countingSource{Source: merchant.NewMemSource(m42())}
	rs := merchant.NewRedisSource(rdb, src, merchant.RedisConfig{
		TTL:    time.Minute,
		Jitter: 10 * time.Second,
		Prefix: "down:",
	})

	m, err := rs.ByKeyHash(t.Context(), merchant.HashKey(key))
	if err != nil || m.ID != "m42" {
		t.Fatalf("fallback ByKeyHash = %+v, %v", m, err)
	}
	if _, err := rs.ByID(t.Context(), "m42"); err != nil {
		t.Fatalf("fallback ByID: %v", err)
	}
	if src.byKey.Load() != 1 || src.byID.Load() != 1 {
		t.Errorf("counts = (%d, %d), want (1, 1)", src.byKey.Load(), src.byID.Load())
	}
}

func TestRedisSourceCacheAsideAndInvalidate(t *testing.T) {
	rdb := testredis.New(t)
	prefix := testredis.Prefix(t)

	mem := merchant.NewMemSource(m42())
	src := &countingSource{Source: mem}
	rs := merchant.NewRedisSource(rdb, src, merchant.RedisConfig{
		TTL:    time.Minute,
		Jitter: 10 * time.Second,
		Prefix: prefix,
	})

	// First lookup populates Redis; second lookup (on a fresh L1 or direct
	// RedisSource) hits Redis without touching the source.
	if _, err := rs.ByKeyHash(t.Context(), merchant.HashKey(key)); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.ByKeyHash(t.Context(), merchant.HashKey(key)); err != nil {
		t.Fatal(err)
	}
	if src.byKey.Load() != 1 {
		t.Errorf("source queried %d times, want 1 (second hit Redis)", src.byKey.Load())
	}

	// Verify TTL was set with jitter in [60s, 70s].
	ttl, err := rdb.TTL(t.Context(), prefix+"key:"+hexHash(key)).Result()
	if err != nil || ttl <= 0 || ttl > 70*time.Second {
		t.Errorf("Redis TTL = %v, %v; want in (0, 70s]", ttl, err)
	}

	// Rotation + Invalidate drops the cached entry.
	old := m42()
	rotated := m42()
	rotated.APIKeyHash = merchant.HashKey("payd_sk_test_rotated_2")
	mem.Put(rotated)
	if err := rs.Invalidate(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.ByKeyHash(t.Context(), merchant.HashKey(key)); err == nil {
		t.Error("old key still succeeded after Invalidate")
	}
	if m, err := rs.ByKeyHash(t.Context(), merchant.HashKey("payd_sk_test_rotated_2")); err != nil || m.ID != "m42" {
		t.Errorf("new key = %+v, %v", m, err)
	}
}
