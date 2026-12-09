package webhook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"sync"
	"time"

	"example.com/payd/internal/merchant"
	"example.com/payd/internal/workpool"
)

const (
	DefaultWorkers        = 8
	DefaultQueueSize      = 64
	DefaultMaxPerMerchant = 2
	DefaultMaxAttempts    = 5
	DefaultLeaseDuration  = 30 * time.Second
	DefaultPollInterval   = 100 * time.Millisecond
	DefaultRequestTimeout = 5 * time.Second
	DefaultBaseBackoff    = 50 * time.Millisecond
	DefaultMaxBackoff     = 5 * time.Second
)

// MerchantLookup resolves webhook URL and signing secret for a merchant.
type MerchantLookup func(ctx context.Context, merchantID string) (merchant.Merchant, error)

// DispatcherConfig tunes webhook delivery workers, per-merchant bulkheads, and
// retry backoff.
type DispatcherConfig struct {
	Store          Store
	Merchants      MerchantLookup
	Client         *http.Client
	Workers        int
	QueueSize      int
	MaxPerMerchant int
	MaxAttempts    int
	LeaseDuration  time.Duration
	PollInterval   time.Duration
	RequestTimeout time.Duration
	BaseBackoff    time.Duration
	MaxBackoff     time.Duration
	Backoff        func(attempt int) time.Duration
	Now            func() time.Time
	Logger         *slog.Logger
	OnOutcome      func(outcome string) // "delivered", "retry", "dead_letter"
}

// Dispatcher claims due webhook deliveries with leases, enforces per-merchant
// concurrency limits (bulkhead), signs payloads with HMAC-SHA256, and retries
// with exponential backoff + full jitter until delivery or dead-lettering.
type Dispatcher struct {
	store          Store
	merchants      MerchantLookup
	client         *http.Client
	maxPerMerchant int
	maxAttempts    int
	leaseFor       time.Duration
	pollInterval   time.Duration
	reqTimeout     time.Duration
	baseBackoff    time.Duration
	maxBackoff     time.Duration
	backoffFn      func(int) time.Duration
	now            func() time.Time
	log            *slog.Logger
	onOutcome      func(string)

	pool *workpool.Pool[Delivery]
	wake chan struct{}

	mu     sync.Mutex
	active map[string]int // in-flight workers/queued per merchant
	closed bool
}

func defaultHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
	}
	return &http.Client{Transport: tr}
}

// NewDispatcher creates a Dispatcher and starts its bounded workpool workers.
// Call Close to drain workers cleanly during shutdown.
func NewDispatcher(cfg DispatcherConfig) *Dispatcher {
	workers := cfg.Workers
	if workers <= 0 {
		workers = DefaultWorkers
	}
	queueSize := cfg.QueueSize
	if queueSize <= 0 {
		queueSize = DefaultQueueSize
	}
	perMerchant := cfg.MaxPerMerchant
	if perMerchant <= 0 {
		perMerchant = DefaultMaxPerMerchant
	}
	maxAttempts := cfg.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = DefaultMaxAttempts
	}
	leaseFor := cfg.LeaseDuration
	if leaseFor <= 0 {
		leaseFor = DefaultLeaseDuration
	}
	poll := cfg.PollInterval
	if poll <= 0 {
		poll = DefaultPollInterval
	}
	reqTimeout := cfg.RequestTimeout
	if reqTimeout <= 0 {
		reqTimeout = DefaultRequestTimeout
	}
	baseBackoff := cfg.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = DefaultBaseBackoff
	}
	maxBackoff := cfg.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = DefaultMaxBackoff
	}
	client := cfg.Client
	if client == nil {
		client = defaultHTTPClient()
	}
	clock := cfg.Now
	if clock == nil {
		clock = time.Now
	}

	d := &Dispatcher{
		store:          cfg.Store,
		merchants:      cfg.Merchants,
		client:         client,
		maxPerMerchant: perMerchant,
		maxAttempts:    maxAttempts,
		leaseFor:       leaseFor,
		pollInterval:   poll,
		reqTimeout:     reqTimeout,
		baseBackoff:    baseBackoff,
		maxBackoff:     maxBackoff,
		backoffFn:      cfg.Backoff,
		now:            clock,
		log:            cfg.Logger,
		onOutcome:      cfg.OnOutcome,
		wake:           make(chan struct{}, 1),
		active:         make(map[string]int),
	}
	d.pool = workpool.New[Delivery](workers, queueSize, d.deliver)
	return d
}

