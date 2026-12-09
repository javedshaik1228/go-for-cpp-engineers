package outbox

import (
	"context"
	"log/slog"
	"time"

	"example.com/payd/internal/broker"
)

// Relay polls an outbox Store and publishes pending messages to a Broker.
type Relay struct {
	Store        Store
	Broker       *broker.Broker
	BatchSize    int           // default 64
	PollInterval time.Duration // default 100ms
	Logger       *slog.Logger

	wake chan struct{}
}

func NewRelay(store Store, b *broker.Broker, log *slog.Logger) *Relay {
	return &Relay{
		Store:        store,
		Broker:       b,
		BatchSize:    64,
		PollInterval: 100 * time.Millisecond,
		Logger:       log,
		wake:         make(chan struct{}, 1),
	}
}

// Notify wakes the relay right after a commit so events don't wait for the
// next poll tick. Non-blocking: a signal already pending is enough.
func (r *Relay) Notify() {
	if r == nil || r.wake == nil {
		return
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// DrainOnce publishes all currently pending batches.
func (r *Relay) DrainOnce(ctx context.Context) (int, error) {
	batch := r.BatchSize
	if batch <= 0 {
		batch = 64
	}
	total := 0
	for {
		n, err := r.Store.Drain(ctx, batch, func(ctx context.Context, msgs []Message) error {
			for _, m := range msgs {
				if _, _, err := r.Broker.Publish(ctx, m.Topic, m.Key, m.Payload); err != nil {
					return err
				}
			}
			return nil
		})
		total += n
		if err != nil {
			return total, err
		}
		if n < batch {
			return total, nil
		}
	}
}

// Run polls and drains the outbox until ctx is cancelled.
func (r *Relay) Run(ctx context.Context) error {
	interval := r.PollInterval
	if interval <= 0 {
		interval = 100 * time.Millisecond
	}
	t := time.NewTicker(interval)
	defer t.Stop()

	for {
		if _, err := r.DrainOnce(ctx); err != nil && ctx.Err() == nil && r.Logger != nil {
			r.Logger.WarnContext(ctx, "outbox relay drain failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-r.wake:
		case <-t.C:
		}
	}
}
