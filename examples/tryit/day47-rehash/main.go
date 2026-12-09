package main

import (
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
)

func hash(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	x := h.Sum64() // a finalizer spreads FNV's output (splitmix64)
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	return x ^ x>>31
}

type point struct {
	h    uint64
	node int
}

// ring puts vnodes points per node on the circle, sorted.
func ring(nodes, vnodes int) []point {
	var ps []point
	for n := range nodes {
		for v := range vnodes {
			ps = append(ps, point{hash(fmt.Sprint("node", n, "#", v)), n})
		}
	}
	slices.SortFunc(ps, func(a, b point) int {
		if a.h < b.h {
			return -1
		}
		return 1
	})
	return ps
}

func owner(ps []point, key string) int {
	h := hash(key)
	i, _ := slices.BinarySearchFunc(ps, h, func(p point, h uint64) int {
		if p.h < h {
			return -1
		} else if p.h > h {
			return 1
		}
		return 0
	})
	return ps[i%len(ps)].node
}

func main() {
	const keys = 100_000
	before, after := ring(4, 100), ring(5, 100)
	movedMod, movedRing := 0, 0
	for i := range keys {
		k := "m_" + strconv.Itoa(i)
		h := hash(k)
		if h%4 != h%5 {
			movedMod++
		}
		if owner(before, k) != owner(after, k) {
			movedRing++
		}
	}
	fmt.Printf("adding a 5th node to 4:\n")
	fmt.Printf("  hash mod N moves   %5.1f%% of keys\n", 100*float64(movedMod)/keys)
	fmt.Printf("  the hash ring moves %5.1f%% (ideal: 20%%)\n", 100*float64(movedRing)/keys)

	// Try it: change the 100 virtual nodes to 1 and look at the balance.
	count := map[int]int{}
	for i := range keys {
		count[owner(after, "m_"+strconv.Itoa(i))]++
	}
	fmt.Println("keys per node with 5 nodes:", count)
}
