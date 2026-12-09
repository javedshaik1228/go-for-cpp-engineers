// Command load drives concurrent requests against payd and summarizes throughput,
// status codes, and latency percentiles (p50, p95, p99).
package main

import (
	"bytes"
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type config struct {
	URL      string
	APIKey   string
	Workers  int
	Duration time.Duration
	Amount   int64
	Currency string
	Source   string
}

type summary struct {
	Total    int
	Errors   int
	Statuses map[int]int
	Elapsed  time.Duration
	P50      time.Duration
	P95      time.Duration
	P99      time.Duration
	Max      time.Duration
}

func main() {
	var cfg config
	flag.StringVar(&cfg.URL, "url", "http://127.0.0.1:8080", "payd API base URL")
	flag.StringVar(&cfg.APIKey, "api-key", "payd_sk_test_dev_m42", "merchant API key")
	flag.IntVar(&cfg.Workers, "workers", 8, "concurrent load workers")
	flag.DurationVar(&cfg.Duration, "duration", 5*time.Second, "load test duration")
	flag.Int64Var(&cfg.Amount, "amount", 2500, "payment amount in minor units")
	flag.StringVar(&cfg.Currency, "currency", "USD", "ISO 4217 currency code")
	flag.StringVar(&cfg.Source, "source", "tok_ok", "payment source token")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runCtx, cancel := context.WithTimeout(ctx, cfg.Duration)
	defer cancel()

	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        max(cfg.Workers*2, 32),
			MaxIdleConnsPerHost: max(cfg.Workers*2, 32),
			IdleConnTimeout:     30 * time.Second,
		},
	}
	defer client.CloseIdleConnections()

	res := runLoad(runCtx, client, cfg)
	rps := float64(res.Total) / max(res.Elapsed.Seconds(), 0.001)
	fmt.Printf("requests=%d errors=%d rps=%.1f elapsed=%s p50=%s p95=%s p99=%s max=%s statuses=%v\n",
		res.Total, res.Errors, rps, res.Elapsed.Round(time.Millisecond),
		res.P50.Round(time.Microsecond), res.P95.Round(time.Microsecond),
		res.P99.Round(time.Microsecond), res.Max.Round(time.Microsecond), res.Statuses)
}

func runLoad(ctx context.Context, client *http.Client, cfg config) summary {
	workers := max(cfg.Workers, 1)
	payload := fmt.Appendf(nil, `{"amount":%d,"currency":%q,"source":%q}`, cfg.Amount, cfg.Currency, cfg.Source)
	endpoint := cfg.URL + "/v1/payments"
	runTag := time.Now().UnixNano()

	var (
		seq      atomic.Int64
		mu       sync.Mutex
		lat      []time.Duration
		errorsN  int
		statuses = make(map[int]int)
	)
	started := time.Now()
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for ctx.Err() == nil {
				n := seq.Add(1)
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
				if err != nil {
					return
				}
				req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Idempotency-Key", fmt.Sprintf("load-%d-%d", runTag, n))

				t0 := time.Now()
				resp, err := client.Do(req)
				d := time.Since(t0)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					mu.Lock()
					errorsN++
					mu.Unlock()
					continue
				}
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
				_ = resp.Body.Close()

				mu.Lock()
				statuses[resp.StatusCode]++
				lat = append(lat, d)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(started)
	return summarize(lat, statuses, errorsN, elapsed)
}

func summarize(lat []time.Duration, statuses map[int]int, errs int, elapsed time.Duration) summary {
	slices.SortFunc(lat, cmp.Compare)
	out := summary{
		Total:    len(lat) + errs,
		Errors:   errs,
		Statuses: statuses,
		Elapsed:  elapsed,
	}
	if len(lat) > 0 {
		out.P50 = percentile(lat, 50)
		out.P95 = percentile(lat, 95)
		out.P99 = percentile(lat, 99)
		out.Max = lat[len(lat)-1]
	}
	return out
}

func percentile(sorted []time.Duration, pct int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := (pct * (len(sorted) - 1)) / 100
	return sorted[idx]
}
