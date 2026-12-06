package outbox_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"example.com/payd/internal/broker"
	"example.com/payd/internal/outbox"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestRelayPublishesAndRetriesOnFailure(t *testing.T) {
	s := outbox.NewMemStore()
	b := broker.New(broker.Config{Partitions: 4})
	defer func() { _ = b.Close() }()

	if err := s.Append(t.Context(), outbox.Message{
		ID: "evt_1", Topic: "payment.events", Key: "m42", EventType: "payment.captured", Payload: []byte(`{"id":"evt_1"}`),
	}); err != nil {
		t.Fatal(err)
	}

	// Failing publish leaves the row unpublished so the next drain retries it.
	boom := errors.New("broker blip")
	if _, err := s.Drain(t.Context(), 10, func(context.Context, []outbox.Message) error {
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("failed drain err = %v, want boom", err)
	}
	if pend, _ := s.Pending(t.Context()); pend != 1 {
		t.Fatalf("pending after failed drain = %d, want 1", pend)
	}

	c := b.Join("webhooks", "payment.events")
	defer func() { _ = c.Close() }()

	relay := outbox.NewRelay(s, b, slog.New(slog.NewTextHandler(io.Discard, nil)))
	n, err := relay.DrainOnce(t.Context())
	if err != nil || n != 1 {
		t.Fatalf("DrainOnce = (%d, %v), want (1, nil)", n, err)
	}
	if pend, _ := s.Pending(t.Context()); pend != 0 {
		t.Errorf("pending after DrainOnce = %d, want 0", pend)
	}

	d, err := c.Poll(t.Context())
	if err != nil || string(d.Value) != `{"id":"evt_1"}` {
		t.Fatalf("Poll = (%+v, %v)", d, err)
	}
	d.Ack()
}

func TestConcurrentRelaysDoNotDuplicate(t *testing.T) {
	s := outbox.NewMemStore()
	const total = 20
	for i := range total {
		if err := s.Append(t.Context(), outbox.Message{
			ID: fmt.Sprintf("evt_%02d", i), Topic: "payment.events", Key: "m42",
			EventType: "payment.captured", Payload: fmt.Appendf(nil, `{"i":%d}`, i),
		}); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				n, err := s.Drain(t.Context(), 3, func(_ context.Context, msgs []outbox.Message) error {
					time.Sleep(2 * time.Millisecond)
					mu.Lock()
					for _, m := range msgs {
						seen[m.ID]++
					}
					mu.Unlock()
					return nil
				})
				if err != nil {
					t.Error(err)
					return
				}
				if n == 0 {
					return
				}
			}
		})
	}
	wg.Wait()
	if len(seen) != total {
		t.Fatalf("published %d distinct events, want %d", len(seen), total)
	}
	for id, count := range seen {
		if count != 1 {
			t.Errorf("%s published %d times across concurrent relays, want 1", id, count)
		}
	}
}
