// Package workpool runs jobs on a fixed number of goroutines with a bounded
// queue, and shuts down cleanly: Close stops intake, drains what's queued,
// and cancels running jobs only if the drain deadline passes.
package workpool

import (
	"context"
	"errors"
	"sync"
)

// ErrClosed is returned by Submit after Close has started.
var ErrClosed = errors.New("workpool: closed")

// Pool runs handle for each submitted job on one of its workers.
type Pool[T any] struct {
	jobs   chan T
	handle func(context.Context, T)

	// ctx is handed to every job. It's cancelled only when Close's drain
	// deadline passes (a hard stop).
	ctx    context.Context
	cancel context.CancelFunc

	done      chan struct{} // closed when Close starts: no more intake
	closeOnce sync.Once
	intake    sync.RWMutex // Submit holds R while sending; Close takes W before closing jobs
	workers   sync.WaitGroup
}

// New starts workers goroutines. queue is the number of jobs that can wait
// for a free worker; 0 means Submit hands each job directly to a worker.
func New[T any](workers, queue int, handle func(context.Context, T)) *Pool[T] {
	if workers < 1 {
		panic("workpool: workers must be at least 1")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Pool[T]{
		jobs:   make(chan T, queue),
		handle: handle,
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	for range workers {
		p.workers.Go(p.work)
	}
	return p
}

func (p *Pool[T]) work() {
	for job := range p.jobs {
		if p.ctx.Err() != nil {
			continue // hard stop: drop what's left in the queue
		}
		p.handle(p.ctx, job)
	}
}

// Submit queues job. It blocks while the queue is full, until ctx ends
// (returning ctx's error) or Close starts (returning ErrClosed).
func (p *Pool[T]) Submit(ctx context.Context, job T) error {
	p.intake.RLock()
	defer p.intake.RUnlock()
	select {
	case <-p.done:
		return ErrClosed
	default:
	}
	select {
	case p.jobs <- job:
		return nil
	case <-p.done:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops intake and waits for queued and running jobs to finish. If
// ctx ends first, it cancels the context the running jobs see, drops the
// jobs still queued, waits for the workers to exit, and returns ctx's
// error. Close is safe to call more than once; later calls just wait.
func (p *Pool[T]) Close(ctx context.Context) error {
	p.closeOnce.Do(func() {
		close(p.done) // blocked Submits return ErrClosed and release intake
		p.intake.Lock()
		close(p.jobs) // safe: no Submit can be sending now
		p.intake.Unlock()
	})

	drained := make(chan struct{})
	go func() {
		p.workers.Wait()
		close(drained)
	}()
	select {
	case <-drained:
		p.cancel()
		return nil
	case <-ctx.Done():
		p.cancel()
		<-drained // workers notice the cancellation and exit
		return ctx.Err()
	}
}
