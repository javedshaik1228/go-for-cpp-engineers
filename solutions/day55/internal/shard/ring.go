// Package shard spreads keys (merchant IDs) across replicas and moves them
// when replicas come and go.
//
// Ring is consistent hashing: each node owns many points ("virtual nodes")
// on a circle of 2^64 hashes, and a key belongs to the first node point at
// or after the key's hash. Adding a node takes over only the arcs in front
// of its new points, about 1/N of the keys, all of them moving to the new
// node; with hash(key) mod N almost every key would move.
package shard

import (
	"cmp"
	"hash/fnv"
	"slices"
	"strconv"
	"sync"
)

// Hash maps s to a point on the ring. It's FNV-1a followed by a 64-bit
// finalizer: FNV alone leaves keys that differ in their last byte close
// together, and similar names ("payd-1#0", "payd-1#1") would cluster.
func Hash(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s)) // hash writes never fail
	return mix(h.Sum64())
}

// mix is the splitmix64 finalizer: every input bit affects every output bit.
func mix(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

type point struct {
	hash uint64
	node string
}

// Ring is a consistent-hash ring. It's safe for concurrent use.
type Ring struct {
	vnodes int

	mu     sync.RWMutex
	points []point // sorted by hash
	nodes  map[string]bool
}

// NewRing returns an empty ring that gives each node vnodes points
// (at least 1). A hundred or so evens out the load.
func NewRing(vnodes int) *Ring {
	return &Ring{vnodes: max(vnodes, 1), nodes: make(map[string]bool)}
}

// Add puts node on the ring. Adding a node twice changes nothing.
func (r *Ring) Add(node string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.nodes[node] {
		return
	}
	r.nodes[node] = true
	for i := range r.vnodes {
		r.points = append(r.points, point{Hash(node + "#" + strconv.Itoa(i)), node})
	}
	slices.SortFunc(r.points, func(a, b point) int {
		// Equal hashes are astronomically rare; the node name breaks the tie
		// so every replica builds the same ring.
		return cmp.Or(cmp.Compare(a.hash, b.hash), cmp.Compare(a.node, b.node))
	})
}

// Remove takes node off the ring; its keys pass to the next points along.
func (r *Ring) Remove(node string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.nodes[node] {
		return
	}
	delete(r.nodes, node)
	r.points = slices.DeleteFunc(r.points, func(p point) bool { return p.node == node })
}

// Nodes returns the nodes on the ring, sorted.
func (r *Ring) Nodes() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.nodes))
	for n := range r.nodes {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// Owner returns the node that owns key, or "" on an empty ring.
func (r *Ring) Owner(key string) string {
	if o := r.Owners(key, 1); len(o) > 0 {
		return o[0]
	}
	return ""
}

// Owners returns up to n distinct nodes for key, walking clockwise from its
// hash: the owner first, then the replicas. This is the preference list a
// replicated store writes to.
func (r *Ring) Owners(key string, n int) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.points) == 0 || n <= 0 {
		return nil
	}
	n = min(n, len(r.nodes))
	h := Hash(key)
	i, _ := slices.BinarySearchFunc(r.points, h, func(p point, h uint64) int { return cmp.Compare(p.hash, h) })
	out := make([]string, 0, n)
	for j := 0; len(out) < n; j++ {
		p := r.points[(i+j)%len(r.points)]
		if !slices.Contains(out, p.node) {
			out = append(out, p.node)
		}
	}
	return out
}
