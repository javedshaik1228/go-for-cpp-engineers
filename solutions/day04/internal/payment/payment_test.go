package payment_test

import (
	"errors"
	"testing"
	"time"

	"example.com/payd/internal/money"
	"example.com/payd/internal/payment"
)

var t0 = time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)

func jpy(n int64) money.Amount { return money.New(n, money.JPY) }

func newPayment(t *testing.T) *payment.Payment {
	t.Helper()
	p, err := payment.New("pay_1", "m42", jpy(10000), t0)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

func TestNew(t *testing.T) {
	p := newPayment(t)
	if p.ID != "pay_1" || p.MerchantID != "m42" || p.Amount != jpy(10000) || p.Status != payment.StatusCreated {
		t.Errorf("New = %+v", p)
	}
	if !p.Captured.IsZero() || p.Captured.Currency() != money.JPY || p.Refunded.Currency() != money.JPY {
		t.Errorf("Captured/Refunded should start at zero in the payment's currency: %+v", p)
	}
	// CreatedAt and UpdatedAt are promoted from the embedded Timestamps.
	if !p.CreatedAt.Equal(t0) || !p.UpdatedAt.Equal(t0) {
		t.Errorf("timestamps = %v / %v", p.CreatedAt, p.UpdatedAt)
	}
	if ts := p.Timestamps; !ts.CreatedAt.Equal(t0) { //nolint:staticcheck // the explicit path is the point
		t.Errorf("embedded Timestamps = %+v", ts)
	}
	for name, amt := range map[string]money.Amount{"zero": jpy(0), "negative": jpy(-1), "no currency": {}} {
		if _, err := payment.New("pay_2", "m42", amt, t0); !errors.Is(err, payment.ErrInvalidAmount) {
			t.Errorf("%s: error = %v, want ErrInvalidAmount", name, err)
		}
	}
}

func TestHappyPath(t *testing.T) {
	p := newPayment(t)
	t1, t2, t3, t4 := t0.Add(time.Second), t0.Add(2*time.Second), t0.Add(3*time.Second), t0.Add(4*time.Second)

	if err := p.Authorize(t1); err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if err := p.Capture(jpy(8000), t2); err != nil { // partial capture
		t.Fatalf("Capture: %v", err)
	}
	if p.Status != payment.StatusCaptured || p.Captured != jpy(8000) || !p.UpdatedAt.Equal(t2) || !p.CreatedAt.Equal(t0) {
		t.Fatalf("after capture: %+v", p)
	}
	if err := p.Refund(jpy(3000), t3); err != nil {
		t.Fatalf("Refund: %v", err)
	}
	if p.Status != payment.StatusPartiallyRefunded || p.Refunded != jpy(3000) {
		t.Fatalf("after partial refund: %+v", p)
	}
	if err := p.Refund(jpy(5000), t4); err != nil {
		t.Fatalf("second Refund: %v", err)
	}
	if p.Status != payment.StatusRefunded || p.Refunded != jpy(8000) || !p.UpdatedAt.Equal(t4) {
		t.Fatalf("after full refund: %+v", p)
	}
	if err := p.Refund(jpy(1), t4); !errors.Is(err, payment.ErrInvalidTransition) {
		t.Errorf("refund after fully refunded: error = %v, want ErrInvalidTransition", err)
	}
}

func TestDeclineFailVoid(t *testing.T) {
	p := newPayment(t)
	if err := p.Decline(t0); err != nil || p.Status != payment.StatusDeclined {
		t.Errorf("Decline: %v, %v", err, p.Status)
	}
	p = newPayment(t)
	if err := p.Fail(t0); err != nil || p.Status != payment.StatusFailed {
		t.Errorf("Fail: %v, %v", err, p.Status)
	}
	p = newPayment(t)
	if err := p.Void(t0); !errors.Is(err, payment.ErrInvalidTransition) {
		t.Errorf("Void before authorize: error = %v", err)
	}
	if err := p.Authorize(t0); err != nil {
		t.Fatal(err)
	}
	if err := p.Void(t0); err != nil || p.Status != payment.StatusVoided {
		t.Errorf("Void: %v, %v", err, p.Status)
	}
	if err := p.Capture(jpy(1), t0); !errors.Is(err, payment.ErrInvalidTransition) {
		t.Errorf("Capture after void: error = %v", err)
	}
}

func TestAmountRules(t *testing.T) {
	p := newPayment(t)
	if err := p.Capture(jpy(1), t0); !errors.Is(err, payment.ErrInvalidTransition) {
		t.Errorf("Capture before authorize: error = %v", err)
	}
	if err := p.Authorize(t0); err != nil {
		t.Fatal(err)
	}
	for name, amt := range map[string]money.Amount{
		"more than authorized": jpy(10001),
		"zero":                 jpy(0),
		"negative":             jpy(-5),
		"other currency":       money.New(100, money.USD),
	} {
		if err := p.Capture(amt, t0); !errors.Is(err, payment.ErrInvalidAmount) {
			t.Errorf("Capture %s: error = %v, want ErrInvalidAmount", name, err)
		}
	}
	if p.Status != payment.StatusAuthorized {
		t.Fatalf("a rejected capture changed the status to %v", p.Status)
	}
	if err := p.Capture(jpy(10000), t0); err != nil {
		t.Fatal(err)
	}
	if err := p.Refund(jpy(10001), t0); !errors.Is(err, payment.ErrInvalidAmount) {
		t.Errorf("refund more than captured: error = %v", err)
	}
	if err := p.Refund(jpy(4000), t0); err != nil {
		t.Fatal(err)
	}
	if err := p.Refund(jpy(6001), t0); !errors.Is(err, payment.ErrInvalidAmount) {
		t.Errorf("refunds exceeding the captured total: error = %v", err)
	}
	if p.Refunded != jpy(4000) || p.Status != payment.StatusPartiallyRefunded {
		t.Errorf("a rejected refund changed the payment: %+v", p)
	}
}
