// Package payment holds the payment lifecycle: statuses, the legal
// transitions between them, and the Payment entity that enforces them.
package payment

import (
	"errors"
	"fmt"
	"strconv"
)

// Status is where a payment is in its lifecycle.
type Status uint8

// Statuses. The zero value is deliberately invalid.
const (
	StatusCreated Status = iota + 1
	StatusDeclined
	StatusAuthorized
	StatusFailed
	StatusCaptured
	StatusVoided
	StatusPartiallyRefunded
	StatusRefunded
)

var statusNames = [...]string{
	StatusCreated:           "created",
	StatusDeclined:          "declined",
	StatusAuthorized:        "authorized",
	StatusFailed:            "failed",
	StatusCaptured:          "captured",
	StatusVoided:            "voided",
	StatusPartiallyRefunded: "partially_refunded",
	StatusRefunded:          "refunded",
}

func (s Status) String() string {
	if s >= StatusCreated && s <= StatusRefunded {
		return statusNames[s]
	}
	return "Status(" + strconv.Itoa(int(s)) + ")"
}

// ParseStatus is the inverse of String.
func ParseStatus(name string) (Status, error) {
	for s := StatusCreated; s <= StatusRefunded; s++ {
		if statusNames[s] == name {
			return s, nil
		}
	}
	return 0, fmt.Errorf("payment: unknown status %q", name)
}

// Terminal reports whether no further transition is possible.
func (s Status) Terminal() bool {
	switch s {
	case StatusDeclined, StatusFailed, StatusVoided, StatusRefunded:
		return true
	}
	return false
}

// transitions is the lifecycle diagram as data: from -> set of allowed to.
var transitions = map[Status][]Status{
	StatusCreated:           {StatusDeclined, StatusAuthorized, StatusFailed},
	StatusAuthorized:        {StatusCaptured, StatusVoided},
	StatusCaptured:          {StatusPartiallyRefunded, StatusRefunded},
	StatusPartiallyRefunded: {StatusPartiallyRefunded, StatusRefunded},
}

// CanTransition reports whether from -> to is a legal transition.
func CanTransition(from, to Status) bool {
	for _, t := range transitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

// ErrInvalidTransition matches every *TransitionError via errors.Is.
var ErrInvalidTransition = errors.New("payment: invalid status transition")

// TransitionError reports an illegal status change.
type TransitionError struct {
	From, To Status
}

func (e *TransitionError) Error() string {
	return fmt.Sprintf("payment: cannot go from %v to %v", e.From, e.To)
}

func (e *TransitionError) Is(target error) bool { return target == ErrInvalidTransition }

// Transition returns nil if from -> to is legal, else a *TransitionError.
//
// Note the plain `return nil`. Declaring `var err *TransitionError` and
// returning it would hand the caller a non-nil error interface holding a nil
// pointer: the typed-nil bug.
func Transition(from, to Status) error {
	if CanTransition(from, to) {
		return nil
	}
	return &TransitionError{From: from, To: to}
}
