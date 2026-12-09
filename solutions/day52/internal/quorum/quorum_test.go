package quorum_test

import (
	"context"
	"errors"
	"testing"

	"example.com/payd/internal/hlc"
	"example.com/payd/internal/quorum"
)

func cluster(t *testing.T, n, w, r int) (*quorum.Store, []*quorum.MemReplica) {
	t.Helper()
	mems := make([]*quorum.MemReplica, n)
	reps := make([]quorum.Replica, n)
	for i := range mems {
		mems[i] = quorum.NewMemReplica()
		reps[i] = mems[i]
	}
	s, err := quorum.New(reps, w, r, hlc.New(nil, 0))
	if err != nil {
		t.Fatal(err)
	}
	return s, mems
}

func TestNewChecksWAndR(t *testing.T) {
	reps := []quorum.Replica{quorum.NewMemReplica(), quorum.NewMemReplica(), quorum.NewMemReplica()}
	for _, c := range [][2]int{{0, 2}, {2, 0}, {4, 1}, {1, 4}} {
		if _, err := quorum.New(reps, c[0], c[1], hlc.New(nil, 0)); err == nil {
			t.Errorf("W=%d R=%d over 3 replicas should be refused", c[0], c[1])
		}
	}
	s, _ := quorum.New(reps, 2, 2, hlc.New(nil, 0))
	weak, _ := quorum.New(reps, 1, 1, hlc.New(nil, 0))
	if !s.Strong() || weak.Strong() {
		t.Fatal("Strong reports R + W > N")
	}
}

func TestWriteAndReadThroughAQuorum(t *testing.T) {
	s, _ := cluster(t, 3, 2, 2)
	ctx := t.Context()
	if _, ok, err := s.Get(ctx, "m_1"); ok || err != nil {
		t.Fatalf("missing key: ok=%v err=%v", ok, err)
	}
	if err := s.Put(ctx, "m_1", "limit=100"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "m_1", "limit=200"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.Get(ctx, "m_1"); err != nil || !ok || v != "limit=200" {
		t.Fatalf("Get = %q, %v, %v; want limit=200", v, ok, err)
	}
}

func TestOneReplicaDownStillServes(t *testing.T) {
	s, mems := cluster(t, 3, 2, 2)
	ctx := t.Context()
	mems[2].SetDown(true)
	if err := s.Put(ctx, "m_1", "v1"); err != nil {
		t.Fatalf("W=2 with 2 of 3 up: %v", err)
	}
	if v, _, err := s.Get(ctx, "m_1"); err != nil || v != "v1" {
		t.Fatalf("R=2 with 2 of 3 up: %q, %v", v, err)
	}
}

func TestTwoReplicasDownIsNoQuorum(t *testing.T) {
	s, mems := cluster(t, 3, 2, 2)
	ctx := t.Context()
	mems[1].SetDown(true)
	mems[2].SetDown(true)
	if err := s.Put(ctx, "m_1", "v1"); !errors.Is(err, quorum.ErrNoQuorum) {
		t.Fatalf("Put with 1 of 3 up: err = %v, want ErrNoQuorum", err)
	}
	if !errors.Is(s.Put(ctx, "m_1", "v1"), quorum.ErrDown) {
		t.Fatal("the quorum error should wrap the replicas' errors")
	}
	if _, _, err := s.Get(ctx, "m_1"); !errors.Is(err, quorum.ErrNoQuorum) {
		t.Fatalf("Get with 1 of 3 up: err = %v, want ErrNoQuorum", err)
	}
}

func TestOverlappingQuorumsSeeTheLatestWrite(t *testing.T) {
	s, mems := cluster(t, 3, 2, 2)
	ctx := t.Context()
	if err := s.Put(ctx, "m_1", "old"); err != nil {
		t.Fatal(err)
	}
	// The new write reaches replicas 0 and 1 only.
	mems[2].SetDown(true)
	if err := s.Put(ctx, "m_1", "new"); err != nil {
		t.Fatal(err)
	}
	// Now replica 0 is down and 2 is back with the old value: the read
	// quorum {1, 2} still overlaps the write quorum {0, 1} in replica 1.
	mems[2].SetDown(false)
	mems[0].SetDown(true)
	if v, _, err := s.Get(ctx, "m_1"); err != nil || v != "new" {
		t.Fatalf("Get = %q, %v; want new", v, err)
	}
}

func TestReadRepairFixesStaleReplicas(t *testing.T) {
	s, mems := cluster(t, 3, 2, 2)
	ctx := t.Context()
	mems[2].SetDown(true)
	if err := s.Put(ctx, "m_1", "v1"); err != nil {
		t.Fatal(err)
	}
	mems[2].SetDown(false)
	if _, ok, _ := mems[2].Get(ctx, "m_1"); ok {
		t.Fatal("replica 2 missed the write")
	}
	if _, _, err := s.Get(ctx, "m_1"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := mems[2].Get(ctx, "m_1"); !ok || v.Value != "v1" {
		t.Fatalf("after a read, replica 2 has %+v, %v; want v1 repaired", v, ok)
	}
}

func TestReplicaKeepsTheNewerVersion(t *testing.T) {
	r := quorum.NewMemReplica()
	ctx := context.Background()
	newer := quorum.Versioned{Value: "new", Version: hlc.Timestamp{Wall: 2}}
	older := quorum.Versioned{Value: "old", Version: hlc.Timestamp{Wall: 1}}
	if err := r.Put(ctx, "k", newer); err != nil {
		t.Fatal(err)
	}
	if err := r.Put(ctx, "k", older); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := r.Get(ctx, "k"); v.Value != "new" {
		t.Fatalf("a late, older write replaced the newer one: %q", v.Value)
	}
}

func TestWeakQuorumCanReadStale(t *testing.T) {
	s, mems := cluster(t, 3, 1, 1)
	ctx := t.Context()
	mems[1].SetDown(true)
	mems[2].SetDown(true)
	if err := s.Put(ctx, "m_1", "v1"); err != nil {
		t.Fatal(err)
	}
	// Only replica 0 has it. With R=1, a read that reaches only 1 and 2
	// finds nothing: R + W = 2 is not more than N = 3.
	mems[0].SetDown(true)
	mems[1].SetDown(false)
	mems[2].SetDown(false)
	if _, ok, err := s.Get(ctx, "m_1"); err != nil || ok {
		t.Fatalf("Get = ok %v, err %v; with no overlap the write is invisible", ok, err)
	}
}
