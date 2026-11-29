package merchant

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisConfig configures RedisSource.
type RedisConfig struct {
	TTL    time.Duration // base TTL; <= 0 disables expiry
	Jitter time.Duration // random duration in [0, Jitter) added to TTL
	Prefix string        // key prefix; defaults to "payd:merchant:"
	Logger *slog.Logger  // optional: logs cache errors before falling back to Source
}

// RedisSource wraps a Source with a cache-aside layer in Redis. If Redis is
// unavailable, lookups fall back to the underlying source: Redis is a cache,
// never the source of truth.
type RedisSource struct {
	rdb    redis.UniversalClient
	next   Source
	ttl    time.Duration
	jitter time.Duration
	prefix string
	log    *slog.Logger
}

var _ Source = (*RedisSource)(nil)

// NewRedisSource wraps next with Redis cache-aside lookups.
func NewRedisSource(rdb redis.UniversalClient, next Source, cfg RedisConfig) *RedisSource {
	prefix := cfg.Prefix
	if prefix == "" {
		prefix = "payd:merchant:"
	}
	return &RedisSource{
		rdb:    rdb,
		next:   next,
		ttl:    cfg.TTL,
		jitter: cfg.Jitter,
		prefix: prefix,
		log:    cfg.Logger,
	}
}

type cachedMerchant struct {
	ID            ID     `json:"id"`
	Name          string `json:"name"`
	APIKeyHash    string `json:"api_key_hash"`
	WebhookURL    string `json:"webhook_url"`
	WebhookSecret []byte `json:"webhook_secret,omitempty"`
	FeeBPS        int64  `json:"fee_bps"`
}

func encodeMerchant(m Merchant) ([]byte, error) {
	return json.Marshal(cachedMerchant{
		ID:            m.ID,
		Name:          m.Name,
		APIKeyHash:    hex.EncodeToString(m.APIKeyHash[:]),
		WebhookURL:    m.WebhookURL,
		WebhookSecret: m.WebhookSecret,
		FeeBPS:        m.FeeBPS,
	})
}

func decodeMerchant(b []byte) (Merchant, error) {
	var cm cachedMerchant
	if err := json.Unmarshal(b, &cm); err != nil {
		return Merchant{}, err
	}
	var h [32]byte
	raw, err := hex.DecodeString(cm.APIKeyHash)
	if err != nil || len(raw) != len(h) {
		return Merchant{}, errors.New("merchant: corrupt cached key hash")
	}
	copy(h[:], raw)
	return Merchant{
		ID:            cm.ID,
		Name:          cm.Name,
		APIKeyHash:    h,
		WebhookURL:    cm.WebhookURL,
		WebhookSecret: cm.WebhookSecret,
		FeeBPS:        cm.FeeBPS,
	}, nil
}

// JitterTTL returns base plus a uniform random offset in [0, jitter), so keys
// loaded together don't all expire at the same instant.
func JitterTTL(base, jitter time.Duration) time.Duration {
	if base <= 0 {
		return 0
	}
	if jitter <= 0 {
		return base
	}
	return base + time.Duration(rand.Int64N(int64(jitter)))
}

func (s *RedisSource) ByID(ctx context.Context, id ID) (Merchant, error) {
	key := s.prefix + "id:" + string(id)
	if m, ok := s.get(ctx, key); ok {
		return m, nil
	}
	m, err := s.next.ByID(ctx, id)
	if err != nil {
		return Merchant{}, err
	}
	s.set(ctx, key, m)
	return m, nil
}

func (s *RedisSource) ByKeyHash(ctx context.Context, hash [32]byte) (Merchant, error) {
	key := s.prefix + "key:" + hex.EncodeToString(hash[:])
	if m, ok := s.get(ctx, key); ok {
		return m, nil
	}
	m, err := s.next.ByKeyHash(ctx, hash)
	if err != nil {
		return Merchant{}, err
	}
	s.set(ctx, key, m)
	return m, nil
}

// Invalidate removes m's ID and key-hash entries from Redis (e.g. after key
// rotation).
func (s *RedisSource) Invalidate(ctx context.Context, m Merchant) error {
	keys := []string{
		s.prefix + "id:" + string(m.ID),
		s.prefix + "key:" + hex.EncodeToString(m.APIKeyHash[:]),
	}
	return s.rdb.Del(ctx, keys...).Err()
}

func (s *RedisSource) get(ctx context.Context, key string) (Merchant, bool) {
	b, err := s.rdb.Get(ctx, key).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) && s.log != nil {
			s.log.WarnContext(ctx, "redis merchant get failed", "key", key, "error", err)
		}
		return Merchant{}, false
	}
	m, err := decodeMerchant(b)
	if err != nil {
		if s.log != nil {
			s.log.WarnContext(ctx, "redis merchant decode failed", "key", key, "error", err)
		}
		return Merchant{}, false
	}
	return m, true
}

func (s *RedisSource) set(ctx context.Context, key string, m Merchant) {
	b, err := encodeMerchant(m)
	if err != nil {
		return
	}
	if err := s.rdb.Set(ctx, key, b, JitterTTL(s.ttl, s.jitter)).Err(); err != nil && s.log != nil {
		s.log.WarnContext(ctx, "redis merchant set failed", "key", key, "error", err)
	}
}
