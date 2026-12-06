package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

var (
	ErrUnavailable = errors.New("acquirer unavailable")
	ErrTimeout     = errors.New("timeout")
)

// Full jitter: sleep a uniform random time in [0, min(cap, base*2^attempt)).
// Clients that failed together don't retry together.
func backoff(rng *rand.Rand, attempt int, base, max time.Duration) time.Duration {
	ceil := base << attempt
	if ceil > max || ceil <= 0 {
		ceil = max
	}
	return time.Duration(rng.Int64N(int64(ceil)))
}

func main() {
	rng := rand.New(rand.NewPCG(1, 2)) // seeded so every run prints the same
	for attempt := range 6 {
		fmt.Printf("attempt %d: ceiling %-6v sleep %v\n", attempt,
			min(100*time.Millisecond<<attempt, 2*time.Second),
			backoff(rng, attempt, 100*time.Millisecond, 2*time.Second).Round(time.Millisecond))
	}

	// Two %w verbs: the error matches both the category and the cause.
	err := fmt.Errorf("authorize pay_42: %w: %w", ErrUnavailable, ErrTimeout)
	fmt.Println(err)
	fmt.Println("retryable category:", errors.Is(err, ErrUnavailable), "| cause:", errors.Is(err, ErrTimeout))
}
