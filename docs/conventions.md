# How to read this course

Every day page uses the same building blocks. This page shows each one once, so
you know what you're looking at when it turns up in a lesson.

## A day is one hour

Each day is three 20-minute sessions with 5-minute breaks, about 70 minutes
in all. There's no finish line: take the days at your own pace, and the site
keeps your place. The timer in the header is built for the sessions: start it
when you're ready, work until the chime, take the break.

| Session | What you do | Where it lives on the page |
|---|---|---|
| S1 | Two or three ideas, picture first, mapped from C++, with the traps | "S1 · Learn" |
| S2 | The day's step of `payd`, against the tests you synced | "S2 · Build" |
| S3 | Get the tests green, then answer one question out loud and compare with the model answer | "S3 · Finish and explain" |

Every two to four days a milestone of `payd` is finished. You sync its tests
on its first day, and each day makes its own share of them pass. Some build
items are marked **Stretch**: skip them if the session runs out; nothing
later depends on them.

### Go syntax is never assumed

[Day 0](course/day-00.md) teaches every piece of Go syntax the course uses,
starting from how to read a declaration. After that:

- Each day opens with **New Go syntax on this page**: the constructs that
  appear in the course for the first time that day. Click one to open its
  Day 0 lesson in a small card, without leaving the page.
- Every Go code block has a **Syntax** button. It underlines the Go syntax in
  that snippet; hover an underline for what it means, or click it for links
  to the official docs on go.dev (the language spec, Effective Go, the Go
  blog and wiki) and to its Day 0 lesson.
- The **Go syntax** bar in the header (Ctrl+K) searches Day 0 from any page.

### The page keeps your place

You don't have to remember where you stopped:

- **Session strip.** Under each day's title, S1 to S6 show which sessions are
  done (filled) and where you are (outlined). Click one to jump to it.
- **Mark done.** Each session ends with a **Mark done** button. When a focus
  block on the timer ends, a small prompt offers to mark the current session
  done too.
- **Pick up where you left off.** The home page and the course overview open
  with a card that takes you back to the session you were on. The sidebar
  shows each day's progress, such as `4/6`, and a check once it's finished.
- **Focus mode.** The **Focus mode** button on the strip shows one session at
  a time instead of the whole day, with a **Next** button at the end of each
  one. Links in the table of contents still work: they switch to the
  session they point into.

All of this stays in your browser. Nothing is sent anywhere, and clearing the
site's data resets it.

## C++ and Go side by side

Comparisons use linked tabs. Pick **Go** once and every tab group on the site
switches to Go, including after navigation.

=== "C++"

    ```cpp
    #include <expected>
    #include <string>

    std::expected<std::string, std::error_code> greet(std::string_view name) {
        if (name.empty()) return std::unexpected(std::make_error_code(std::errc::invalid_argument));
        return "hello, " + std::string(name);
    }
    ```

=== "Go"

    ```go
    func greet(name string) (string, error) {
        if name == "" {
            return "", errEmpty
        }
        return "hello, " + name, nil
    }
    ```

A second group, linked to the first:

=== "C++"

    ```cpp
    auto msg = greet("gopher");
    if (!msg) { std::cerr << msg.error().message() << '\n'; return 1; }
    std::cout << *msg << '\n';
    ```

=== "Go"

    ```go
    msg, err := greet("gopher")
    if err != nil {
        fmt.Fprintln(os.Stderr, "error:", err)
        os.Exit(1)
    }
    fmt.Println(msg)
    ```

## Code you can trust

Longer code on the site is included at build time from files that
`make check` compiles and tests, so it can't drift from what actually runs. If an included
file is renamed or deleted, the site build fails. This program comes from
`examples/hello/main.go`:

```go title="examples/hello/main.go"
--8<-- "examples/hello/main.go"
```

Run it from the course repo with `cd examples && go run ./hello`, or press
**Run** under it.

## Run it on the page {#run-it-on-the-page}

Every complete Go program on the site (a `package main` with a `main`
function or with tests) gets a bar like the one above:

| Button | What it does |
|---|---|
| **Run** | Compiles and runs the program on the public [Go Playground](https://go.dev/play/) and shows the output under the block. A file of tests runs as `go test -v`. |
| **Edit** | Turns the block into an editor. Change the code, then **Run** (or press ++ctrl+enter++, ++cmd+enter++ on macOS). **Reset** brings back the original. |
| **Open in Playground** | Shares your version on go.dev and opens it in a new tab, running on the exact Go 1.26 toolchain. |

Most days have a few of these as **Try it** boxes in S1 and S2. Each one is
a file under `examples/tryit/` that `make check` builds, vets and tests, so
what you run is what CI ran.

The Playground's limits are worth knowing, because they are the reason the
build sessions happen in your own repo (locally or in
[Codespaces](setup.md#codespaces)) and not on the page:

- **Go version.** The inline runner uses the Playground's current release
  with a `go.mod` that says `go 1.26`, so newer syntax and standard library
  additions don't compile, as in the course. "Open in Playground" runs the
  1.26 toolchain itself.
- **No `-race`, fuzzing, profiling or real benchmarks.** Time is simulated
  (`time.Sleep(time.Hour)` returns instantly), runs are cut off after a few
  seconds, and there's no network beyond the program itself.
- **Standard library only** for the Try-it programs, and **one file**.
- **Shared code is public.** Run sends the program to the Playground to
  compile it, and "Open in Playground" stores it at a public link. Don't
  paste secrets.

## Callouts

!!! warning "C++ instinct"
    Boxes like this flag a C++ habit that compiles in Go but does the wrong
    thing. Every one of them is also collected on the
    [gotchas index](reference/index.md).

!!! info "Internals"
    Runtime and compiler details worth knowing for interviews.

!!! tip "Production note"
    What changes when the code meets real traffic.

## Hints and solutions stay folded

Hints, today's tests, reference solutions and model answers are collapsed.
Try first, then open them.

??? tip "Hint 1"
    Hints get more specific as the number goes up. Open them one at a time.

??? example "Today's tests"
    The tests you copy into your repo with `course sync` appear
    here, pulled from `solutions/dayNN/`.

??? success "Reference solution"
    The full solution for the milestone, also pulled from
    `solutions/dayNN/`. It's the code `make check` tests.

??? note "Model answer"
    Under each drill: what the interviewer is testing, a senior-level answer
    outline, likely follow-ups, and which target companies care most.

## Diagrams

Architecture, state machines and sequences are drawn with Mermaid, and they
follow the light/dark toggle.

```mermaid
flowchart LR
  Read[Read S1–S2] --> Tests[Sync the day's tests]
  Tests --> Red[Watch them fail]
  Red --> Build[Implement until green]
  Build --> Race["go test -race ./..."]
  Race --> Drill[Answer the drill out loud]
  Drill --> Compare[Compare with the model answer]
```

## Commands

Commands assume you're at the root of your own `payd` repo unless the text
says otherwise. Course-repo commands say "from the course repo".

```sh
go test -race ./...
```

Keys look like ++ctrl+c++.
