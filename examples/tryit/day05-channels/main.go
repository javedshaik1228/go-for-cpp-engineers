package main

import "fmt"

func main() {
	ch := make(chan int, 2)
	ch <- 1
	ch <- 2
	close(ch)

	// Buffered values are still delivered after close...
	for v := range ch {
		fmt.Println("range got", v)
	}
	// ...then every receive returns the zero value at once, with ok == false.
	v, ok := <-ch
	fmt.Println("after close:", v, ok)

	// Sending on a closed channel panics. So does closing twice.
	func() {
		defer func() { fmt.Println("recovered:", recover()) }()
		ch <- 3
	}()

	// Try it: uncomment the next two lines. Every goroutine is blocked, and
	// the runtime stops the program with "all goroutines are asleep - deadlock!".
	// var nilCh chan int
	// <-nilCh
}
