package risk_test

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	riskv1 "example.com/payd/gen/risk/v1"
	"example.com/payd/internal/money"
	"example.com/payd/internal/risk"
	"example.com/payd/internal/sim"
)

func startRisk(t *testing.T, latency time.Duration) (*sim.RiskServer, riskv1.RiskServiceClient) {
	t.Helper()
	s := &sim.RiskServer{}
	s.SetLatency(latency)
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	riskv1.RegisterRiskServiceServer(srv, s)
	go func() { _ = srv.Serve(lis) }()
	conn, err := grpc.NewClient("passthrough:///risk",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(); srv.Stop() })
	return s, riskv1.NewRiskServiceClient(conn)
}

func TestGRPCChecker(t *testing.T) {
	_, client := startRisk(t, 0)
	c := risk.GRPC("rules", client)
	sig, err := c.Check(t.Context(), risk.Request{PaymentID: "pay_1", Amount: money.New(10000, money.JPY), Source: sim.TokenRisky})
	if err != nil || sig.Score != 95 || sig.Checker != "rules" {
		t.Errorf("Check = %+v, %v", sig, err)
	}
}

// Hedging across two gRPC replicas: the slow one is abandoned, and the
// engine's deadline travels to the server as the gRPC timeout.
func TestHedgedGRPCReplicas(t *testing.T) {
	slow, slowClient := startRisk(t, 2*time.Second)
	_, fastClient := startRisk(t, 5*time.Millisecond)
	e := &risk.Engine{
		DeclineAt: 80, Timeout: 500 * time.Millisecond,
		Checkers: []risk.Checker{risk.Hedged("rules", 50*time.Millisecond,
			risk.GRPC("rules-a", slowClient), risk.GRPC("rules-b", fastClient))},
	}
	start := time.Now()
	d, err := e.Evaluate(t.Context(), risk.Request{PaymentID: "pay_1", Amount: money.New(100, money.JPY), Source: sim.TokenOK})
	if err != nil || !d.Allow || len(d.Missing) != 0 {
		t.Fatalf("Evaluate = %+v, %v", d, err)
	}
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Errorf("took %v: the hedge should answer shortly after its 50ms delay", elapsed)
	}
	if slow.Calls() != 1 {
		t.Errorf("slow replica calls = %d", slow.Calls())
	}
}
