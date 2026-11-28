# How to read this course

Every day page uses the same building blocks. This page shows each one once, so
you know what you're looking at when it turns up in a lesson.

## A day is six Pomodoro sessions

Each day is six 20-minute sessions with 5-minute breaks, about 2.5 hours in
total. The timer in the header is built for this: start it, work until the
chime, take the break, repeat.

| Session | What you do | Where it lives on the page |
|---|---|---|
| 🍅 S1 | Concepts, mapped from C++ | "S1 · Concepts" |
| 🍅 S2 | Go internals and the traps your C++ habits walk into | "S2 · Internals and gotchas" |
| 🍅 S3–S5 | Build the day's capstone milestone against provided tests | "S3–S5 · Build" |
| 🍅 S6 | One spoken interview drill, then compare with the model answer | "S6 · Drill" |

Heavier days mark some build items as **Stretch**. Skip them if the session
runs out; nothing later depends on them.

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

Run it from the course repo with `cd examples && go run ./hello`.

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
    The tests you copy into your repo with `scripts/sync-tests.sh` appear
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
