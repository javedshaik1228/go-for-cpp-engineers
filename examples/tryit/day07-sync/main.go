package main

import (
	"fmt"
	"sync"
	"sync/atomic"
)

var loads atomic.Int64

// OnceValue runs the function on first call only; every caller, from any
// goroutine, gets the same result.
var config = sync.OnceValue(func() map[string]string {
	loads.Add(1)
	return map[string]string{"region": "eu-west-1"}
})

// A map guarded by a mutex. The zero Mutex is ready to use, and it isn't
// reentrant: locking it twice in one goroutine deadlocks.
type Counter struct {
	mu sync.Mutex
	m  map[string]int
}

func (c *Counter) Inc(k string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = make(map[string]int)
	}
	c.m[k]++
}

func main() {
	var (
		wg   sync.WaitGroup
		hits atomic.Int64
		c    Counter
	)
	for i := range 1000 {
		wg.Go(func() {
			_ = config()["region"]
			hits.Add(1)
			c.Inc([]string{"a", "b"}[i%2])
		})
	}
	wg.Wait()
	fmt.Println("config loads:", loads.Load())
	fmt.Println("hits:", hits.Load())
	fmt.Println("counts:", c.m)
}
