package main

import (
	"fmt"
	"strconv"
	"testing"
)

type point struct{ x, y int }

var (
	sinkAny any
	sinkStr string
	n       = 123456 // package variables, so the compiler can't fold constants
	small   = 7
)

// testing.AllocsPerRun counts heap allocations per call: the cheapest way to
// pin a hot path's allocation budget in a test (S2 uses it on the ledger).
func TestAllocations(t *testing.T) {
	cases := []struct {
		name string
		f    func()
	}{
		{"strconv.Itoa(small)", func() { sinkStr = strconv.Itoa(small) }},
		{"strconv.Itoa(n)", func() { sinkStr = strconv.Itoa(n) }},
		{"box small int in any", func() { sinkAny = small }},
		{"box large int in any", func() { sinkAny = n }},
		{"box struct in any", func() { sinkAny = point{n, small} }},
		{"fmt.Sprint(n)", func() { sinkStr = fmt.Sprint(n) }},
		{"make([]byte, 64), local", func() { b := make([]byte, 64); b[0] = 1 }},
	}
	for _, c := range cases {
		t.Logf("%-26s %v allocs/op", c.name, testing.AllocsPerRun(1000, c.f))
	}
}
