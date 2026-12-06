package main

import (
	"fmt"
	"iter"
	"maps"
	"slices"
)

// Fib is an iterator: a function that calls yield until told to stop.
func Fib() iter.Seq[int] {
	return func(yield func(int) bool) {
		a, b := 0, 1
		for {
			if !yield(a) {
				return // the loop body hit break
			}
			a, b = b, a+b
		}
	}
}

func main() {
	for n := range Fib() {
		if n > 100 {
			break
		}
		fmt.Print(n, " ")
	}
	fmt.Println()

	// Strings are bytes; range decodes UTF-8 runes.
	s := "naïve €"
	fmt.Println("len (bytes):", len(s))
	for i, r := range s {
		fmt.Printf("%d:%c ", i, r)
	}
	fmt.Println()

	// Map iteration order is random on purpose. Sort the keys when it matters.
	m := map[string]int{"b": 2, "a": 1, "c": 3}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		fmt.Print(k, "=", m[k], " ")
	}
	fmt.Println()
}
