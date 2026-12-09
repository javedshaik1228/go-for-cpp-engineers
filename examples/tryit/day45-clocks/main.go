package main

import "fmt"

// Two replicas whose wall clocks disagree by 300ms. A sends a message to B.
// Stamp events three ways and see which orderings survive.

type lamport struct{ t uint64 }

func (l *lamport) tick() uint64 { l.t++; return l.t }

func (l *lamport) witness(remote uint64) uint64 {
	l.t = max(l.t, remote) + 1
	return l.t
}

type hlc struct {
	wall    int64
	logical uint32
}

// now stamps a local event, given the physical clock reading pt.
func (h *hlc) now(pt int64) hlc {
	if pt > h.wall {
		h.wall, h.logical = pt, 0
	} else {
		h.logical++
	}
	return *h
}

// update stamps a receive of a message stamped r.
func (h *hlc) update(pt int64, r hlc) hlc {
	switch {
	case pt > h.wall && pt > r.wall:
		h.wall, h.logical = pt, 0
	case r.wall > h.wall:
		h.wall, h.logical = r.wall, r.logical+1
	case h.wall > r.wall:
		h.logical++
	default:
		h.logical = max(h.logical, r.logical) + 1
	}
	return *h
}

func main() {
	const aWall, bWall = 10_300, 10_000 // ms; B's clock runs 300ms slow

	// Wall clocks: the receive looks older than the send.
	fmt.Println("wall:    send", aWall, " receive", bWall, " receive after send?", bWall > aWall)

	// Lamport: ordered, but the numbers mean nothing in real time.
	var la, lb lamport
	la.tick()
	send := la.tick()
	recv := lb.witness(send)
	fmt.Println("lamport: send", send, "     receive", recv, "     receive after send?", recv > send)

	// HLC: ordered, and still close to wall time.
	var ha, hb hlc
	s := ha.now(aWall)
	r := hb.update(bWall, s)
	after := r.wall > s.wall || (r.wall == s.wall && r.logical > s.logical)
	fmt.Printf("hlc:     send %d+%d  receive %d+%d  receive after send? %v\n", s.wall, s.logical, r.wall, r.logical, after)

	// Try it: make B's clock 300ms fast instead (bWall = 10_600).
}
