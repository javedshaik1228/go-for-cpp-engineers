package risk

import (
	"context"
	"fmt"

	riskv1 "example.com/payd/gen/risk/v1"
)

// GRPC adapts a remote RiskService to a Checker. The engine doesn't know
// or care that the check now crosses the network: its deadline travels
// with ctx (gRPC sends it as the grpc-timeout header), and cancellation
// reaches the server too.
func GRPC(name string, client riskv1.RiskServiceClient) Checker {
	return grpcChecker{name: name, client: client}
}

type grpcChecker struct {
	name   string
	client riskv1.RiskServiceClient
}

func (g grpcChecker) Name() string { return g.name }

func (g grpcChecker) Check(ctx context.Context, req Request) (Signal, error) {
	res, err := g.client.Check(ctx, &riskv1.CheckRequest{
		PaymentId:   req.PaymentID,
		MerchantId:  req.MerchantID,
		AmountMinor: req.Amount.Minor(),
		Currency:    req.Amount.Currency().Code(),
		Source:      req.Source,
	})
	if err != nil {
		return Signal{}, fmt.Errorf("risk: %s: %w", g.name, err)
	}
	return Signal{Checker: g.name, Score: int(res.GetScore()), Reason: res.GetReason()}, nil
}