// Notify wakes the dispatch loop immediately when new deliveries are due or a
// merchant bulkhead slot frees up.
func (d *Dispatcher) Notify() {
	if d == nil {
		return
	}
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// DispatchOnce claims up to workers*2 due deliveries, respects per-merchant
// bulkheads, and submits eligible deliveries to the workpool.
func (d *Dispatcher) DispatchOnce(ctx context.Context) (int, error) {
	d.mu.Lock()
	closed := d.closed
	d.mu.Unlock()
	if closed {
		return 0, workpool.ErrClosed
	}

	limit := max(d.maxPerMerchant*4, 16)
	claimed, err := d.store.Claim(ctx, limit, d.leaseFor)
	if err != nil {
		return 0, err
	}
	submitted := 0
	for _, del := range claimed {
		if !d.tryAcquireMerchant(del.MerchantID) {
			// Merchant's bulkhead is full; yield its lease so a free worker picks
			// up other merchants instead of head-of-line blocking the pool.
			_ = d.store.ReleaseLease(context.Background(), del.ID)
			continue
		}
		if err := d.pool.Submit(ctx, del); err != nil {
			d.releaseMerchant(del.MerchantID)
			_ = d.store.ReleaseLease(context.Background(), del.ID)
			if errors.Is(err, workpool.ErrClosed) || errors.Is(err, context.Canceled) {
				return submitted, nil
			}
			return submitted, err
		}
		submitted++
	}
	return submitted, nil
}

// Run polls and dispatches due deliveries until ctx cancels.
func (d *Dispatcher) Run(ctx context.Context) error {
	t := time.NewTicker(d.pollInterval)
	defer t.Stop()
	for {
		if _, err := d.DispatchOnce(ctx); err != nil && ctx.Err() == nil && d.log != nil {
			d.log.WarnContext(ctx, "webhook dispatch failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-d.wake:
		case <-t.C:
		}
	}
}

// Close stops claiming new work and drains active/queued deliveries until ctx
// expires. If ctx expires first, running attempts are cancelled so workers exit.
func (d *Dispatcher) Close(ctx context.Context) error {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	return d.pool.Close(ctx)
}

func (d *Dispatcher) tryAcquireMerchant(merchantID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.active[merchantID] >= d.maxPerMerchant {
		return false
	}
	d.active[merchantID]++
	return true
}

func (d *Dispatcher) releaseMerchant(merchantID string) {
	d.mu.Lock()
	if n := d.active[merchantID]; n <= 1 {
		delete(d.active, merchantID)
	} else {
		d.active[merchantID] = n - 1
	}
	d.mu.Unlock()
}

func (d *Dispatcher) deliver(ctx context.Context, del Delivery) {
	defer func() {
		d.releaseMerchant(del.MerchantID)
		d.Notify()
	}()

	reqCtx, cancel := context.WithTimeout(ctx, d.reqTimeout)
	defer cancel()

	m, err := d.merchants(reqCtx, del.MerchantID)
	if err != nil {
		if errors.Is(err, merchant.ErrNotFound) {
			d.moveToDeadLetter(context.WithoutCancel(ctx), del, err.Error())
			return
		}
		if ctx.Err() != nil {
			_ = d.store.ReleaseLease(context.Background(), del.ID)
			return
		}
		d.failOrDeadLetter(context.WithoutCancel(ctx), del, err.Error())
		return
	}
	if m.WebhookURL == "" {
		d.moveToDeadLetter(context.WithoutCancel(ctx), del, "webhook URL not configured")
		return
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, m.WebhookURL, bytes.NewReader(del.Payload))
	if err != nil {
		d.moveToDeadLetter(context.WithoutCancel(ctx), del, err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderEventID, del.EventID)
	req.Header.Set(HeaderSignature, Sign(m.WebhookSecret, del.Payload, d.now()))

	resp, err := d.client.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			storeCtx, storeCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer storeCancel()
			if err := d.store.MarkDelivered(storeCtx, del.ID); err != nil && d.log != nil {
				d.log.WarnContext(storeCtx, "mark webhook delivered failed", "delivery_id", del.ID, "error", err)
				return
			}
			d.record("delivered")
			return
		}
		err = fmt.Errorf("webhook endpoint returned HTTP %d", resp.StatusCode)
	}

	// Shutdown hard-stop cancelled the worker context: release the lease cleanly
	// so the next startup retries without consuming an attempt.
	if ctx.Err() != nil {
		_ = d.store.ReleaseLease(context.Background(), del.ID)
		return
	}
	d.failOrDeadLetter(context.WithoutCancel(ctx), del, err.Error())
}

func (d *Dispatcher) failOrDeadLetter(ctx context.Context, del Delivery, lastErr string) {
	nextAttempt := del.Attempts + 1
	if nextAttempt >= d.maxAttempts {
		d.moveToDeadLetter(ctx, del, lastErr)
		return
	}
	delay := d.backoff(nextAttempt)
	storeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := d.store.ScheduleRetry(storeCtx, del.ID, d.now().Add(delay), lastErr); err != nil && d.log != nil {
		d.log.WarnContext(storeCtx, "schedule webhook retry failed", "delivery_id", del.ID, "error", err)
		return
	}
	d.record("retry")
}

func (d *Dispatcher) moveToDeadLetter(ctx context.Context, del Delivery, lastErr string) {
	storeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := d.store.DeadLetter(storeCtx, del.ID, lastErr); err != nil && d.log != nil {
		d.log.WarnContext(storeCtx, "dead-letter webhook failed", "delivery_id", del.ID, "error", err)
		return
	}
	d.record("dead_letter")
}

func (d *Dispatcher) backoff(attempt int) time.Duration {
	if d.backoffFn != nil {
		return d.backoffFn(attempt)
	}
	shift := min(max(attempt-1, 0), 30)
	capDelay := d.baseBackoff << shift
	if capDelay <= 0 || capDelay > d.maxBackoff {
		capDelay = d.maxBackoff
	}
	return rand.N(capDelay + 1) // full jitter in [0, capDelay]
}

func (d *Dispatcher) record(outcome string) {
	if d.onOutcome != nil {
		d.onOutcome(outcome)
	}
}
