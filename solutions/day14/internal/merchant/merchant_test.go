package merchant_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/merchant"
)

const key = "payd_sk_test_9f3c1a7e5b2d4c6e8f0a1b3c5d7e9f11"

func m42() merchant.Merchant {
	return merchant.Merchant{
		ID: "m42", Name: "Example Shop", APIKeyHash: merchant.HashKey(key),
		WebhookURL: "http://127.0.0.1:9900/webhooks/payd", WebhookSecret: []byte("whsec_test"), FeeBPS: 300,
	}
}

// countingSource counts lookups that reach the source of truth.
type countingSource struct {
	merchant.Source
	byID, byKey atomic.Int32
}

func (c *countingSource) ByID(ctx context.Context, id merchant.ID) (merchant.Merchant, error) {
	c.byID.Add(1)
	return c.Source.ByID(ctx, id)
}

func (c *countingSource) ByKeyHash(ctx context.Context, h [32]byte) (merchant.Merchant, error) {
	c.byKey.Add(1)
	return c.Source.ByKeyHash(ctx, h)
}

func TestHashKey(t *testing.T) {
	if merchant.HashKey("a") == merchant.HashKey("b") {
		t.Error("different keys must hash differently")
	}
	if h := merchant.HashKey(key); h != merchant.HashKey(string([]byte(key))) {
		t.Error("HashKey must be deterministic")
	}
}

func TestAuthenticate(t *testing.T) {
	src := &countingSource{Source: merchant.NewMemSource(m42())}
	d := merchant.NewDirectory(src, 100, time.Minute)

	m, err := d.Authenticate(t.Context(), key)
	if err != nil || m.ID != "m42" || m.FeeBPS != 300 {
		t.Fatalf("Authenticate = %+v, %v", m, err)
	}
	for range 5 {
		if _, err := d.Authenticate(t.Context(), key); err != nil {
			t.Fatal(err)
		}
	}
	if n := src.byKey.Load(); n != 1 {
		t.Errorf("source queried %d times for one key, want 1 (cached)", n)
	}
	for _, bad := range []string{"", "payd_sk_test_wrong", key + "x"} {
		if _, err := d.Authenticate(t.Context(), bad); !errors.Is(err, merchant.ErrUnauthorized) {
			t.Errorf("Authenticate(%q): error = %v, want ErrUnauthorized", bad, err)
		}
	}
}

func TestGet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &countingSource{Source: merchant.NewMemSource(m42())}
		d := merchant.NewDirectory(src, 100, time.Minute)

		for range 3 {
			if m, err := d.Get(t.Context(), "m42"); err != nil || m.Name != "Example Shop" {
				t.Fatalf("Get = %+v, %v", m, err)
			}
		}
		if src.byID.Load() != 1 {
			t.Errorf("source queried %d times, want 1", src.byID.Load())
		}
		time.Sleep(time.Minute)
		if _, err := d.Get(t.Context(), "m42"); err != nil || src.byID.Load() != 2 {
			t.Errorf("after the TTL want one refetch (queries = %d, err %v)", src.byID.Load(), err)
		}
		if _, err := d.Get(t.Context(), "nope"); !errors.Is(err, merchant.ErrNotFound) {
			t.Errorf("Get(nope): error = %v, want ErrNotFound", err)
		}
	})
}

func TestInvalidateAfterKeyRotation(t *testing.T) {
	mem := merchant.NewMemSource(m42())
	d := merchant.NewDirectory(mem, 100, time.Hour)
	old := m42()
	if _, err := d.Authenticate(t.Context(), key); err != nil {
		t.Fatal(err)
	}

	rotated := m42()
	rotated.APIKeyHash = merchant.HashKey("payd_sk_test_rotated")
	mem.Put(rotated)
	d.Invalidate(old)

	if _, err := d.Authenticate(t.Context(), key); !errors.Is(err, merchant.ErrUnauthorized) {
		t.Errorf("old key after rotation: error = %v, want ErrUnauthorized", err)
	}
	if m, err := d.Authenticate(t.Context(), "payd_sk_test_rotated"); err != nil || m.ID != "m42" {
		t.Errorf("new key: %+v, %v", m, err)
	}
}
