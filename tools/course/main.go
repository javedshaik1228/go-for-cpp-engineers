// Command course sets up and maintains your payd workspace. It is plain Go
// with no dependencies, so it behaves the same on Windows, macOS and Linux,
// in any shell.
//
// Install it once from the course repo:
//
//	go -C tools/course install .
//
// then:
//
//	course init [DIR] [MODULE]                      create your payd workspace
//	course sync [--dry-run] DAY DEST [PATH...]      copy a day's tests (and provided files)
//	course checkpoint [--dry-run] [--force] DAY DEST  replace your code with a day's solution
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

const (
	courseModule = "example.com/payd"
	goLanguage   = "1.26.0"
	goToolchain  = "go1.26.11"
)

const usage = `course sets up and maintains your payd workspace.

  course init [DIR] [MODULE]
      Create the workspace: folders, git repo, a go.mod pinned to Go 1.26,
      the course linter config, and every Go module the course uses.
      DIR defaults to ~/code/payd, MODULE to github.com/<you>/payd.

  course sync [--dry-run] DAY DEST [PATH...]
      Copy the tests for day DAY's stretch of work (*_test.go files and
      testdata/) into DEST, plus each provided PATH the day page lists.
      Your own files are never touched.

  course checkpoint [--dry-run] [--force] DAY DEST
      Overwrite DEST with the complete solution as it stands at the end of
      day DAY, to catch up. DAY must end a milestone (course checkpoint
      lists them). Refuses if DEST has uncommitted git changes, unless --force.

The course repo is found from $COURSE, or from where course was installed.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "init":
		err = cmdInit(os.Stdout, args)
	case "sync":
		err = cmdSync(os.Stdout, args)
	case "checkpoint":
		err = cmdCheckpoint(os.Stdout, args)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return
	default:
		err = usageError("unknown command " + strconv.Quote(cmd))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "course:", err)
		var u usageError
		if errors.As(err, &u) {
			fmt.Fprint(os.Stderr, "\n"+usage)
			os.Exit(2)
		}
		os.Exit(1)
	}
}

type usageError string

func (e usageError) Error() string { return string(e) }

// courseRoot finds the course repo: $COURSE if set, otherwise two levels up
// from this source file as it was compiled (go install records the path).
func courseRoot() (string, error) {
	candidates := []string{}
	if env := os.Getenv("COURSE"); env != "" {
		candidates = append(candidates, expandHome(env))
	}
	if _, file, _, ok := runtime.Caller(0); ok && filepath.IsAbs(filepath.FromSlash(file)) {
		candidates = append(candidates, filepath.Join(filepath.Dir(filepath.FromSlash(file)), "..", ".."))
	}
	for _, c := range candidates {
		if st, err := os.Stat(filepath.Join(c, "solutions")); err == nil && st.IsDir() {
			return filepath.Clean(c), nil
		}
	}
	return "", errors.New("can't find the course repo: set COURSE to the folder you cloned it into")
}

// expandHome turns a leading ~ into the home directory. Windows PowerShell
// passes ~ through to programs unexpanded, so the tool does it itself.
func expandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, p[1:])
}

func parseDay(s string) (string, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 99 {
		return "", usageError("DAY must be a number like 01 or 7, got " + strconv.Quote(s))
	}
	return fmt.Sprintf("%02d", n), nil
}

// ---- init ------------------------------------------------------------------

func cmdInit(w io.Writer, args []string) error {
	fl := flag.NewFlagSet("init", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	skipDownload := fl.Bool("skip-download", false, "don't prefetch the course's Go modules")
	if err := fl.Parse(args); err != nil {
		return usageError(err.Error())
	}
	if fl.NArg() > 2 {
		return usageError("init takes at most DIR and MODULE")
	}
	root, err := courseRoot()
	if err != nil {
		return err
	}
	dir := filepath.Join("~", "code", "payd")
	if fl.NArg() >= 1 {
		dir = fl.Arg(0)
	}
	dir, err = filepath.Abs(expandHome(dir))
	if err != nil {
		return err
	}
	module := "github.com/" + defaultUser() + "/payd"
	if fl.NArg() == 2 {
		module = fl.Arg(1)
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		return errors.New("go not found on PATH: install Go " + strings.TrimPrefix(goToolchain, "go") + " first")
	}

	// The layout the course grows into: binaries in cmd/, packages in
	// internal/, SQL from Day 10, container and pod files from Day 14.
	for _, d := range []string{"cmd/payd", "internal", "migrations", "deploy"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(d)), 0o755); err != nil {
			return err
		}
	}

	if !exists(filepath.Join(dir, ".git")) {
		if gitBin, err := exec.LookPath("git"); err == nil {
			if err := run(w, dir, gitBin, "init", "-q", "-b", "main"); err != nil {
				return err
			}
		} else {
			fmt.Fprintln(w, "note: git not found, skipped git init")
		}
	}
	if !exists(filepath.Join(dir, "go.mod")) {
		if err := run(w, dir, goBin, "mod", "init", module); err != nil {
			return err
		}
		// go mod init writes the previous language version on purpose; the
		// course uses Go 1.26 features from Day 1.
		if err := run(w, dir, goBin, "get", "go@"+goLanguage, "toolchain@"+goToolchain); err != nil {
			return err
		}
	}
	if err := copyIfMissing(filepath.Join(root, ".golangci.yml"), filepath.Join(dir, ".golangci.yml")); err != nil {
		return err
	}
	if err := writeIfMissing(filepath.Join(dir, ".gitignore"), "/bin/\n*.test\n*.out\n*.prof\ncoverage.*\n.env\n"); err != nil {
		return err
	}

	if !*skipDownload {
		fmt.Fprintln(w, "Downloading the course's Go modules (pgx, go-redis, gRPC, OpenTelemetry, testcontainers)...")
		snaps, err := snapshots(root)
		if err != nil || len(snaps) == 0 {
			return errors.New("no solutions found in the course repo")
		}
		last := fmt.Sprintf("%02d", snaps[len(snaps)-1])
		if err := run(w, filepath.Join(root, "solutions", "day"+last), goBin, "mod", "download"); err != nil {
			return err
		}
	}
	for _, tool := range []string{"golangci-lint", "podman"} {
		if _, err := exec.LookPath(tool); err != nil {
			fmt.Fprintf(w, "note: %s not found (see Setup; podman is only needed from Day 10)\n", tool)
		}
	}
	fmt.Fprintf(w, "\nReady: %s (module %s)\nDay 1 starts with:   course sync 01 %s\n", dir, module, dir)
	return nil
}

func defaultUser() string {
	for _, k := range []string{"GITHUB_USER", "USER", "USERNAME"} {
		if v := os.Getenv(k); v != "" {
			return strings.ToLower(strings.ReplaceAll(v, " ", "-"))
		}
	}
	return "you"
}

func run(w io.Writer, dir, bin string, args ...string) error {
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = w, os.Stderr
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN="+goToolchain)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", filepath.Base(bin), strings.Join(args, " "), err)
	}
	return nil
}

// ---- sync and checkpoint ------------------------------------------------------

// workspace holds what both copy commands need.
type workspace struct {
	src, dest, day, module string
}

// snapshots lists the days that have a solution snapshot, in order. A
// snapshot is the code as it stands at the end of a milestone; the days in
// between work against the same tests.
func snapshots(root string) ([]int, error) {
	entries, err := os.ReadDir(filepath.Join(root, "solutions"))
	if err != nil {
		return nil, err
	}
	var days []int
	for _, e := range entries {
		var n int
		if e.IsDir() && len(e.Name()) == 5 && strings.HasPrefix(e.Name(), "day") {
			if _, err := fmt.Sscanf(e.Name(), "day%02d", &n); err == nil {
				days = append(days, n)
			}
		}
	}
	slices.Sort(days)
	return days, nil
}

// openWorkspace finds the snapshot for a day. For sync it is the milestone
// the day belongs to (the first snapshot at or after it); for checkpoint
// the day must have a snapshot of its own.
func openWorkspace(dayArg, destArg string, exact bool) (workspace, error) {
	day, err := parseDay(dayArg)
	if err != nil {
		return workspace{}, err
	}
	root, err := courseRoot()
	if err != nil {
		return workspace{}, err
	}
	snaps, err := snapshots(root)
	if err != nil {
		return workspace{}, err
	}
	n, _ := strconv.Atoi(day)
	snap := 0
	for _, s := range snaps {
		if s >= n {
			snap = s
			break
		}
	}
	if snap == 0 {
		return workspace{}, fmt.Errorf("no solutions for day %s yet", day)
	}
	if exact && snap != n {
		var list []string
		for _, s := range snaps {
			list = append(list, strconv.Itoa(s))
		}
		return workspace{}, fmt.Errorf("day %d doesn't end a milestone, so it has no checkpoint of its own.\n"+
			"Checkpoints exist for days %s. Pick the last one before where you are, then redo the days after it", n, strings.Join(list, ", "))
	}
	ws := workspace{day: fmt.Sprintf("%02d", snap), src: filepath.Join(root, "solutions", fmt.Sprintf("day%02d", snap)), dest: filepath.Clean(expandHome(destArg))}
	gomod, err := os.ReadFile(filepath.Join(ws.dest, "go.mod"))
	if err != nil {
		return ws, fmt.Errorf("%s not found: run 'course init' first", filepath.Join(ws.dest, "go.mod"))
	}
	if ws.module = modulePath(gomod); ws.module == "" {
		return ws, fmt.Errorf("could not read the module path from %s", filepath.Join(ws.dest, "go.mod"))
	}
	return ws, nil
}

func modulePath(gomod []byte) string {
	for line := range strings.Lines(string(gomod)) {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "module" {
			return strings.Trim(f[1], `"`+"`")
		}
	}
	return ""
}

var courseImport = regexp.MustCompile(`"` + regexp.QuoteMeta(courseModule) + `(/|")`)

// rewrite swaps the course module path for the learner's in Go imports and
// in go.mod's module line. Other files are copied byte for byte.
func rewrite(rel string, data []byte, module string) []byte {
	switch {
	case strings.HasSuffix(rel, ".go"):
		return courseImport.ReplaceAll(data, []byte(`"`+module+`$1`))
	case rel == "go.mod":
		re := regexp.MustCompile(`(?m)^module\s+` + regexp.QuoteMeta(courseModule) + `(\s*)$`)
		return re.ReplaceAll(data, []byte("module "+module+"$1"))
	}
	return data
}

