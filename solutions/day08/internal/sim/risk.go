package sim

import (
	"context"
	"time"

	"example.com/payd/internal/risk"
)

// RulesScore is the simulated rules engine: TokenRisky scores 95, and
// larger amounts score a little higher (1 point per 10,000 minor units,
// capped at 60).
func RulesScore(req risk.Request) risk.Signal {
	if req.Source == TokenRisky {
		return risk.Signal{Score: 95, Reason: "known risky token"}
	}
	return risk.Signal{Score: min(int(req.Amount.Minor()/10000), 60)}
}

// Rules is RulesScore as a Checker that answers after latency.
func Rules(name string, latency time.Duration) risk.Checker {
	return risk.Func(name, func(ctx context.Context, req risk.Request) (risk.Signal, error) {
		if latency > 0 {
			t := time.NewTimer(latency)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return risk.Signal{}, ctx.Err()
			case <-t.C:
			}
		}
		sig := RulesScore(req)
		sig.Checker = name
		return sig, nil
	})
}
