// Package broker is a partitioned in-memory message broker modeled on Kafka:
// messages for one partition key stay ordered on one partition, consumer groups
// track independent offsets and share partitions across members, unacked
// deliveries redeliver on Nack, consumer close or AckTimeout, and each
// partition enforces a bounded capacity.
package broker

import (
	"bytes"
	"context"
	"errors"
	"hash/fnv"
	"slices"
	"sync"
	"time"
)

var (
	// ErrFull is returned by Publish when the target partition has reached Capacity.
	ErrFull = errors.New("broker: partition full")
	// ErrClosed is returned after Close.
	ErrClosed = errors.New("broker: closed")
)

// Message is one record published to a topic partition.
type Message struct {
	Topic     string
	Partition int
	Offset    int64
	Key       string
	Value     []byte
	Attempt   int
}

// Delivery is one message delivered to a consumer group member. Call Ack once
// processed, or Nack to trigger immediate redelivery.
type Delivery struct {
	Message
	once sync.Once
	ack  func()
	nack func()
}

// Ack commits processing of this delivery so it won't be redelivered.
func (d *Delivery) Ack() { d.once.Do(d.ack) }

// Nack rejects this delivery and schedules immediate redelivery.
func (d *Delivery) Nack() { d.once.Do(d.nack) }

// Config tunes a Broker. Zero fields take defaults.
type Config struct {
	Partitions int           // partitions per topic; default 4
	Capacity   int           // max uncompacted messages per partition; default 1024
	AckTimeout time.Duration // redeliver unacked messages after this; default 30s (<=0 disables timer)
	Now        func() time.Time
}

func (c Config) partitions() int {
	if c.Partitions > 0 {
		return c.Partitions
	}
	return 4
}

func (c Config) capacity() int {
	if c.Capacity > 0 {
		return c.Capacity
	}
	return 1024
}

func (c Config) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

type storedMsg struct {
	offset int64
	key    string
	value  []byte
}

type partition struct {
	baseOffset int64 // offset of msgs[0]
	nextOffset int64 // next offset to assign
	msgs       []storedMsg
}

type inFlight struct {
	msg         storedMsg
	consumer    *Consumer
	attempt     int
	deliveredAt time.Time
}

type partCursor struct {
	nextDeliver int64
	ackedOffset int64 // highest contiguous offset acked; -1 initially
	attempts    map[int64]int
	inFlight    *inFlight // at most one per partition to preserve per-key FIFO order
}

type groupState struct {
	name    string
	topic   string
	members []*Consumer
	cursors []partCursor
}

type topicState struct {
	parts  []*partition
	groups map[string]*groupState
}

// Broker is an in-memory partitioned broker, safe for concurrent use.
type Broker struct {
	partitions int
	capacity   int
	ackTimeout time.Duration
	now        func() time.Time

	mu     sync.Mutex
	closed bool
	topics map[string]*topicState
	notify chan struct{}
}

// New creates a Broker. Default AckTimeout is 30s when cfg.AckTimeout == 0;
// pass a negative value to disable timer-based redelivery.
func New(cfg Config) *Broker {
	ackTimeout := cfg.AckTimeout
	if ackTimeout == 0 {
		ackTimeout = 30 * time.Second
	}
	return &Broker{
		partitions: cfg.partitions(),
		capacity:   cfg.capacity(),
		ackTimeout: ackTimeout,
		now:        cfg.now,
		topics:     make(map[string]*topicState),
		notify:     make(chan struct{}),
	}
}

func (b *Broker) wakeLocked() {
	close(b.notify)
	b.notify = make(chan struct{})
}

func (b *Broker) topicLocked(name string) *topicState {
	t, ok := b.topics[name]
	if !ok {
		parts := make([]*partition, b.partitions)
		for i := range parts {
			parts[i] = &partition{}
		}
		t = &topicState{parts: parts, groups: make(map[string]*groupState)}
		b.topics[name] = t
	}
	return t
}

func (b *Broker) groupLocked(t *topicState, name string) *groupState {
	g, ok := t.groups[name]
	if !ok {
		cursors := make([]partCursor, len(t.parts))
		for i := range cursors {
			cursors[i] = partCursor{ackedOffset: -1, attempts: make(map[int64]int)}
		}
		g = &groupState{name: name, topic: "", cursors: cursors}
		t.groups[name] = g
	}
	return g
}

