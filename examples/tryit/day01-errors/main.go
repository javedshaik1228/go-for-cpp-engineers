package main

import (
	"errors"
	"fmt"
)

// A sentinel: callers compare with errors.Is.
var ErrOverflow = errors.New("money: overflow")

// A typed error: callers extract details with errors.AsType.
type MismatchError struct{ Want, Got string }

func (e *MismatchError) Error() string {
	return fmt.Sprintf("money: currency mismatch: want %s, got %s", e.Want, e.Got)
}

func add(a, b string) error {
	if a != b {
		return &MismatchError{Want: a, Got: b}
	}
	return ErrOverflow
}

func main() {
	for _, pair := range [][2]string{{"USD", "USD"}, {"USD", "EUR"}} {
		// Wrapping with %w adds context and keeps the original reachable.
		err := fmt.Errorf("posting invoice 42: %w", add(pair[0], pair[1]))
		fmt.Println(err)

		if errors.Is(err, ErrOverflow) {
			fmt.Println("  -> sentinel matched through the wrap")
		}
		if me, ok := errors.AsType[*MismatchError](err); ok {
			fmt.Printf("  -> typed error: want=%s got=%s\n", me.Want, me.Got)
		}
	}
	// Try it: change %w to %v above and run again. Neither check matches.
}
