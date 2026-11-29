package memlimit_test

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"

	"example.com/payd/internal/memlimit"
)

func saveAndRestoreMemoryLimit(t *testing.T) {
	t.Helper()
	prev := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
}

func TestApplyFromFile(t *testing.T) {
	saveAndRestoreMemoryLimit(t)
	debug.SetMemoryLimit(mathMaxInt64)

	dir := t.TempDir()

	// Missing cgroup file (e.g. non-Linux or no container limit) is a no-op.
	limit, ok, err := memlimit.ApplyFromFile(filepath.Join(dir, "missing"), 0.9)
	if err != nil || ok || limit != 0 {
		t.Fatalf("missing file = (%d, %v, %v), want (0, false, nil)", limit, ok, err)
	}

	// "max" means unlimited.
	maxFile := filepath.Join(dir, "max")
	if err := os.WriteFile(maxFile, []byte("max\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if limit, ok, err := memlimit.ApplyFromFile(maxFile, 0.9); err != nil || ok || limit != 0 {
		t.Fatalf("max file = (%d, %v, %v), want (0, false, nil)", limit, ok, err)
	}

	// 512 MiB limit sets 90% = 483183820 bytes.
	const rawBytes = 536870912
	limFile := filepath.Join(dir, "memory.max")
	if err := os.WriteFile(limFile, []byte("536870912\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	limit, ok, err = memlimit.ApplyFromFile(limFile, 0)
	want := int64(rawBytes * 9 / 10)
	if err != nil || !ok || limit != want {
		t.Fatalf("512MiB = (%d, %v, %v), want (%d, true, nil)", limit, ok, err, want)
	}
	if got := debug.SetMemoryLimit(-1); got != want {
		t.Errorf("debug.SetMemoryLimit(-1) = %d, want %d", got, want)
	}

	// Invalid contents fail cleanly.
	badFile := filepath.Join(dir, "bad")
	if err := os.WriteFile(badFile, []byte("not-a-number\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := memlimit.ApplyFromFile(badFile, 0.9); err == nil {
		t.Error("expected error for invalid memory.max content")
	}
	if _, _, err := memlimit.ApplyFromFile(limFile, 1.5); err == nil {
		t.Error("expected error for fraction > 1")
	}
}

const mathMaxInt64 = 1<<63 - 1
