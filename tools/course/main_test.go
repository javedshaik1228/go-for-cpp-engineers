package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewrite(t *testing.T) {
	const mod = "github.com/learner/payd"
	tests := []struct{ rel, in, want string }{
		{"a.go", `import "example.com/payd/internal/money"`, `import "github.com/learner/payd/internal/money"`},
		{"a.go", `import "example.com/payd"`, `import "github.com/learner/payd"`},
		{"a.go", `import "example.com/paydx/y"`, `import "example.com/paydx/y"`},
		{"go.mod", "module example.com/payd\n\ngo 1.26.0\n", "module github.com/learner/payd\n\ngo 1.26.0\n"},
		{"go.mod", "module example.com/payd\r\n", "module github.com/learner/payd\r\n"},
		{"api/openapi.yaml", `example.com/payd/x`, `example.com/payd/x`},
	}
	for _, tt := range tests {
		if got := string(rewrite(tt.rel, []byte(tt.in), mod)); got != tt.want {
			t.Errorf("rewrite(%s, %q) = %q, want %q", tt.rel, tt.in, got, tt.want)
		}
	}
}

func TestModulePath(t *testing.T) {
	for in, want := range map[string]string{
		"module github.com/a/payd\n":           "github.com/a/payd",
		"// x\nmodule \"github.com/b/payd\"\n": "github.com/b/payd",
		"module github.com/c/payd // note\r\n": "github.com/c/payd",
		"go 1.26.0\n":                          "",
	} {
		if got := modulePath([]byte(in)); got != want {
			t.Errorf("modulePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExpandHome(t *testing.T) {
	home, _ := os.UserHomeDir()
	if got, want := expandHome("~/code/payd"), filepath.Join(home, "code", "payd"); got != want {
		t.Errorf("expandHome = %q, want %q", got, want)
	}
	if got := expandHome("rel/~x"); got != "rel/~x" {
		t.Errorf("expandHome changed a path without a leading ~: %q", got)
	}
}

func newRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "payd")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/learner/payd\n\ngo 1.26.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestSyncRejectsEscapingPaths(t *testing.T) {
	repo := newRepo(t)
	for _, bad := range []string{"../day02", "/etc", `..\x`} {
		if err := cmdSync(io.Discard, []string{"08", repo, bad}); err == nil {
			t.Errorf("sync accepted provided path %q", bad)
		}
	}
}

func TestSyncDryRunWritesNothing(t *testing.T) {
	repo := newRepo(t)
	var out bytes.Buffer
	if err := cmdSync(&out, []string{"--dry-run", "1", repo}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "would copy internal/money/") {
		t.Errorf("dry run output lacks a money test:\n%s", out.String())
	}
	if exists(filepath.Join(repo, "internal")) {
		t.Error("dry run created files")
	}
}

func TestCheckpointRefusesDirtyRepo(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	repo := newRepo(t)
	if out, err := exec.Command(gitBin, "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := cmdCheckpoint(io.Discard, []string{"03", repo}); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("checkpoint on a dirty repo: err = %v, want uncommitted-changes error", err)
	}
	if err := cmdCheckpoint(io.Discard, []string{"--force", "03", repo}); err != nil {
		t.Fatalf("checkpoint --force: %v", err)
	}
}

func TestCheckpointNeedsAMilestoneDay(t *testing.T) {
	repo := newRepo(t)
	err := cmdCheckpoint(io.Discard, []string{"--dry-run", "2", repo})
	if err == nil || !strings.Contains(err.Error(), "doesn't end a milestone") || !strings.Contains(err.Error(), "3, 6, 9") {
		t.Fatalf("checkpoint 2: err = %v, want a list of milestone days", err)
	}
	if err := cmdCheckpoint(io.Discard, []string{"--dry-run", "3", repo}); err != nil {
		t.Fatalf("checkpoint 3: %v", err)
	}
}

func TestSyncUsesTheDaysMilestone(t *testing.T) {
	repo := newRepo(t)
	for _, day := range []string{"1", "2", "3"} {
		var out bytes.Buffer
		if err := cmdSync(&out, []string{"--dry-run", day, repo}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "for day 03") {
			t.Errorf("sync %s should use the day 3 snapshot: %s", day, out.String())
		}
	}
}

// TestEveryDay copies each day into a fresh module with a different path,
// the way a learner would, and checks the rewrite. It runs the copied tests
// for Day 3 always, and for every day when COURSE_E2E_ALL is set (CI on
// Linux), because later days pull in many modules.
func TestEveryDay(t *testing.T) {
	root, err := courseRoot()
	if err != nil {
		t.Fatal(err)
	}
	days, _ := filepath.Glob(filepath.Join(root, "solutions", "day*"))
	if len(days) == 0 {
		t.Fatal("no solutions found")
	}
	all := os.Getenv("COURSE_E2E_ALL") != ""
	for _, dir := range days {
		day := strings.TrimPrefix(filepath.Base(dir), "day")
		t.Run("day"+day, func(t *testing.T) {
			repo := newRepo(t)
			if err := cmdCheckpoint(io.Discard, []string{day, repo}); err != nil {
				t.Fatal(err)
			}
			gomod, _ := os.ReadFile(filepath.Join(repo, "go.mod"))
			if modulePath(gomod) != "github.com/learner/payd" {
				t.Fatalf("module path not rewritten:\n%s", gomod)
			}
			_ = filepath.WalkDir(repo, func(p string, d os.DirEntry, err error) error {
				if err == nil && strings.HasSuffix(p, ".go") {
					if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(`"example.com/payd`)) {
						t.Errorf("course import path left in %s", p)
					}
				}
				return nil
			})

			// A learner's own file must survive a sync.
			scratch := filepath.Join(repo, "scratch.go")
			if err := os.WriteFile(scratch, []byte("package scratch\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := cmdSync(io.Discard, []string{day, repo}); err != nil {
				t.Fatal(err)
			}
			if !exists(scratch) {
				t.Fatal("sync removed a non-test file")
			}
			os.Remove(scratch)

			if day != "03" && !all {
				return
			}
			if testing.Short() {
				t.Skip("skipping go test of the copied module in -short mode")
			}
			cmd := exec.Command("go", "test", "-count=1", "./...")
			cmd.Dir = repo
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("tests fail in the copied module: %v\n%s", err, out)
			}
		})
	}
}
