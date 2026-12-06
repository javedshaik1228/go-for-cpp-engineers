package main

import (
	"errors"
	"fmt"
)

func deferOrder() {
	for i := range 3 {
		defer fmt.Println("deferred", i) // arguments evaluated now, run LIFO at return
	}
	fmt.Println("body done")
}

// A named result lets a deferred function change what the caller gets.
func safeDiv(a, b int) (q int, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("recovered: %v", r)
		}
	}()
	return a / b, nil
}

func main() {
	deferOrder()
	fmt.Println(safeDiv(10, 2))
	q, err := safeDiv(1, 0)
	fmt.Println(q, err)

	var re interface{ RuntimeError() }
	fmt.Println("is runtime error:", errors.As(err, &re)) // false: we flattened it with %v
}
