package httpapi_test

import (
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestPayouts(t *testing.T) {
	e := newEnv(t, nil)
	if r := e.do(t, "POST", "/v1/payments", key42, `{"amount": 10000, "currency": "JPY", "source": "tok_ok"}`); r.code != 201 {
		t.Fatalf("create: %d %s", r.code, r.raw)
	}
	// Owed: ¥9,700 after the 3% fee.
	r := e.do(t, "POST", "/v1/payouts", key42, `{"amount": 9000, "currency": "JPY"}`)
	if r.code != http.StatusCreated || !strings.HasPrefix(r.str("id"), "po_") || r.num("amount") != 9000 {
		t.Fatalf("payout: %d %s", r.code, r.raw)
	}
	r = e.do(t, "POST", "/v1/payouts", key42, `{"amount": 701, "currency": "JPY"}`)
	if r.code != http.StatusUnprocessableEntity || !strings.HasSuffix(r.str("type"), "/insufficient-funds") {
		t.Errorf("payout over the balance: %d %s; want 422 insufficient-funds", r.code, r.raw)
	}
	// A merchant with no balance at all gets the same answer, not a 500.
	if r := e.do(t, "POST", "/v1/payouts", key77, `{"amount": 1, "currency": "JPY"}`); r.code != http.StatusUnprocessableEntity {
		t.Errorf("payout with no balance: %d %s", r.code, r.raw)
	}
	b := e.do(t, "GET", "/v1/balance", key42, "")
	if bs, _ := b.body["balances"].([]any); len(bs) != 1 || bs[0].(map[string]any)["amount"] != float64(700) {
		t.Errorf("balance after payout = %s, want JPY 700", b.raw)
	}
	if r := e.do(t, "POST", "/v1/payouts", key42, `{"amount": 0, "currency": "JPY"}`); r.code != http.StatusBadRequest {
		t.Errorf("zero payout: %d", r.code)
	}
}

// The Day 10 drill, end to end: payouts racing for one balance.
func TestConcurrentPayoutsNeverOverdraw(t *testing.T) {
	e := newEnv(t, nil)
	if r := e.do(t, "POST", "/v1/payments", key42, `{"amount": 10000, "currency": "JPY", "source": "tok_ok"}`); r.code != 201 {
		t.Fatalf("create: %d %s", r.code, r.raw)
	}
	var paid, refused atomic.Int64
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			switch r := e.do(t, "POST", "/v1/payouts", key42, `{"amount": 1000, "currency": "JPY"}`); r.code {
			case http.StatusCreated:
				paid.Add(1)
			case http.StatusUnprocessableEntity:
				refused.Add(1)
			default:
				t.Errorf("payout: %d %s", r.code, r.raw)
			}
		})
	}
	wg.Wait()
	if paid.Load() != 9 || refused.Load() != 11 { // ¥9,700 owed: nine payouts of ¥1,000
		t.Errorf("%d payouts paid, %d refused; want 9 and 11", paid.Load(), refused.Load())
	}
}
