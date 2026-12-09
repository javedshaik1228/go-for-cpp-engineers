package sim

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	acquirerv1 "example.com/payd/gen/acquirer/v1"
	riskv1 "example.com/payd/gen/risk/v1"
	"example.com/payd/internal/money"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/risk"
)

// AcquirerServer serves a simulated bank over gRPC.
type AcquirerServer struct {
	acquirerv1.UnimplementedAcquirerServiceServer // forward compatibility: new RPCs return Unimplemented
	Bank                                          *Acquirer
}

// grpcError maps the simulator's errors to gRPC status codes.
func grpcError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrUnavailable):
		return status.Error(codes.Unavailable, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, err.Error())
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, err.Error())
	default:
		return status.Error(codes.InvalidArgument, err.Error())
	}
}

func amountOf(minor int64, currency string) (money.Amount, error) {
	c, err := money.LookupCurrency(currency)
	if err != nil {
		return money.Amount{}, status.Error(codes.InvalidArgument, err.Error())
	}
	return money.New(minor, c), nil
}

func (s *AcquirerServer) Authorize(ctx context.Context, r *acquirerv1.AuthorizeRequest) (*acquirerv1.AuthorizeResponse, error) {
	amt, err := amountOf(r.GetAmountMinor(), r.GetCurrency())
	if err != nil {
		return nil, err
	}
	res, err := s.Bank.Authorize(ctx, payment.AuthRequest{
		IdempotencyKey: r.GetIdempotencyKey(), PaymentID: r.GetPaymentId(),
		MerchantID: r.GetMerchantId(), Amount: amt, Source: r.GetSource(),
	})
	if err != nil {
		return nil, grpcError(err)
	}
	return &acquirerv1.AuthorizeResponse{
		Approved: res.Approved, Reference: res.Reference, DeclineCode: res.DeclineCode, Acquirer: res.Acquirer,
	}, nil
}

func (s *AcquirerServer) Capture(ctx context.Context, r *acquirerv1.CaptureRequest) (*acquirerv1.CaptureResponse, error) {
	amt, err := amountOf(r.GetAmountMinor(), r.GetCurrency())
	if err != nil {
		return nil, err
	}
	err = s.Bank.Capture(ctx, payment.OpRequest{IdempotencyKey: r.GetIdempotencyKey(), PaymentID: r.GetPaymentId(), Reference: r.GetReference(), Amount: amt})
	return &acquirerv1.CaptureResponse{}, grpcError(err)
}

func (s *AcquirerServer) Void(ctx context.Context, r *acquirerv1.VoidRequest) (*acquirerv1.VoidResponse, error) {
	err := s.Bank.Void(ctx, payment.OpRequest{IdempotencyKey: r.GetIdempotencyKey(), PaymentID: r.GetPaymentId(), Reference: r.GetReference()})
	return &acquirerv1.VoidResponse{}, grpcError(err)
}

func (s *AcquirerServer) Refund(ctx context.Context, r *acquirerv1.RefundRequest) (*acquirerv1.RefundResponse, error) {
	amt, err := amountOf(r.GetAmountMinor(), r.GetCurrency())
	if err != nil {
		return nil, err
	}
	err = s.Bank.Refund(ctx, payment.OpRequest{IdempotencyKey: r.GetIdempotencyKey(), PaymentID: r.GetPaymentId(), Reference: r.GetReference(), Amount: amt})
	return &acquirerv1.RefundResponse{}, grpcError(err)
}

// RiskServer serves the simulated rules engine over gRPC, with adjustable
// latency and failure rate to exercise deadlines and hedging.
type RiskServer struct {
	riskv1.UnimplementedRiskServiceServer

	mu          sync.Mutex
	latency     time.Duration
	failureRate float64
	calls       int
}

func (s *RiskServer) SetLatency(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latency = d
}

func (s *RiskServer) SetFailureRate(r float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failureRate = r
}

func (s *RiskServer) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *RiskServer) Check(ctx context.Context, r *riskv1.CheckRequest) (*riskv1.CheckResponse, error) {
	s.mu.Lock()
	s.calls++
	latency, fail := s.latency, s.failureRate > 0 && rand.Float64() < s.failureRate
	s.mu.Unlock()
	if latency > 0 {
		t := time.NewTimer(latency)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		case <-t.C:
		}
	}
	if fail {
		return nil, status.Error(codes.Unavailable, "sim: risk checker unavailable")
	}
	amt, err := amountOf(r.GetAmountMinor(), r.GetCurrency())
	if err != nil {
		return nil, err
	}
	sig := RulesScore(risk.Request{PaymentID: r.GetPaymentId(), MerchantID: r.GetMerchantId(), Amount: amt, Source: r.GetSource()})
	return &riskv1.CheckResponse{Score: int32(sig.Score), Reason: sig.Reason}, nil
}
