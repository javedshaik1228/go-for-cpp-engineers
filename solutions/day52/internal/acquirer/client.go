// Package acquirer talks to banks: a gRPC client per bank, and a Router
// that picks a healthy bank, trips circuit breakers, and retries safely.
package acquirer

import (
	"context"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	acquirerv1 "example.com/payd/gen/acquirer/v1"
	"example.com/payd/internal/payment"
)

// ErrOutcomeUnknown means the call may or may not have happened at the
// bank (a timeout after the request was sent). Only a retry with the same
// idempotency key, to the same bank, is safe. It matches
// payment.ErrOutcomeUnknown, which the HTTP layer maps to 504.
var ErrOutcomeUnknown = fmt.Errorf("acquirer: %w", payment.ErrOutcomeUnknown)

// Client is one bank over gRPC, as a payment.Acquirer.
type Client struct {
	name string
	rpc  acquirerv1.AcquirerServiceClient
}

var _ payment.Acquirer = (*Client)(nil)

func NewClient(name string, rpc acquirerv1.AcquirerServiceClient) *Client {
	return &Client{name: name, rpc: rpc}
}

// classify turns a gRPC status into the error vocabulary the Router needs.
//
// Unavailable is treated as "never reached the bank". That's this
// simulator's contract. With a real bank you'd only trust it for errors
// raised before the request left the process (connection refused, the
// breaker); a dropped connection mid-call is ambiguous.
func (c *Client) classify(op string, err error) error {
	if err == nil {
		return nil
	}
	switch status.Code(err) {
	// Two %w verbs (Go 1.20+): errors.Is matches our sentinel and
	// status.Code still finds the gRPC status underneath.
	case codes.Unavailable:
		return fmt.Errorf("%s %s: %w: %w", c.name, op, payment.ErrAcquirerUnavailable, err)
	case codes.DeadlineExceeded, codes.Canceled, codes.Unknown, codes.Internal:
		return fmt.Errorf("%s %s: %w: %w", c.name, op, ErrOutcomeUnknown, err)
	default: // InvalidArgument and friends: our bug, never retry
		return fmt.Errorf("%s %s: %w", c.name, op, err)
	}
}

func (c *Client) Authorize(ctx context.Context, r payment.AuthRequest) (payment.AuthResult, error) {
	res, err := c.rpc.Authorize(ctx, &acquirerv1.AuthorizeRequest{
		IdempotencyKey: r.IdempotencyKey, PaymentId: r.PaymentID, MerchantId: r.MerchantID,
		AmountMinor: r.Amount.Minor(), Currency: r.Amount.Currency().Code(), Source: r.Source,
	})
	if err != nil {
		return payment.AuthResult{}, c.classify("authorize", err)
	}
	return payment.AuthResult{Approved: res.GetApproved(), Acquirer: c.name, Reference: res.GetReference(), DeclineCode: res.GetDeclineCode()}, nil
}

func (c *Client) Capture(ctx context.Context, r payment.OpRequest) error {
	_, err := c.rpc.Capture(ctx, &acquirerv1.CaptureRequest{
		IdempotencyKey: r.IdempotencyKey, PaymentId: r.PaymentID, Reference: r.Reference,
		AmountMinor: r.Amount.Minor(), Currency: r.Amount.Currency().Code(),
	})
	return c.classify("capture", err)
}

func (c *Client) Void(ctx context.Context, r payment.OpRequest) error {
	_, err := c.rpc.Void(ctx, &acquirerv1.VoidRequest{IdempotencyKey: r.IdempotencyKey, PaymentId: r.PaymentID, Reference: r.Reference})
	return c.classify("void", err)
}

func (c *Client) Refund(ctx context.Context, r payment.OpRequest) error {
	_, err := c.rpc.Refund(ctx, &acquirerv1.RefundRequest{
		IdempotencyKey: r.IdempotencyKey, PaymentId: r.PaymentID, Reference: r.Reference,
		AmountMinor: r.Amount.Minor(), Currency: r.Amount.Currency().Code(),
	})
	return c.classify("refund", err)
}
