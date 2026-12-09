package slo_test

import (
	"math"
	"testing"
	"testing/synctest"
	"time"

	"example.com/payd/internal/slo"
)

var payments = slo.Objective{Name: "payments-available", Target: 0.999, Window: 30 * 24 * time.Hour}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// steady records perMinute events a minute, bad of them failures, for d.
func steady(t *slo.Tracker, d time.Duration, perMinute, bad uint64) {
	for range int(d / time.Minute) {
		t.Add(perMinute-bad, bad)
		time.Sleep(time.Minute)
	}
}

func TestSLOBudgetIsTheShareAllowedToFail(t *testing.T) {
	if !near(payments.Budget(), 0.001) {
		t.Fatalf("budget = %v, want 0.001", payments.Budget())
	}
}

func TestSLOErrorAndBurnRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := slo.NewTracker(payments, time.Minute)
		if tr.ErrorRate(time.Hour) != 0 || tr.BudgetRemaining() != 1 {
			t.Fatal("with no events nothing is burning")
		}
		steady(tr, time.Hour, 1000, 1) // 0.1% errors: exactly sustainable
		if r := tr.ErrorRate(time.Hour); !near(r, 0.001) {
			t.Fatalf("error rate = %v, want 0.001", r)
		}
		if b := tr.BurnRate(time.Hour); !near(b, 1) {
			t.Fatalf("burn rate = %v, want 1", b)
		}
	})
}

func TestSLOOldEventsLeaveTheWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := slo.NewTracker(slo.Objective{Target: 0.99, Window: time.Hour}, time.Minute)
		steady(tr, 10*time.Minute, 100, 100) // ten minutes of total failure
		if tr.ErrorRate(time.Hour) != 1 {
			t.Fatal("all bad so far")
		}
		steady(tr, 2*time.Hour, 100, 0)
		if tr.ErrorRate(time.Hour) != 0 || tr.BudgetRemaining() != 1 {
			t.Fatalf("two hours later the outage is out of the window: rate %v", tr.ErrorRate(time.Hour))
		}
	})
}

func TestSLOBudgetRemaining(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := slo.NewTracker(slo.Objective{Target: 0.99, Window: 10 * time.Hour}, time.Minute)
		steady(tr, 10*time.Hour, 100, 0) // 60,000 good: the budget is 600 failures
		tr.Add(0, 150)                   // a quarter of it
		if r := tr.BudgetRemaining(); math.Abs(r-0.75) > 0.01 {
			t.Fatalf("budget remaining = %v, want about 0.75", r)
		}
		tr.Add(0, 1000)
		if tr.BudgetRemaining() >= 0 {
			t.Fatal("an overspent budget is negative")
		}
	})
}

func TestSLOFastBurnPagesWithinMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := slo.NewTracker(payments, time.Minute)
		steady(tr, 72*time.Hour, 1000, 0)
		if got := tr.Firing(slo.Alerts); len(got) != 0 {
			t.Fatalf("healthy and alerting: %v", got)
		}
		// A bad deploy: 10% errors, a burn rate of 100. The 1h window
		// passes 14.4 once 2% of the month's budget is gone: 9 minutes.
		minutes := 0
		for len(tr.Firing(slo.Alerts)) == 0 {
			steady(tr, time.Minute, 1000, 100)
			minutes++
			if minutes > 60 {
				t.Fatal("a burn rate of 100 never paged")
			}
		}
		if got := tr.Firing(slo.Alerts)[0]; got.Severity != "page" || got.Burn != 14.4 {
			t.Fatalf("fired %v, want the 1h/5m page", got)
		}
		if minutes != 9 {
			t.Fatalf("paged after %d minutes, want 9", minutes)
		}

		// Rolled back: the short window clears the page within minutes,
		// though the hour still holds the bad period.
		steady(tr, 10*time.Minute, 1000, 0)
		if got := tr.Firing(slo.Alerts); len(got) != 0 {
			t.Fatalf("still firing 10 minutes after the fix: %v", got)
		}
		if tr.BurnRate(time.Hour) < 1 {
			t.Fatal("the long window still remembers the incident")
		}
	})
}

func TestSLOSlowBurnOpensATicketNotAPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := slo.NewTracker(payments, time.Minute)
		steady(tr, 72*time.Hour, 100, 0)
		// 0.2% errors for a day: burn rate 2. Bad, not urgent.
		for range 24 * 60 {
			tr.Add(998, 2)
			time.Sleep(time.Minute)
		}
		// Over 72h the burn is 2/3, so the ticket needs a little longer.
		for range 36 * 60 {
			tr.Add(998, 2)
			time.Sleep(time.Minute)
		}
		got := tr.Firing(slo.Alerts)
		if len(got) != 1 || got[0].Severity != "ticket" {
			t.Fatalf("fired %v, want only the ticket", got)
		}
	})
}
