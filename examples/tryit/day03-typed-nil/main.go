package main

import (
	"errors"
	"fmt"
)

type ValidationError struct{ Field string }

func (e *ValidationError) Error() string { return "invalid " + e.Field }

// Buggy: returns a typed nil pointer inside a non-nil interface.
func validateBuggy(ok bool) error {
	var ve *ValidationError
	if !ok {
		ve = &ValidationError{Field: "amount"}
	}
	return ve // an interface holding (*ValidationError, nil) is NOT nil
}

func validate(ok bool) error {
	if !ok {
		return &ValidationError{Field: "amount"}
	}
	return nil
}

func main() {
	err := validateBuggy(true)
	fmt.Printf("buggy: err == nil? %v  (dynamic type %T)\n", err == nil, err)

	err = validate(true)
	fmt.Printf("fixed: err == nil? %v\n", err == nil)

	var target *ValidationError
	fmt.Println("errors.As on the failure:", errors.As(validate(false), &target), target.Field)
}
