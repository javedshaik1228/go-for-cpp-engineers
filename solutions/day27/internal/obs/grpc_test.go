package obs_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	riskv1 "example.com/payd/gen/risk/v1"
	"example.com/payd/internal/obs"
)

// recordingRisk records what the server side saw.
type recordingRisk struct {
	riskv1.UnimplementedRiskServiceServer
	deadline time.Duration
	traceID  trace.TraceID
}

func (r *recordingRisk) Check(ctx context.Context, _ *riskv1.CheckRequest) (*riskv1.CheckResponse, error) {
	if d, ok := ctx.Deadline(); ok {
		r.deadline = time.Until(d)
	}
	r.traceID = trace.SpanContextFromContext(ctx).TraceID()
	return &riskv1.CheckResponse{Score: 1}, nil
}

func TestInterceptorsPropagateDeadlineAndTrace(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rec := &recordingRisk{}
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(grpc.UnaryInterceptor(obs.ServerInterceptor(log)))
	riskv1.RegisterRiskServiceServer(srv, rec)
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	conn, err := grpc.NewClient("passthrough:///risk",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(obs.ClientInterceptor(log, 2*time.Second)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	// The caller sets no deadline; the client interceptor adds 2s, and gRPC
	// carries it to the server.
	if _, err := riskv1.NewRiskServiceClient(conn).Check(context.Background(), &riskv1.CheckRequest{}); err != nil {
		t.Fatal(err)
	}
	if rec.deadline <= 0 || rec.deadline > 2*time.Second {
		t.Errorf("server saw deadline %v, want just under 2s", rec.deadline)
	}

	spans := exp.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("got %d spans, want a client and a server span", len(spans))
	}
	for _, s := range spans {
		if s.SpanContext.TraceID() != rec.traceID || !rec.traceID.IsValid() {
			t.Errorf("span %q is in trace %s, the server saw %s: the trace context wasn't propagated",
				s.Name, s.SpanContext.TraceID(), rec.traceID)
		}
	}
}
