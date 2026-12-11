package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
)

// Bug report: "memory grows slowly until the pod is OOM-killed; the
// goroutine count in /debug/pprof/goroutine climbs with every slow
// request". Run it, watch the count, find the goroutines that never end.

// slowLookup stands in for a call to a dependency that is sometimes slow.
func slowLookup(id int) string {
	time.Sleep(50 * time.Millisecond)
	return fmt.Sprint("merchant-", id)
}

// lookup gives up after the context's deadline.
func lookup(ctx context.Context, id int) (string, error) {
	ch := make(chan string)
	go func() {
		ch <- slowLookup(id)
	}()
	select {
	case name := <-ch:
		return name, nil
	case <-ctx.Done():
		return "", errors.New("lookup timed out")
	}
}

func main() {
	for round := range 5 {
		for id := range 100 {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
			_, _ = lookup(ctx, id)
			cancel()
		}
		time.Sleep(100 * time.Millisecond) // every slowLookup has finished by now
		fmt.Printf("after round %d: %d goroutines\n", round+1, runtime.NumGoroutine())
	}
}