// PartitionFor returns the partition index assigned to key.
func (b *Broker) PartitionFor(key string) int {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum64() % uint64(b.partitions))
}

// Publish appends value under key to topic. Messages sharing key always land on
// the same partition. Returns ErrFull if that partition has reached Capacity.
func (b *Broker) Publish(ctx context.Context, topic, key string, value []byte) (int, int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, 0, ErrClosed
	}
	t := b.topicLocked(topic)
	pid := b.PartitionFor(key)
	p := t.parts[pid]
	if len(p.msgs) >= b.capacity {
		return 0, 0, ErrFull
	}
	off := p.nextOffset
	p.nextOffset++
	p.msgs = append(p.msgs, storedMsg{offset: off, key: key, value: bytes.Clone(value)})
	b.wakeLocked()
	return pid, off, nil
}

// Close shuts down the broker and unblocks all waiting consumers.
func (b *Broker) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed {
		b.closed = true
		b.wakeLocked()
	}
	return nil
}

// Consumer is one member of a consumer group subscribed to a topic.
type Consumer struct {
	b      *Broker
	topic  string
	group  string
	mu     sync.Mutex
	closed bool
	closeC chan struct{}
}

// Group returns the consumer's group name.
func (c *Consumer) Group() string { return c.group }

// Topic returns the consumer's subscribed topic.
func (c *Consumer) Topic() string { return c.topic }

// Join adds a consumer to group for topic, rebalancing partitions across active
// group members. Call Close when done.
func (b *Broker) Join(group, topic string) *Consumer {
	c := &Consumer{b: b, topic: topic, group: group, closeC: make(chan struct{})}
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.topicLocked(topic)
	g := b.groupLocked(t, group)
	g.topic = topic
	g.members = append(g.members, c)
	b.wakeLocked()
	return c
}

// Close leaves the consumer group and triggers redelivery of any unacked
// deliveries held by this consumer.
func (c *Consumer) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	close(c.closeC)
	c.mu.Unlock()

	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	t, ok := c.b.topics[c.topic]
	if !ok {
		return nil
	}
	g, ok := t.groups[c.group]
	if !ok {
		return nil
	}
	if idx := slices.Index(g.members, c); idx >= 0 {
		g.members = slices.Delete(g.members, idx, idx+1)
	}
	for pid := range g.cursors {
		cur := &g.cursors[pid]
		if cur.inFlight != nil && cur.inFlight.consumer == c {
			// Rewind so the remaining member redelivers it immediately.
			cur.nextDeliver = min(cur.nextDeliver, cur.inFlight.msg.offset)
			cur.inFlight = nil
		}
	}
	c.b.wakeLocked()
	return nil
}

// Poll waits for and returns the next Delivery for a partition assigned to c.
func (c *Consumer) Poll(ctx context.Context) (*Delivery, error) {
	for {
		c.b.mu.Lock()
		if c.b.closed {
			c.b.mu.Unlock()
			return nil, ErrClosed
		}
		d, waitCh, nextExpiry := c.tryPollLocked()
		c.b.mu.Unlock()
		if d != nil {
			return d, nil
		}

		var timer *time.Timer
		var timerC <-chan time.Time
		if nextExpiry > 0 {
			timer = time.NewTimer(nextExpiry)
			timerC = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return nil, ctx.Err()
		case <-c.closeC:
			if timer != nil {
				timer.Stop()
			}
			return nil, ErrClosed
		case <-waitCh:
			if timer != nil {
				timer.Stop()
			}
		case <-timerC:
		}
	}
}

