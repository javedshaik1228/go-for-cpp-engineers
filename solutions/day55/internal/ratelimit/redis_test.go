package ratelimit_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/ratelimit"
	"example.com/payd/internal/testredis"
)

func TestMain(m *testing.M) { testredis.Main(m) }

// These run against a real Redis: set TEST_REDIS_URL (make deps-up) or use
// -tags=integration with Podman. Without one they skip.

func TestRedisReplicasShareOneBucket(t *testing.T) {
	rdb := testredis.New(t)
	prefix := testredis.Prefix(t)
	ctx := t.Context()
	// Three replicas, one Redis: together they get the burst once.
	replicas := []*ratelimit.Redis{
		ratelimit.NewRedis(rdb, prefix, 1, 5),
		ratelimit.NewRedis(rdb, prefix, 1, 5),
		ratelimit.NewRedis(rdb, prefix, 1, 5),
	}
	allowed := 0
	for i := range 15 {
		ok, _, err := replicas[i%3].Allow(ctx, "m_1")
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			allowed++
		}
	}
	if allowed != 5 {
		t.Fatalf("3 replicas allowed %d requests, want the burst of 5 in total", allowed)
	}
	ok, retry, err := replicas[0].Allow(ctx, "m_1")
	if err != nil || ok {
		t.Fatalf("the bucket is empty: ok=%v err=%v", ok, err)
	}
	if retry <= 0 || retry > time.Second {
		t.Fatalf("retry after %v, want up to 1s at 1/s", retry)
	}
	if ok, _, _ := replicas[1].Allow(ctx, "m_2"); !ok {
		t.Fatal("another merchant has its own bucket")
	}
}

func TestRedisRefillsOverTime(t *testing.T) {
	rdb := testredis.New(t)
	l := ratelimit.NewRedis(rdb, testredis.Prefix(t), 20, 1) // one every 50ms
	ctx := t.Context()
	if ok, _, _ := l.Allow(ctx, "m_1"); !ok {
		t.Fatal("the first request is allowed")
	}
	ok, retry, err := l.Allow(ctx, "m_1")
	if err != nil || ok {
		t.Fatalf("second request at once: ok=%v err=%v", ok, err)
	}
	time.Sleep(retry + 10*time.Millisecond) // real Redis keeps real time
	if ok, _, _ := l.Allow(ctx, "m_1"); !ok {
		t.Fatalf("still refused %v later", retry)
	}
}

func TestRedisUnderConcurrentReplicas(t *testing.T) {
	rdb := testredis.New(t)
	prefix := testredis.Prefix(t)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 4 {
		l := ratelimit.NewRedis(rdb, prefix, 0.001, 50)
		wg.Go(func() {
			for range 40 {
				if ok, _, err := l.Allow(t.Context(), "m_1"); err == nil && ok {
					allowed.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if got := allowed.Load(); got != 50 {
		t.Fatalf("160 concurrent requests allowed %d, want exactly 50: the script must be atomic", got)
	}
}

// fakeRemote answers with a fixed result, or fails.
type fakeRemote struct {
	ok    bool
	err   error
	calls atomic.Int32
	sawDL atomic.Bool
}

func (f *fakeRemote) Allow(ctx context.Context, _ string) (bool, time.Duration, error) {
	f.calls.Add(1)
	_, has := ctx.Deadline()
	f.sawDL.Store(has)
	return f.ok, time.Second, f.err
}

func TestDistributedUsesTheSharedLimiter(t *testing.T) {
	remote := &fakeRemote{ok: false}
	d := &ratelimit.Distributed{Remote: remote, Local: ratelimit.New(1000, 1000)}
	ok, retry := d.Allow("m_1")
	if ok || retry != time.Second {
		t.Fatalf("Allow = %v, %v; want the remote's refusal", ok, retry)
	}
	if !remote.sawDL.Load() {
		t.Fatal("calls to the remote must carry a deadline")
	}
	if d.Fallbacks() != 0 {
		t.Fatal("no fallback while the remote answers")
	}
}

func TestDistributedFallsBackToTheLocalShare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		remote := &fakeRemote{err: errors.New("redis: connection refused")}
		// The merchant's limit is burst 6 across 3 replicas: 2 each.
		d := &ratelimit.Distributed{Remote: remote, Local: ratelimit.New(1, 2)}
		allowed := 0
		for range 10 {
			if ok, _ := d.Allow("m_1"); ok {
				allowed++
			}
		}
		if allowed != 2 {
			t.Fatalf("with Redis down this replica allowed %d, want its share of 2", allowed)
		}
		if d.Fallbacks() != 10 {
			t.Fatalf("Fallbacks = %d, want 10", d.Fallbacks())
		}
	})
}
