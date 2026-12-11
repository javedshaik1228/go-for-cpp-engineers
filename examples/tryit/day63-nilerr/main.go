package main

import (
	"fmt"
)

// Bug report: "every request fails with 'validation failed: <nil>', even
// valid ones". Run it and work out why a nil error isn't nil.

type ValidationError struct {
	Field string
}

func (e *ValidationError) Error() string { return "invalid " + e.Field }

func validate(amount int) *ValidationError {
	if amount <= 0 {
		return &ValidationError{Field: "amount"}
	}
	return nil
}

func check(amount int) error {
	err := validate(amount)
	return err
}

func main() {
	for _, amount := range []int{100, -5} {
		if err := check(amount); err != nil {
			fmt.Printf("amount %d: validation failed: %v\n", amount, err)
			continue
		}
		fmt.Printf("amount %d: ok\n", amount)
	}
}
