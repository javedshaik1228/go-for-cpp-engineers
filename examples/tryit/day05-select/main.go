package main

import (
	"fmt"
	"sync"
)

func produce(name string, n int) <-chan string {
	out := make(chan string)
	go func() {
		defer close(out) // the sender closes; receivers see ok == false
		for i := range n {
			out <- fmt.Sprintf("%s%d", name, i)
		}
	}()
	return out
}

func main() {
	// Merge two channels with select. A nil channel is never ready, which is
	// how a finished input is switched off.
	a, b := produce("a", 3), produce("b", 2)
	for a != nil || b != nil {
		select {
		case v, ok := <-a:
			if !ok {
				a = nil
				continue
			}
			fmt.Println("got", v)
		case v, ok := <-b:
			if !ok {
				b = nil
				continue
			}
			fmt.Println("got", v)
		}
	}

	// wg.Go (Go 1.25): Add, go and Done in one call. Results go into
	// per-goroutine slots, so no lock is needed.
	var wg sync.WaitGroup
	squares := make([]int, 5)
	for i := range squares {
		wg.Go(func() { squares[i] = i * i }) // i is per-iteration since Go 1.22
	}
	wg.Wait()
	fmt.Println(squares)
}
