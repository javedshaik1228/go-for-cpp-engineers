package reserve_test

// Acceptance tests for Day 62's take-home. They talk to the service only
// through reserve.New(...).Handler(), so any design that keeps that
// constructor passes them.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"example.com/examples/interview/reserve"
)

type client struct {
	t *testing.T
	h http.Handler
}

func newClient(t *testing.T, stock map[string]int) client {
	return client{t, reserve.New(stock, 10*time.Minute).Handler()}
}

func (c client) do(method, path, body string, header ...string) (int, map[string]any) {
	c.t.Helper()
	req := httptest.NewRequestWithContext(c.t.Context(), method, path, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			c.t.Fatalf("%s %s: body isn't JSON: %q", method, path, rec.Body.String())
		}
	}
	return rec.Code, out
}

func (c client) reserve(sku string, qty int, header ...string) (int, map[string]any) {
	return c.do(http.MethodPost, "/reservations", fmt.Sprintf(`{"sku":%q,"quantity":%d}`, sku, qty), header...)
}

func (c client) available(sku string) int {
	c.t.Helper()
	code, it := c.do(http.MethodGet, "/items/"+sku, "")
	if code != http.StatusOK {
		c.t.Fatalf("GET /items/%s = %d", sku, code)
	}
	return int(it["available"].(float64))
}

func TestReserveHoldsStock(t *testing.T) {
	c := newClient(t, map[string]int{"tee": 5})
	code, r := c.reserve("tee", 2)
	if code != http.StatusCreated || r["state"] != "held" || r["id"] == "" {
		t.Fatalf("reserve = %d %v", code, r)
	}
	if got := c.available("tee"); got != 3 {
		t.Fatalf("available = %d, want 3", got)
	}
	if code, _ := c.reserve("tee", 4); code != http.StatusConflict {
		t.Fatalf("reserving 4 of 3 available = %d, want 409", code)
	}
}

func TestReserveValidates(t *testing.T) {
	c := newClient(t, map[string]int{"tee": 5})
	for _, body := range []string{``, `{}`, `{"sku":"tee","quantity":0}`, `{"sku":"tee","quantity":-1}`, `{"sku":"tee","quantity":1,"x":1}`, `not json`} {
		if code, _ := c.do(http.MethodPost, "/reservations", body); code != http.StatusBadRequest {
			t.Errorf("body %q = %d, want 400", body, code)
		}
	}
	if code, _ := c.reserve("hat", 1); code != http.StatusNotFound {
		t.Errorf("unknown sku = %d, want 404", code)
	}
}

func TestConfirmSellsAndCancelReleases(t *testing.T) {
	c := newClient(t, map[string]int{"tee": 5})
	_, a := c.reserve("tee", 2)
	_, b := c.reserve("tee", 1)

	if code, r := c.do(http.MethodPost, "/reservations/"+a["id"].(string)+"/confirm", ""); code != http.StatusOK || r["state"] != "confirmed" {
		t.Fatalf("confirm = %d %v", code, r)
	}
	if code, _ := c.do(http.MethodPost, "/reservations/"+a["id"].(string)+"/confirm", ""); code != http.StatusOK {
		t.Fatal("confirming twice is fine")
	}
	if code, _ := c.do(http.MethodDelete, "/reservations/"+a["id"].(string), ""); code != http.StatusConflict {
		t.Fatalf("cancelling a confirmed reservation = %d, want 409", code)
	}
	if code, _ := c.do(http.MethodDelete, "/reservations/"+b["id"].(string), ""); code != http.StatusNoContent {
		t.Fatalf("cancel = %d, want 204", code)
	}
	_, it := c.do(http.MethodGet, "/items/tee", "")
	if it["stock"].(float64) != 3 || it["reserved"].(float64) != 0 || it["available"].(float64) != 3 {
		t.Fatalf("after one sale of 2 and one cancel: %v", it)
	}
	if code, _ := c.do(http.MethodPost, "/reservations/rsv_nope/confirm", ""); code != http.StatusNotFound {
		t.Fatalf("unknown reservation = %d, want 404", code)
	}
}

func TestExpiredReservationsReleaseStock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newClient(t, map[string]int{"tee": 1})
		_, r := c.reserve("tee", 1)
		if c.available("tee") != 0 {
			t.Fatal("held")
		}
		time.Sleep(10 * time.Minute)
		if got := c.available("tee"); got != 1 {
			t.Fatalf("after the TTL available = %d, want 1 with no call needed", got)
		}
		if code, _ := c.do(http.MethodPost, "/reservations/"+r["id"].(string)+"/confirm", ""); code != http.StatusGone {
			t.Fatalf("confirming an expired reservation = %d, want 410", code)
		}
		if code, got := c.do(http.MethodGet, "/reservations/"+r["id"].(string), ""); code != http.StatusOK || got["state"] != "expired" {
			t.Fatalf("GET expired = %d %v", code, got)
		}
	})
}

func TestIdempotencyKeyMakesRetriesSafe(t *testing.T) {
	c := newClient(t, map[string]int{"tee": 5})
	_, first := c.reserve("tee", 2, "Idempotency-Key", "k1")
	code, again := c.reserve("tee", 2, "Idempotency-Key", "k1")
	if code != http.StatusCreated || again["id"] != first["id"] {
		t.Fatalf("retry = %d %v, want the same reservation %v", code, again["id"], first["id"])
	}
	if got := c.available("tee"); got != 3 {
		t.Fatalf("a retried request held stock twice: available = %d", got)
	}
	if code, _ := c.reserve("tee", 3, "Idempotency-Key", "k1"); code != http.StatusBadRequest {
		t.Fatalf("the same key with a different body = %d, want 400", code)
	}
}

func TestNeverOversellsUnderConcurrency(t *testing.T) {
	c := newClient(t, map[string]int{"tee": 50})
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			if code, _ := c.reserve("tee", 1); code == http.StatusCreated {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 50 {
		t.Fatalf("%d of 200 concurrent reservations succeeded for 50 units", won.Load())
	}
	if c.available("tee") != 0 {
		t.Fatal("nothing should be left")
	}
}

func TestSweepForgetsOldReservations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := reserve.New(map[string]int{"tee": 5}, time.Minute)
		for range 3 {
			if _, err := s.Reserve("tee", 1, ""); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(2 * time.Minute)
		if n := s.Sweep(time.Minute); n != 0 {
			t.Fatalf("swept %d: they ended only a minute ago", n)
		}
		time.Sleep(time.Minute)
		if n := s.Sweep(time.Minute); n != 3 {
			t.Fatalf("swept %d, want 3", n)
		}
	})
}
