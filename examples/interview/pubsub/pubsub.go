// Package pubsub is a live-coding classic: fan one stream of messages out to
// many subscribers without letting a slow one block the rest.
package pubsub

import "sync"

// Broker delivers each published message to every current subscriber.
// It's safe for concurrent use.
type Broker[T any] struct {
	buffer int

	mu     sync.Mutex
	subs   map[int]chan T
	next   int
	closed bool
}

// New returns a broker whose subscribers each get a buffer of that size.
func New[T any](buffer int) *Broker[T] {
	return &Broker[T]{buffer: buffer, subs: make(map[int]chan T)}
}

// Subscribe returns a channel of messages and a function that unsubscribes
// and closes the channel. Calling unsubscribe twice is fine. After Close,
// Subscribe returns a closed channel.
func (b *Broker[T]) Subscribe() (<-chan T, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ch := make(chan T, b.buffer)
	if b.closed {
		close(ch)
		return ch, func() {}
	}
	id := b.next
	b.next++
	b.subs[id] = ch
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if c, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(c)
		}
	}
}

// Publish offers v to every subscriber without blocking: a subscriber whose
// buffer is full misses it. It returns how many subscribers got it.
//
// The lock is held while sending, so a channel can't be closed by
// unsubscribe in the middle of a send (a send on a closed channel panics).
// The sends never block, so holding the lock is cheap.
func (b *Broker[T]) Publish(v T) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, ch := range b.subs {
		select {
		case ch <- v:
			n++
		default: // slow subscriber: drop rather than stall everyone
		}
	}
	return n
}

// Close closes every subscriber's channel. Publish after Close delivers to
// nobody. Calling Close twice is fine.
func (b *Broker[T]) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for id, ch := range b.subs {
		delete(b.subs, id)
		close(ch)
	}
}
