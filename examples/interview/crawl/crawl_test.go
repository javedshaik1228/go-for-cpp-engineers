package crawl_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"example.com/examples/interview/crawl"
)

// site is a fake web: each page lists its links, fetches take 10ms of fake
// time, and the fake counts fetches per URL and concurrent fetches.
type site struct {
	pages map[string][]string

	mu        sync.Mutex
	fetches   map[string]int
	now, most atomic.Int32
}

var errNotFound = errors.New("404")

func (s *site) Fetch(ctx context.Context, url string) ([]string, error) {
	n := s.now.Add(1)
	defer s.now.Add(-1)
	for m := s.most.Load(); n > m && !s.most.CompareAndSwap(m, n); m = s.most.Load() {
	}
	s.mu.Lock()
	s.fetches[url]++
	s.mu.Unlock()
	select {
	case <-time.After(10 * time.Millisecond):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	links, ok := s.pages[url]
	if !ok {
		return nil, errNotFound
	}
	return links, nil
}

func newSite() *site {
	return &site{fetches: map[string]int{}, pages: map[string][]string{
		"/":      {"/a", "/b", "/c"},
		"/a":     {"/", "/a/1", "/a/2"},
		"/b":     {"/a", "/b/1", "/gone"},
		"/c":     {"/c/1"},
		"/a/1":   {"/a/1/x"},
		"/a/2":   {},
		"/b/1":   {"/"},
		"/c/1":   {"/c/1/x"},
		"/a/1/x": {"/deep"},
		"/c/1/x": {},
	}}
}

func TestCrawlFetchesEveryPageOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSite()
		got, err := crawl.Crawl(t.Context(), "/", 3, 4, s)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"/", "/a", "/a/1", "/a/1/x", "/a/2", "/b", "/b/1", "/c", "/c/1", "/c/1/x", "/gone"}
		if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
			t.Fatalf("crawled %v\nwant    %v", keys, want)
		}
		for url, n := range s.fetches {
			if n != 1 {
				t.Errorf("%s fetched %d times, want once (the site has cycles)", url, n)
			}
		}
		if !errors.Is(got["/gone"], errNotFound) || got["/"] != nil {
			t.Fatalf("errors: /gone=%v /=%v", got["/gone"], got["/"])
		}
	})
}

func TestCrawlStopsAtTheDepth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got, err := crawl.Crawl(t.Context(), "/", 1, 4, newSite())
		if err != nil {
			t.Fatal(err)
		}
		if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, []string{"/", "/a", "/b", "/c"}) {
			t.Fatalf("depth 1 crawled %v", keys)
		}
	})
}

func TestCrawlUsesTheWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSite()
		start := time.Now()
		if _, err := crawl.Crawl(t.Context(), "/", 5, 3, s); err != nil {
			t.Fatal(err)
		}
		if s.most.Load() != 3 {
			t.Fatalf("at most %d fetches ran at once, want 3", s.most.Load())
		}
		// Four levels of 10ms each when the work is spread well.
		if took := time.Since(start); took > 60*time.Millisecond {
			t.Fatalf("took %v: fetches should overlap", took)
		}
	})
}

func TestCrawlStopsWhenCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
		defer cancel()
		got, err := crawl.Crawl(ctx, "/", 10, 2, newSite())
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
		if len(got) >= 11 {
			t.Fatal("a cancelled crawl shouldn't finish everything")
		}
		// synctest.Test fails if any worker or queue goroutine is left.
	})
}
