package money

import (
	"errors"
	"fmt"
)

// Sentinel errors: compare with errors.Is. They describe a category of
// failure; the wrapping errors below add the details.
var (
	ErrOverflow         = errors.New("money: amount overflows int64 minor units")
	ErrCurrencyMismatch = errors.New("money: currency mismatch")
	ErrUnknownCurrency  = errors.New("money: unknown currency")
	ErrSyntax           = errors.New("money: invalid amount syntax")
)

// MismatchError reports arithmetic between amounts of different currencies.
// Inspect it with errors.AsType[*MismatchError](err).
type MismatchError struct {
	Op    string // "Add" or "Sub"
	Left  Currency
	Right Currency
}

func (e *MismatchError) Error() string {
	return fmt.Sprintf("money: %s %s and %s: currency mismatch", e.Op, e.Left, e.Right)
}

// Is makes errors.Is(err, ErrCurrencyMismatch) true for any *MismatchError,
// so callers that only care about the category don't need the type.
func (e *MismatchError) Is(target error) bool { return target == ErrCurrencyMismatch }

// ParseError reports why Parse rejected its input. It wraps one of the
// sentinel errors, so both errors.Is and errors.AsType work.
type ParseError struct {
	Input string
	Err   error
}

func (e *ParseError) Error() string {
	return fmt.Sprintf("money: parse %q: %v", e.Input, e.Err)
}

func (e *ParseError) Unwrap() error { return e.Err }