func (c *Consumer) tryPollLocked() (*Delivery, <-chan struct{}, time.Duration) {
	t := c.b.topics[c.topic]
	g := t.groups[c.group]
	idx := slices.Index(g.members, c)
	if idx < 0 {
		return nil, c.b.notify, 0
	}
	nMembers := len(g.members)
	now := c.b.now()
	var earliest time.Duration

	for pid, p := range t.parts {
		if pid%nMembers != idx {
			continue
		}
		cur := &g.cursors[pid]
		if cur.inFlight != nil {
			if c.b.ackTimeout > 0 {
				elapsed := now.Sub(cur.inFlight.deliveredAt)
				if elapsed >= c.b.ackTimeout {
					cur.nextDeliver = min(cur.nextDeliver, cur.inFlight.msg.offset)
					cur.inFlight = nil
				} else {
					rem := c.b.ackTimeout - elapsed
					if earliest == 0 || rem < earliest {
						earliest = rem
					}
				}
			}
			if cur.inFlight != nil {
				continue // wait for this partition's current delivery to be acked or expire
			}
		}
		if cur.nextDeliver < p.baseOffset {
			cur.nextDeliver = p.baseOffset
		}
		pos := int(cur.nextDeliver - p.baseOffset)
		if pos >= len(p.msgs) {
			continue
		}
		msg := p.msgs[pos]
		cur.nextDeliver = msg.offset + 1
		cur.attempts[msg.offset]++
		attempt := cur.attempts[msg.offset]

		cur.inFlight = &inFlight{
			msg:         msg,
			consumer:    c,
			attempt:     attempt,
			deliveredAt: now,
		}
		inFlightPtr := cur.inFlight
		d := &Delivery{
			Message: Message{
				Topic:     c.topic,
				Partition: pid,
				Offset:    msg.offset,
				Key:       msg.key,
				Value:     bytes.Clone(msg.value),
				Attempt:   attempt,
			},
			ack: func() {
				c.b.ack(c.topic, c.group, pid, msg.offset, inFlightPtr)
			},
			nack: func() {
				c.b.nack(c.topic, c.group, pid, msg.offset, inFlightPtr)
			},
		}
		return d, nil, 0
	}
	return nil, c.b.notify, earliest
}

func (b *Broker) ack(topic, group string, pid int, offset int64, ref *inFlight) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.topics[topic]
	if !ok {
		return
	}
	g, ok := t.groups[group]
	if !ok {
		return
	}
	cur := &g.cursors[pid]
	if cur.inFlight == ref {
		cur.inFlight = nil
	}
	delete(cur.attempts, offset)
	if offset > cur.ackedOffset {
		cur.ackedOffset = offset
	}
	b.compactLocked(t, pid)
	b.wakeLocked()
}

func (b *Broker) nack(topic, group string, pid int, offset int64, ref *inFlight) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.topics[topic]
	if !ok {
		return
	}
	g, ok := t.groups[group]
	if !ok {
		return
	}
	cur := &g.cursors[pid]
	if cur.inFlight == ref {
		cur.inFlight = nil
		cur.nextDeliver = min(cur.nextDeliver, offset)
		b.wakeLocked()
	}
}

// compactLocked discards messages already acked by every active group on topic.
func (b *Broker) compactLocked(t *topicState, pid int) {
	if len(t.groups) == 0 {
		return
	}
	p := t.parts[pid]
	minAcked := p.nextOffset - 1
	for _, g := range t.groups {
		if g.cursors[pid].ackedOffset < minAcked {
			minAcked = g.cursors[pid].ackedOffset
		}
	}
	drop := int(minAcked + 1 - p.baseOffset)
	if drop <= 0 {
		return
	}
	if drop >= len(p.msgs) {
		p.baseOffset += int64(len(p.msgs))
		p.msgs = nil
		return
	}
	p.baseOffset += int64(drop)
	p.msgs = slices.Clone(p.msgs[drop:])
}

// WaitDrained blocks until every partition in topic has been delivered and acked
// by group (or until ctx or the broker closes).
func (b *Broker) WaitDrained(ctx context.Context, group, topic string) error {
	for {
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			return nil
		}
		drained := true
		if t, ok := b.topics[topic]; ok {
			if g, ok := t.groups[group]; ok {
				for pid, p := range t.parts {
					cur := &g.cursors[pid]
					if cur.inFlight != nil || cur.ackedOffset < p.nextOffset-1 {
						drained = false
						break
					}
				}
			}
		}
		waitCh := b.notify
		b.mu.Unlock()
		if drained {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-waitCh:
		}
	}
}
