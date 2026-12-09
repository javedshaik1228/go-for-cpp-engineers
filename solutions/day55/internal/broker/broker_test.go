package broker_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/goleak"

	"example.com/payd/internal/broker"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestOrderingPerKey(t *testing.T) {
	b := broker.New(broker.Config{Partitions: 4})
	defer func() { _ = b.Close() }()

	c := b.Join("g1", "events")
	defer func() { _ = c.Close() }()

	for i := range 20 {
		if _, _, err := b.Publish(t.Context(), "events", "m42", fmt.Appendf(nil, "msg-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 20 {
		d, err := c.Poll(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got, want := string(d.Value), fmt.Sprintf("msg-%d", i); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		d.Ack()
	}
}

func TestConsumerGroupsAndPartitionSharing(t *testing.T) {
	b := broker.New(broker.Config{Partitions: 4})
	defer func() { _ = b.Close() }()

	g1a := b.Join("webhooks", "events")
	g1b := b.Join("webhooks", "events")
	g2 := b.Join("audit", "events")
	defer func() { _ = g1a.Close(); _ = g1b.Close(); _ = g2.Close() }()

	const total = 16
	for i := range total {
		key := fmt.Sprintf("m%d", i)
		if _, _, err := b.Publish(t.Context(), "events", key, []byte(key)); err != nil {
			t.Fatal(err)
		}
	}

	// Group "webhooks" splits partitions across g1a and g1b: total received == 16.
	var mu sync.Mutex
	seen := map[string]int{}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	for _, c := range []*broker.Consumer{g1a, g1b} {
		wg.Go(func() {
			for {
				d, err := c.Poll(ctx)
				if err != nil {
					return
				}
				mu.Lock()
				seen[string(d.Value)]++
				done := len(seen) == total
				mu.Unlock()
				d.Ack()
				if done {
					cancel()
					return
				}
			}
		})
	}
	wg.Wait()
	if len(seen) != total {
		t.Fatalf("webhooks group saw %d messages, want %d", len(seen), total)
	}
	for k, count := range seen {
		if count != 1 {
			t.Errorf("message %q delivered %d times in one group", k, count)
		}
	}

	// Independent group "audit" also receives all 16 messages.
	for range total {
		d, err := g2.Poll(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		d.Ack()
	}
}

func TestNackAndAckTimeoutRedeliver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := broker.New(broker.Config{Partitions: 1, AckTimeout: 5 * time.Second})
		defer func() { _ = b.Close() }()

		c := b.Join("g1", "events")
		defer func() { _ = c.Close() }()

		if _, _, err := b.Publish(t.Context(), "events", "m42", []byte("evt_1")); err != nil {
			t.Fatal(err)
		}

		// First delivery: explicit Nack triggers immediate redelivery.
		d1, err := c.Poll(t.Context())
		if err != nil || d1.Attempt != 1 {
			t.Fatalf("d1 = (%+v, %v), want Attempt=1", d1, err)
		}
		d1.Nack()

		// Second delivery: caller forgets to Ack -> AckTimeout redelivers.
		d2, err := c.Poll(t.Context())
		if err != nil || d2.Attempt != 2 {
			t.Fatalf("d2 = (%+v, %v), want Attempt=2", d2, err)
		}

		// Third delivery happens only after 5s fake time advances.
		d3, err := c.Poll(t.Context())
		if err != nil || d3.Attempt != 3 {
			t.Fatalf("d3 = (%+v, %v), want Attempt=3", d3, err)
		}
		d3.Ack()
	})
}

func TestConsumerCloseRedeliversToSibling(t *testing.T) {
	b := broker.New(broker.Config{Partitions: 1, AckTimeout: time.Hour})
	defer func() { _ = b.Close() }()

	c1 := b.Join("g1", "events")
	if _, _, err := b.Publish(t.Context(), "events", "m42", []byte("evt_1")); err != nil {
		t.Fatal(err)
	}
	d1, err := c1.Poll(t.Context())
	if err != nil || string(d1.Value) != "evt_1" {
		t.Fatalf("c1.Poll = (%+v, %v)", d1, err)
	}

	c2 := b.Join("g1", "events")
	defer func() { _ = c2.Close() }()
	// c1 dies before Ack: c2 inherits partition 0 and gets evt_1.
	_ = c1.Close()

	d2, err := c2.Poll(t.Context())
	if err != nil || string(d2.Value) != "evt_1" || d2.Attempt != 2 {
		t.Fatalf("c2.Poll = (%+v, %v), want evt_1 attempt 2", d2, err)
	}
	d2.Ack()
}

func TestBoundedPartitionReturnsErrFullAndReclaimsAfterAck(t *testing.T) {
	b := broker.New(broker.Config{Partitions: 1, Capacity: 2})
	defer func() { _ = b.Close() }()
	c := b.Join("g1", "events")
	defer func() { _ = c.Close() }()

	for i := range 2 {
		if _, _, err := b.Publish(t.Context(), "events", "k", fmt.Appendf(nil, "m%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := b.Publish(t.Context(), "events", "k", []byte("overflow")); !errors.Is(err, broker.ErrFull) {
		t.Fatalf("3rd publish err = %v, want ErrFull", err)
	}

	// Ack one message: compaction frees a slot for the next publish.
	d, err := c.Poll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	d.Ack()

	if _, _, err := b.Publish(t.Context(), "events", "k", []byte("m2")); err != nil {
		t.Errorf("publish after ack: %v", err)
	}
}
