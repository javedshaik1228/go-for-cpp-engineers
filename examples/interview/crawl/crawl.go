// Package crawl is the interview version of the Go tour's web crawler:
// fetch every page reachable from a start URL, each exactly once, with a
// fixed number of workers, a depth limit and cancellation.
package crawl

import (
	"context"
	"sync"
)

// Fetcher returns the links on a page.
type Fetcher interface {
	Fetch(ctx context.Context, url string) (links []string, err error)
}

type job struct {
	url   string
	depth int
}

// Crawl fetches start and every page reachable from it within depth links
// (start is depth 0), using at most workers concurrent fetches, and returns
// each fetched URL with its fetch error (nil on success). A failed page is
// recorded and the crawl goes on. Cancelling ctx stops the crawl; Crawl
// then returns what it has and ctx's error.
func Crawl(ctx context.Context, start string, depth, workers int, f Fetcher) (map[string]error, error) {
	workers = max(workers, 1)
	var (
		mu      sync.Mutex
		results = map[string]error{}
		seen    = map[string]bool{start: true}
		pending sync.WaitGroup // jobs queued or running
	)
	jobs := make(chan job)

	// The queue between discovering a link and a worker taking it is
	// unbounded (one goroutine per pending send), so a worker that finds
	// links never blocks on a full channel waiting for itself.
	enqueue := func(j job) {
		pending.Add(1)
		go func() {
			select {
			case jobs <- j:
			case <-ctx.Done():
				pending.Done()
			}
		}()
	}

	var workersWG sync.WaitGroup
	for range workers {
		workersWG.Go(func() {
			for j := range jobs {
				links, err := f.Fetch(ctx, j.url)
				mu.Lock()
				results[j.url] = err
				var next []string
				if err == nil && j.depth < depth {
					for _, l := range links {
						if !seen[l] {
							seen[l] = true
							next = append(next, l)
						}
					}
				}
				mu.Unlock()
				for _, l := range next {
					enqueue(job{l, j.depth + 1})
				}
				pending.Done()
			}
		})
	}

	enqueue(job{start, 0})
	pending.Wait() // every job is fetched, or dropped because ctx ended
	close(jobs)
	workersWG.Wait()
	return results, ctx.Err()
}
