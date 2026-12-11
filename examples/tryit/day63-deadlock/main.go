package main

import (
	"fmt"
	"sync"
)

// Bug report: "the batch job hangs forever, and in tests it crashes with
// 'all goroutines are asleep'". Run it, read the goroutine dump, fix it.

func square(n int) int { return n * n }

func main() {
	nums := []int{1, 2, 3, 4, 5}
	results := make(chan int)

	var wg sync.WaitGroup
	for _, n := range nums {
		wg.Go(func() {
			results <- square(n)
		})
	}

	wg.Wait()
	close(results)

	sum := 0
	for r := range results {
		sum += r
	}
	fmt.Println("sum of squares:", sum)
}