// files lists every regular file under dir that keep accepts, as sorted
// slash-separated paths relative to base.
func files(base, dir string, keep func(rel string) bool) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == ".DS_Store" {
			return err
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); keep(rel) {
			out = append(out, rel)
		}
		return nil
	})
	return out, err
}

func (ws workspace) copy(w io.Writer, rels []string, dryRun bool, verb string) error {
	for _, rel := range rels {
		if dryRun {
			fmt.Fprintf(w, "would %s %s\n", verb, rel)
			continue
		}
		from := filepath.Join(ws.src, filepath.FromSlash(rel))
		to := filepath.Join(ws.dest, filepath.FromSlash(rel))
		data, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, rewrite(rel, data, ws.module), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func cmdSync(w io.Writer, args []string) error {
	fl := flag.NewFlagSet("sync", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	dryRun := fl.Bool("dry-run", false, "list what would be copied")
	if err := fl.Parse(args); err != nil {
		return usageError(err.Error())
	}
	if fl.NArg() < 2 {
		return usageError("sync needs DAY and DEST, e.g. course sync 01 ~/code/payd")
	}
	ws, err := openWorkspace(fl.Arg(0), fl.Arg(1), false)
	if err != nil {
		return err
	}

	isTest := func(rel string) bool {
		return strings.HasSuffix(rel, "_test.go") || slices.Contains(strings.Split(rel, "/"), "testdata")
	}
	rels, err := files(ws.src, ws.src, isTest)
	if err != nil {
		return err
	}
	extras := fl.Args()[2:]
	for _, extra := range extras {
		p := filepath.FromSlash(strings.TrimSuffix(extra, "/"))
		if !filepath.IsLocal(p) {
			return usageError("provided paths must be relative to the solution root: " + extra)
		}
		if !exists(filepath.Join(ws.src, p)) {
			return fmt.Errorf("day %s has no %s", ws.day, extra)
		}
		more, err := files(ws.src, filepath.Join(ws.src, p), func(string) bool { return true })
		if err != nil {
			return err
		}
		rels = append(rels, more...)
	}
	slices.Sort(rels)
	rels = slices.Compact(rels)

	if err := ws.copy(w, rels, *dryRun, "copy"); err != nil {
		return err
	}
	if !*dryRun {
		for _, rel := range rels {
			fmt.Fprintln(w, "copied", rel)
		}
	}
	verb := "copied"
	if *dryRun {
		verb = "would copy"
	}
	fmt.Fprintf(w, "%s %d file(s) for day %s into %s (module %s)\n", verb, len(rels), ws.day, ws.dest, ws.module)
	if len(extras) > 0 && !*dryRun {
		fmt.Fprintln(w, "provided files may need new dependencies: run 'go mod tidy'")
	}
	return nil
}

func cmdCheckpoint(w io.Writer, args []string) error {
	fl := flag.NewFlagSet("checkpoint", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	dryRun := fl.Bool("dry-run", false, "list what would be written")
	force := fl.Bool("force", false, "overwrite even with uncommitted changes")
	if err := fl.Parse(args); err != nil {
		return usageError(err.Error())
	}
	if fl.NArg() != 2 {
		return usageError("checkpoint needs DAY and DEST, e.g. course checkpoint 06 ~/code/payd")
	}
	ws, err := openWorkspace(fl.Arg(0), fl.Arg(1), true)
	if err != nil {
		return err
	}
	if !*dryRun && !*force && gitDirty(ws.dest) {
		return fmt.Errorf("%s has uncommitted changes: commit them first, or pass --force to overwrite anyway", ws.dest)
	}
	rels, err := files(ws.src, ws.src, func(string) bool { return true })
	if err != nil {
		return err
	}
	if err := ws.copy(w, rels, *dryRun, "write"); err != nil {
		return err
	}
	if *dryRun {
		fmt.Fprintf(w, "would write %d file(s) from day %s into %s (module %s)\n", len(rels), ws.day, ws.dest, ws.module)
		return nil
	}
	fmt.Fprintf(w, "wrote %d file(s) from day %s into %s (module %s)\n", len(rels), ws.day, ws.dest, ws.module)
	fmt.Fprintf(w, "next: cd %s and run go test -race ./...\n", ws.dest)
	return nil
}

// gitDirty reports whether dest is inside a git work tree with uncommitted
// changes. No git, or not a repo, counts as clean.
func gitDirty(dest string) bool {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return false
	}
	if exec.Command(gitBin, "-C", dest, "rev-parse", "--git-dir").Run() != nil {
		return false
	}
	out, err := exec.Command(gitBin, "-C", dest, "status", "--porcelain").Output()
	return err == nil && len(bytes.TrimSpace(out)) > 0
}

// ---- small file helpers ------------------------------------------------------------

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func copyIfMissing(from, to string) error {
	if exists(to) {
		return nil
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o644)
}

func writeIfMissing(p, content string) error {
	if exists(p) {
		return nil
	}
	return os.WriteFile(p, []byte(content), 0o644)
}
