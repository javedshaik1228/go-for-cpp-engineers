package webhook_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"go.uber.org/goleak"

	"example.com/payd/internal/broker"
	"example.com/payd/internal/webhook"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestEnqueuerDeduplicatesRedeliveries(t *testing.T) {
	b := broker.New(broker.Config{Partitions: 4})
	defer func() { _ = b.Close() }()

	store := webhook.NewMemStore()
	enq := &webhook.Enqueuer{Store: store}

	env := webhook.EventEnvelope{
		ID:        "evt_1",
		Type:      "payment.captured",
		CreatedAt: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
		Data:      json.RawMessage(`{"id":"pay_1"}`),
	}
	raw, _ := json.Marshal(env)
	if _, _, err := b.Publish(t.Context(), "payment.events", "m42", raw); err != nil {
		t.Fatal(err)
	}

	// Simulate consumer 1 processing the message and crashing before Ack:
	// Handle succeeds, then c1 closes without Ack so c2 receives a redelivery.
	c1 := b.Join("webhook-enqueuer", "payment.events")
	d1, err := c1.Poll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := enq.Handle(t.Context(), d1.Key, d1.Value); err != nil {
		t.Fatal(err)
	}
	_ = c1.Close() // no Ack -> redelivered

	c2 := b.Join("webhook-enqueuer", "payment.events")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- enq.Consume(ctx, c2) }()

	// Poll briefly until c2 receives & acks the redelivery, or check store count.
	time.Sleep(30 * time.Millisecond)
	cancel()
	_ = c2.Close()
	if err := <-done; err != nil {
		t.Fatalf("Consume: %v", err)
	}

	list, err := store.List(t.Context(), "m42")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].EventID != "evt_1" {
		t.Errorf("deliveries = %+v, want 1 delivery for evt_1", list)
	}
}
