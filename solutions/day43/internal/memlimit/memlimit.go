// Package memlimit configures Go's soft heap limit from Linux cgroup v2
// memory limits so the GC collects proactively before the kernel OOM-killer
// sends SIGKILL.
package memlimit

import (
	"fmt"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

const (
	// DefaultCgroupPath is the cgroup v2 unified hierarchy memory limit file.
	DefaultCgroupPath = "/sys/fs/cgroup/memory.max"
	// DefaultFraction leaves 10% headroom for non-heap memory (stacks, runtime
	// metadata, cgo/OS allocations) before the container OOMs.
	DefaultFraction = 0.9
)

// Apply reads DefaultCgroupPath and sets GOMEMLIMIT to fraction of the
// cgroup limit (DefaultFraction when fraction is 0). Missing cgroup files or
// unlimited ("max") containers are treated as no-ops returning (0, false, nil).
func Apply(fraction float64) (limit int64, applied bool, err error) {
	return ApplyFromFile(DefaultCgroupPath, fraction)
}

// ApplyFromFile reads path (typically /sys/fs/cgroup/memory.max) and applies
// fraction of that limit via runtime/debug.SetMemoryLimit.
func ApplyFromFile(path string, fraction float64) (int64, bool, error) {
	if fraction == 0 {
		fraction = DefaultFraction
	}
	if fraction < 0 || fraction > 1 || math.IsNaN(fraction) {
		return 0, false, fmt.Errorf("memlimit: invalid fraction %v (want (0, 1])", fraction)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("memlimit: read %s: %w", path, err)
	}
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "max" {
		return 0, false, nil
	}
	bytes, err := strconv.ParseInt(s, 10, 64)
	if err != nil || bytes <= 0 {
		return 0, false, fmt.Errorf("memlimit: invalid limit %q in %s", s, path)
	}
	limit := int64(float64(bytes) * fraction)
	if limit <= 0 {
		limit = 1
	}
	debug.SetMemoryLimit(limit)
	return limit, true, nil
}
