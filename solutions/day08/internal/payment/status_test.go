package payment_test

import (
	"errors"
	"fmt"
	"testing"

	"example.com/payd/internal/payment"
)

var allStatuses = []payment.Status{
	payment.StatusCreated, payment.StatusDeclined, payment.StatusAuthorized, payment.StatusFailed,
	payment.StatusCaptured, payment.StatusVoided, payment.StatusPartiallyRefunded, payment.StatusRefunded,
}

func TestStatusString(t *testing.T) {
	want := []string{"created", "declined", "authorized", "failed", "captured", "voided", "partially_refunded", "refunded"}
	for i, s := range allStatuses {
		if s.String() != want[i] {
			t.Errorf("String() = %q, want %q", s.String(), want[i])
		}
		got, err := payment.ParseStatus(want[i])
		if err != nil || got != s {
			t.Errorf("ParseStatus(%q) = %v, %v", want[i], got, err)
		}
	}
	if got := payment.Status(0).String(); got != "Status(0)" {
		t.Errorf("Status(0).String() = %q", got)
	}
	if _, err := payment.ParseStatus("pending"); err == nil {
		t.Error("ParseStatus(pending) should fail")
	}
}

func TestTerminal(t *testing.T) {
	terminal := map[payment.Status]bool{
		payment.StatusDeclined: true, payment.StatusFailed: true,
		payment.StatusVoided: true, payment.StatusRefunded: true,
	}
	for _, s := range allStatuses {
		if s.Terminal() != terminal[s] {
			t.Errorf("%v.Terminal() = %v", s, s.Terminal())
		}
	}
}

// Every one of the 64 (from, to) pairs, against the lifecycle diagram.
func TestTransitionTable(t *testing.T) {
	allowed := map[[2]payment.Status]bool{
		{payment.StatusCreated, payment.StatusDeclined}:                    true,
		{payment.StatusCreated, payment.StatusAuthorized}:                  true,
		{payment.StatusCreated, payment.StatusFailed}:                      true,
		{payment.StatusAuthorized, payment.StatusCaptured}:                 true,
		{payment.StatusAuthorized, payment.StatusVoided}:                   true,
		{payment.StatusCaptured, payment.StatusPartiallyRefunded}:          true,
		{payment.StatusCaptured, payment.StatusRefunded}:                   true,
		{payment.StatusPartiallyRefunded, payment.StatusPartiallyRefunded}: true,
		{payment.StatusPartiallyRefunded, payment.StatusRefunded}:          true,
	}
	for _, from := range allStatuses {
		for _, to := range allStatuses {
			t.Run(fmt.Sprintf("%v->%v", from, to), func(t *testing.T) {
				want := allowed[[2]payment.Status{from, to}]
				if got := payment.CanTransition(from, to); got != want {
					t.Errorf("CanTransition = %v, want %v", got, want)
				}
				err := payment.Transition(from, to)
				if want {
					// Compare the interface itself with nil. A typed nil
					// *TransitionError inside an error interface is not nil.
					if err != nil {
						t.Errorf("Transition returned a non-nil error %#v for an allowed transition", err)
					}
					return
				}
				te, ok := errors.AsType[*payment.TransitionError](err)
				if !ok {
					t.Fatalf("error = %v (%T), want *TransitionError", err, err)
				}
				if te.From != from || te.To != to {
					t.Errorf("TransitionError = %+v", *te)
				}
				if !errors.Is(err, payment.ErrInvalidTransition) {
					t.Errorf("errors.Is(err, ErrInvalidTransition) = false")
				}
			})
		}
	}
}
