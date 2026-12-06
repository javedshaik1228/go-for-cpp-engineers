package payment

import (
	"errors"
	"fmt"
	"time"

	"example.com/payd/internal/money"
)

// ErrInvalidAmount reports an amount that's zero, negative, in the wrong
// currency, or larger than the payment allows.
var ErrInvalidAmount = errors.New("payment: invalid amount")

// Timestamps is embedded in entities: its fields and methods are promoted,
// so p.CreatedAt and p.touch(now) work on a Payment directly.
type Timestamps struct {
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (ts *Timestamps) touch(now time.Time) { ts.UpdatedAt = now }

// Payment is one payment and its lifecycle. Methods change it in place and
// leave it unchanged when they return an error.
type Payment struct {
	ID         string
	MerchantID string
	Amount     money.Amount // authorized amount
	Captured   money.Amount
	Refunded   money.Amount
	Status     Status
	Timestamps

	Source        string // opaque card token
	Acquirer      string // which bank authorized it
	AcquirerRef   string // the bank's reference for later captures and refunds
	RiskScore     int
	FailureReason string // why it was declined or failed

	// Version is owned by the Repository: Create sets it to 1 and each
	// successful Update bumps it. Update fails with ErrConflict when the
	// stored version has moved on, so two writers can't silently overwrite
	// each other (the lost update).
	Version int64
}

// New returns a payment in StatusCreated. amount must be positive.
func New(id, merchantID string, amount money.Amount, now time.Time) (*Payment, error) {
	if amount.Currency().IsZero() || amount.Minor() <= 0 {
		return nil, fmt.Errorf("%w: %v", ErrInvalidAmount, amount)
	}
	zero := money.New(0, amount.Currency())
	return &Payment{
		ID:         id,
		MerchantID: merchantID,
		Amount:     amount,
		Captured:   zero,
		Refunded:   zero,
		Status:     StatusCreated,
		Timestamps: Timestamps{CreatedAt: now, UpdatedAt: now},
	}, nil
}

func (p *Payment) moveTo(to Status, now time.Time) error {
	if err := Transition(p.Status, to); err != nil {
		return err
	}
	p.Status = to
	p.touch(now)
	return nil
}

// Decline records a risk rejection.
func (p *Payment) Decline(now time.Time) error { return p.moveTo(StatusDeclined, now) }

// Fail records that no bank authorized the payment.
func (p *Payment) Fail(now time.Time) error { return p.moveTo(StatusFailed, now) }

// Authorize records a bank authorization of the full amount.
func (p *Payment) Authorize(now time.Time) error { return p.moveTo(StatusAuthorized, now) }

// Void cancels an uncaptured authorization.
func (p *Payment) Void(now time.Time) error { return p.moveTo(StatusVoided, now) }

// Capture claims amount (0 < amount <= Amount) of an authorized payment.
func (p *Payment) Capture(amount money.Amount, now time.Time) error {
	if err := Transition(p.Status, StatusCaptured); err != nil {
		return err
	}
	if err := p.checkAmount(amount, p.Amount); err != nil {
		return err
	}
	p.Captured = amount
	return p.moveTo(StatusCaptured, now)
}

// Refund returns part or all of the captured money.
func (p *Payment) Refund(amount money.Amount, now time.Time) error {
	left, err := p.Captured.Sub(p.Refunded)
	if err != nil {
		return err
	}
	to := StatusPartiallyRefunded
	if amount == left {
		to = StatusRefunded
	}
	if err := Transition(p.Status, to); err != nil {
		return err
	}
	if err := p.checkAmount(amount, left); err != nil {
		return err
	}
	refunded, err := p.Refunded.Add(amount)
	if err != nil {
		return err
	}
	p.Refunded = refunded
	return p.moveTo(to, now)
}

// checkAmount requires 0 < amount <= limit in the payment's currency.
func (p *Payment) checkAmount(amount, limit money.Amount) error {
	if amount.Currency() != p.Amount.Currency() || amount.Minor() <= 0 || amount.Minor() > limit.Minor() {
		return fmt.Errorf("%w: %v (limit %v)", ErrInvalidAmount, amount, limit)
	}
	return nil
}
