// Package testredis gives tests a Redis client backed either by
// TEST_REDIS_URL (for example from `make deps-up`) or by a throwaway
// Redis container on Podman when built with -tags=integration.
package testredis

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// startContainer is set by container.go in -tags=integration builds.
var startContainer func(context.Context) (url string, stop func(), err error)

var (
	setupOnce sync.Once
	setupErr  error
	skipMsg   string
	redisURL  string
	stopFn    func()
)

// Main runs the package's tests and stops the Redis container if testredis
// started one.
func Main(m *testing.M) {
	code := m.Run()
	if stopFn != nil {
		stopFn()
	}
	os.Exit(code)
}

// URL returns the Redis URL or skips the test when no Redis is configured.
func URL(t testing.TB) string {
	t.Helper()
	if testing.Short() {
		t.Skip("testredis: skipped in -short mode")
	}
	setupOnce.Do(setup)
	if skipMsg != "" {
		t.Skip(skipMsg)
	}
	if setupErr != nil {
		t.Fatalf("testredis: %v", setupErr)
	}
	return redisURL
}

// New returns a connected *redis.Client closed when the test ends.
// Pair it with Prefix(t) so parallel tests never share key names.
func New(t testing.TB) *redis.Client {
	t.Helper()
	opts, err := redis.ParseURL(URL(t))
	if err != nil {
		t.Fatalf("testredis: %v", err)
	}
	client := redis.NewClient(opts)
	if err := client.Ping(t.Context()).Err(); err != nil {
		_ = client.Close()
		t.Fatalf("testredis: ping: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// Prefix returns a unique key prefix per test so parallel tests stay isolated
// on one shared Redis instance.
func Prefix(t testing.TB) string {
	t.Helper()
	return "t_" + rand.Text()[:12] + ":"
}

func setup() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	redisURL = os.Getenv("TEST_REDIS_URL")
	if redisURL == "" {
		if startContainer == nil {
			skipMsg = "testredis: set TEST_REDIS_URL (see `make deps-up`) or run with -tags=integration"
			return
		}
		redisURL, stopFn, setupErr = startContainer(ctx)
		if setupErr != nil {
			return
		}
	}

	u, err := url.Parse(redisURL)
	if err != nil || (u.Scheme != "redis" && u.Scheme != "rediss") {
		setupErr = errors.New("TEST_REDIS_URL must be a redis:// URL")
		return
	}
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		setupErr = fmt.Errorf("parse TEST_REDIS_URL: %w", err)
	} else {
		c := redis.NewClient(opts)
		defer func() { _ = c.Close() }()
		if err := c.Ping(ctx).Err(); err != nil {
			setupErr = fmt.Errorf("ping redis: %w", err)
		}
	}
}
