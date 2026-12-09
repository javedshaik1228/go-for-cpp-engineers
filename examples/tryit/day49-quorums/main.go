package main

import "fmt"

// For N replicas, check every possible write set of size W against every
// read set of size R: does each read see at least one replica that took
// the write?

// subsets returns every set of k replicas out of n, as bitmasks.
func subsets(n, k int) []int {
	var out []int
	for m := range 1 << n {
		bits := 0
		for i := range n {
			if m&(1<<i) != 0 {
				bits++
			}
		}
		if bits == k {
			out = append(out, m)
		}
	}
	return out
}

func main() {
	const n = 3
	for _, c := range []struct{ w, r int }{{1, 1}, {1, 3}, {2, 2}, {3, 1}, {2, 1}} {
		misses, total := 0, 0
		for _, w := range subsets(n, c.w) {
			for _, r := range subsets(n, c.r) {
				total++
				if w&r == 0 {
					misses++ // this read set shares no replica with the write
				}
			}
		}
		fmt.Printf("N=%d W=%d R=%d  R+W>N: %-5v  reads that miss the write: %d of %d\n",
			n, c.w, c.r, c.r+c.w > n, misses, total)
	}
	// Try it: N=5. Which W and R tolerate two replicas down for both reads
	// and writes?
}
