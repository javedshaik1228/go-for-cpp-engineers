# Setup

There are three ways to get a workspace. All of them end in the same place:
Go 1.26.11 and an empty `payd` repo, ready for Day 1. You read the course
here either way.

## Option 1: in the browser, nothing to install {#codespaces}

[Open in GitHub Codespaces](https://codespaces.new/javedshaik1228/go-for-cpp-engineers?quickstart=1){ .md-button .md-button--primary }

A codespace is a Linux machine with VS Code in your browser tab. The course's
[dev container](https://github.com/javedshaik1228/go-for-cpp-engineers/tree/main/.devcontainer)
sets it up the first time it starts, in about five minutes:

- Go 1.26.11 and golangci-lint v2.15.0, at the same pins as the local setup,
  plus the Go extension with gopls and format-on-save.
- Your own `payd` repo at `/workspaces/payd`, already through
  `go mod init` (as `github.com/<your GitHub user>/payd`), with `$PAYD`
  pointing at it and `$COURSE` pointing at the course.
- Postgres 18 and Redis 8 from Day 28 on, running next to it on the same
  ports and credentials as `deploy/dev-deps.yaml`, with `TEST_DATABASE_URL`
  and `TEST_REDIS_URL` already exported. You can skip `make deps-up`.
- Docker, for the Day 43 image and for testcontainers. Type `docker`
  wherever a page says `podman`.

Wherever a page says `~/code/payd`, use `$PAYD`. Read the course on this site
in one tab and work in the codespace in another.

!!! tip "Hours and keeping your work"
    Personal GitHub accounts get a free monthly Codespaces allowance: 120
    core-hours on a free plan. That's about 60 hours on the default 2-core
    machine, enough for about two months of one-hour days. From Part 4 (Day
    28) on, the course runs faster on 4 cores, which halves the free hours.
    Pick 4 cores under **Change options** when you create the codespace.
    Stop the codespace when you take a long break (it also stops itself
    after 30 idle minutes). `/workspaces` survives stops, but not deleting
    the codespace, so push `payd` somewhere you own: `cd $PAYD && gh repo
    create payd --private --source . --push`.

Concept snippets also run right on the course pages: every **Try it**
block has a **Run** button ([how it works](conventions.md#run-it-on-the-page)).

## Option 2: let your AI coding agent set it up {#agent}

If you use a coding agent (Claude Code, Cursor, Copilot, Codex, Gemini CLI,
...), paste this prompt into it from any folder. It works on Windows, macOS
and Linux, asks before it installs anything, and does the same steps as
[Option 3](#local).

```text
Set up a local workspace for the "Go for C++ Engineers" course on this machine.
Detect my OS (Windows, macOS or Linux), CPU and shell, and use commands that work
there. Before installing anything or editing a shell profile or PATH, tell me the
exact commands and wait for my OK.

1. Go 1.26.11. If `go version` prints go1.26.11 or newer, keep it (the course pins
   GOTOOLCHAIN=go1.26.11 and Go fetches that release itself). Otherwise install
   1.26.11 from https://go.dev/dl/ and verify the SHA-256 listed there.
   Make sure $(go env GOPATH)/bin is on PATH.
2. golangci-lint v2.15.0 from its official GitHub release for this OS and CPU,
   checksum verified, into $(go env GOPATH)/bin.
3. Clone https://github.com/javedshaik1228/go-for-cpp-engineers.git into
   $HOME/code/go-for-cpp-engineers, or pull it if it is already there.
4. In that clone, run: go -C tools/course install .
5. Ask me for my GitHub username, then run:
   course init $HOME/code/payd github.com/<username>/payd
6. Ask whether I want Podman now (only Day 28 onwards needs it). If yes, follow
   https://javedshaik1228.github.io/go-for-cpp-engineers/setup/#podman for my OS.
7. Show me the output of `go version`, `golangci-lint version` and the folder
   tree of $HOME/code/payd. Do not write any course code.
```

Read what it plans to run before you approve it, and check the result against
[Check everything](#check-everything).

## Option 3: on your machine, by hand {#local}

This only sets up your code workspace: you read the course on this site. One
sitting, about 30 minutes: install the tools below, then
[one command](#create-your-workspace) creates your `payd` folder and downloads
its dependencies.

!!! info "Windows"
    Go, golangci-lint, Podman and the `course` command all run natively in
    PowerShell. Each install step has a Windows tab. The day pages write
    their other commands for a POSIX shell (`export`, `make`). For those,
    use Git Bash (it comes with Git for Windows) or WSL2.

| Tool | Version | Why |
|---|---|---|
| Go | 1.26.11 exactly | The whole course targets Go 1.26 ([policy](#go-version-policy)) |
| Git | any recent | Your `payd` repo and the course repo |
| Podman | 5.x or 6.x (4.9 works on Ubuntu 24.04) | Postgres and Redis from Day 28 on, plus the Day 43 image |
| golangci-lint | v2.15.0 | The linter `make check` runs on every day's solution |
| An editor with gopls | latest | VS Code + Go extension, GoLand, or Neovim LSP |

Docker Desktop isn't needed anywhere. Podman is Apache-2.0 licensed and needs no
commercial license, but check that it's allowed on your laptop before
installing it.

### Go version policy

The course uses **Go 1.26 only**. It's what most software running in production
today is built with, and Go 1.26 keeps receiving security fixes until Go 1.28
ships. Nothing in the course uses Go 1.27 features, and the toolchain is pinned
so that you can't drift onto them by accident.

Every module in the course (and your `payd`) declares:

```text title="go.mod"
go 1.26.0

toolchain go1.26.11
```

`go 1.26.0` is the language version: the compiler rejects newer syntax and
the standard library hides newer symbols. `toolchain` names the exact release
to build with.

The course `Makefile` also exports `GOTOOLCHAIN=go1.26.11`. That's an exact
toolchain name with no `+auto` suffix, which has two effects:

- If your machine has Go 1.27 installed, `go` downloads 1.26.11 once (into
  the module cache) and runs that instead.
- If any dependency requires Go 1.27, the build stops with an error instead of
  silently switching toolchains.

!!! warning "C++ instinct"
    In C++ you pick a compiler per build and the language standard with
    `-std=c++20`. Go folds both into `go.mod`, and by default the `go` command
    is allowed to **download a newer toolchain** when a dependency asks for
    one (`GOTOOLCHAIN=auto`). That's convenient in general and wrong for a
    course that promises "1.26 only", hence the exact pin.

### Install Go 1.26.11

=== "macOS"

    Either use Homebrew's versioned formula (it's keg-only, so add it to
    `PATH` yourself):

    ```sh
    brew install go@1.26
    echo 'export PATH="$(brew --prefix go@1.26)/bin:$HOME/go/bin:$PATH"' >> ~/.zshrc
    exec zsh
    ```

    Or install the official archive into your home directory, no `sudo`
    needed. This is the Apple Silicon build. Intel Macs use
    `darwin-amd64` and the checksum listed on [go.dev/dl](https://go.dev/dl/).

    ```sh
    mkdir -p ~/sdk && cd ~/sdk
    curl -fsSLO https://go.dev/dl/go1.26.11.darwin-arm64.tar.gz
    echo "e3a42e67a7a8acf450ebada2b074c7ca863000ca514907b7185b45e8f5cdff57  go1.26.11.darwin-arm64.tar.gz" | shasum -a 256 -c
    tar -xzf go1.26.11.darwin-arm64.tar.gz && mv go go1.26.11 && rm go1.26.11.darwin-arm64.tar.gz
    echo 'export PATH="$HOME/sdk/go1.26.11/bin:$HOME/go/bin:$PATH"' >> ~/.zshrc
    exec zsh
    ```

=== "Linux / WSL2"

    Install the official archive into your home directory (x86-64 shown.
    ARM64 uses `linux-arm64` and the checksum on [go.dev/dl](https://go.dev/dl/)):

    ```sh
    mkdir -p ~/sdk && cd ~/sdk
    curl -fsSLO https://go.dev/dl/go1.26.11.linux-amd64.tar.gz
    echo "9849f4e04ee35303714e34fbc3ac8ab44ea3e448a95aa182f91e3b9b79c710ec  go1.26.11.linux-amd64.tar.gz" | sha256sum -c
    tar -xzf go1.26.11.linux-amd64.tar.gz && mv go go1.26.11 && rm go1.26.11.linux-amd64.tar.gz
    echo 'export PATH="$HOME/sdk/go1.26.11/bin:$HOME/go/bin:$PATH"' >> ~/.bashrc
    exec bash
    ```

    In WSL, keep your code inside the Linux filesystem (`~/code/...`), not
    under `/mnt/c`. Builds and file watching are many times faster there.

=== "Windows"

    Download and run
    [go1.26.11.windows-amd64.msi](https://go.dev/dl/go1.26.11.windows-amd64.msi)
    (ARM64: `windows-arm64` on [go.dev/dl](https://go.dev/dl/)). The installer
    puts `go` on `PATH` and adds `%USERPROFILE%\go\bin`, where `course` and
    golangci-lint go. Open a new PowerShell window afterwards.

=== "Already have a newer Go"

    Keep it. The pinned `GOTOOLCHAIN` makes `go` fetch and run 1.26.11 for
    course work. To get a standalone `go1.26.11` command as well:

    ```sh
    go install golang.org/dl/go1.26.11@latest
    go1.26.11 download
    ```

Check it:

```sh
go version          # go version go1.26.11 darwin/arm64 (or linux/amd64)
go env GOPATH GOMODCACHE GOTOOLCHAIN
```

### Editor

Install **gopls**, the Go language server: it ships with the Go extension for
VS Code, is built into GoLand, and works with any LSP client. It gives you
completion, go-to-definition across modules, inline `go vet` and
staticcheck-style diagnostics, and refactorings. Turn on format-on-save:
`gofmt` formatting is not a style choice in Go, it's the norm.

### golangci-lint v2

`make check` lints every day's solution with golangci-lint **v2.15.0** (the
`.golangci.yml` in the course repo uses the v2 config format). Install the
same version locally. The release binaries are built with a newer Go, which is
fine: the linter type-checks your code with the `go` on your `PATH`.

=== "macOS"

    ```sh
    V=2.15.0; ARCH=darwin-arm64   # Intel Macs: darwin-amd64
    cd /tmp
    curl -fsSLO "https://github.com/golangci/golangci-lint/releases/download/v$V/golangci-lint-$V-$ARCH.tar.gz"
    curl -fsSLO "https://github.com/golangci/golangci-lint/releases/download/v$V/golangci-lint-$V-checksums.txt"
    grep " golangci-lint-$V-$ARCH.tar.gz\$" "golangci-lint-$V-checksums.txt" | shasum -a 256 -c
    tar -xzf "golangci-lint-$V-$ARCH.tar.gz"
    mkdir -p "$(go env GOPATH)/bin" && mv "golangci-lint-$V-$ARCH/golangci-lint" "$(go env GOPATH)/bin/"
    golangci-lint version
    ```

=== "Linux / WSL2"

    ```sh
    V=2.15.0; ARCH=linux-amd64   # ARM64: linux-arm64
    cd /tmp
    curl -fsSLO "https://github.com/golangci/golangci-lint/releases/download/v$V/golangci-lint-$V-$ARCH.tar.gz"
    curl -fsSLO "https://github.com/golangci/golangci-lint/releases/download/v$V/golangci-lint-$V-checksums.txt"
    grep " golangci-lint-$V-$ARCH.tar.gz\$" "golangci-lint-$V-checksums.txt" | sha256sum -c
    tar -xzf "golangci-lint-$V-$ARCH.tar.gz"
    mkdir -p "$(go env GOPATH)/bin" && mv "golangci-lint-$V-$ARCH/golangci-lint" "$(go env GOPATH)/bin/"
    golangci-lint version
    ```

=== "Windows"

    In PowerShell (ARM64: `windows-arm64`):

    ```powershell
    $V = "2.15.0"; $Zip = "golangci-lint-$V-windows-amd64.zip"
    $Url = "https://github.com/golangci/golangci-lint/releases/download/v$V"
    Invoke-WebRequest "$Url/$Zip" -OutFile "$env:TEMP\$Zip"
    Invoke-WebRequest "$Url/golangci-lint-$V-checksums.txt" -OutFile "$env:TEMP\golangci-sums.txt"
    $Want = ((Select-String -SimpleMatch " $Zip" "$env:TEMP\golangci-sums.txt").Line -split " ")[0]
    if ((Get-FileHash "$env:TEMP\$Zip").Hash -ne $Want) { throw "checksum mismatch" }
    Expand-Archive "$env:TEMP\$Zip" -DestinationPath $env:TEMP -Force
    New-Item -ItemType Directory -Force "$(go env GOPATH)\bin" | Out-Null
    Move-Item -Force "$env:TEMP\golangci-lint-$V-windows-amd64\golangci-lint.exe" "$(go env GOPATH)\bin\"
    golangci-lint version
    ```

### Podman

You need containers from Day 28 on, for three things:

- Integration tests start throwaway Postgres and Redis containers with [testcontainers-go](https://golang.testcontainers.org/system_requirements/using_podman/).
- `make deps-up` runs both for local development with `podman kube play`.
- Day 43 builds the service image.

=== "macOS"

    ```sh
    brew install podman
    podman machine init --cpus 4 --memory 4096
    podman machine set --rootful   # testcontainers' cleanup container (Ryuk) needs it on macOS
    podman machine start
    podman info --format '{{.Host.OS}} rootful={{not .Host.Security.Rootless}}'
    ```

    The machine exposes a Docker-compatible API socket. Point
    testcontainers at it and select the Podman provider:

    ```sh
    echo "export DOCKER_HOST=unix://$(podman machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}')" >> ~/.zshrc
    printf 'provider=podman\nryuk.container.privileged=true\n' >> ~/.testcontainers.properties
    exec zsh
    ```

    If you already have a machine, stop it before `podman machine set --rootful`.

=== "Linux / WSL2"

    WSL needs systemd for the Podman socket. In `/etc/wsl.conf`:

    ```ini title="/etc/wsl.conf"
    [boot]
    systemd=true
    ```

    Run `wsl --shutdown` from PowerShell, reopen the terminal, then:

    ```sh
    sudo apt-get update && sudo apt-get install -y podman
    systemctl --user enable --now podman.socket
    echo 'export DOCKER_HOST=unix://$XDG_RUNTIME_DIR/podman/podman.sock' >> ~/.bashrc
    printf 'provider=podman\n' >> ~/.testcontainers.properties
    exec bash
    podman info --format '{{.Host.OS}} {{.Host.Security.Rootless}}'
    ```

    On Fedora with SELinux, the testcontainers Podman guide lists one more
    policy step.

=== "Windows"

    Podman on Windows runs its machine in WSL2:

    ```powershell
    winget install --id RedHat.Podman --exact
    podman machine init --cpus 4 --memory 4096
    podman machine start
    podman info --format '{{.Host.OS}}'
    ```

    The machine serves the Docker API on `\\.\pipe\docker_engine` (unless
    Docker Desktop already owns it), which testcontainers finds without
    `DOCKER_HOST`. Tell it to use the Podman provider once:

    ```powershell
    Set-Content -Encoding ascii "$HOME\.testcontainers.properties" "provider=podman"
    ```

Check that containers start and that the images the course uses can be pulled:

```sh
podman run --rm docker.io/library/postgres:18.7-alpine postgres --version
podman run --rm docker.io/library/redis:8.12.0-alpine redis-server --version
```

!!! info "Redis or Valkey"
    The course uses the official Redis image. Valkey is a drop-in replacement
    if your company standardizes on it: same protocol, same commands for
    everything the course does.

#### No containers? Use native installs

If you can't run Podman, install Postgres and Redis with Homebrew or `apt`
and point the tests at them. Integration tests read these variables first,
and only start containers when the variables are unset. If neither works,
the tests **skip** with a message instead of failing.

```sh
export TEST_DATABASE_URL='postgres://payd:payd@localhost:5432/payd_test?sslmode=disable'
export TEST_REDIS_URL='redis://localhost:6379/15'
```

Use a dedicated database: the tests create and drop tables.

### Create your workspace

Clone the course, install its `course` command, and let it create your
workspace. These lines work as written in bash, zsh and PowerShell:

```sh
git clone https://github.com/javedshaik1228/go-for-cpp-engineers.git $HOME/code/go-for-cpp-engineers
cd $HOME/code/go-for-cpp-engineers
go -C tools/course install .
course init $HOME/code/payd github.com/YOUR-USER/payd
```

`course` is a small Go program in `tools/course`, so it behaves the same on
every OS. The module path doesn't have to exist anywhere. It's just a unique
name. `course init` is safe to re-run and never overwrites a file. It:

- creates the folders the course grows into, and runs `git init`
- writes a `go.mod` pinned to Go 1.26 (`go 1.26.0`, `toolchain go1.26.11`)
- copies the course's `.golangci.yml`, and adds a `.gitignore`
- downloads every Go module the course uses (pgx, go-redis, gRPC,
  OpenTelemetry, testcontainers) into your module cache, so later days build
  without waiting on the network.

```text
payd/
├── go.mod            module github.com/YOUR-USER/payd
├── .golangci.yml
├── .gitignore
├── cmd/payd/         the service binary (Day 8)
├── internal/         one package per concept: money, ledger, payment, ...
├── migrations/       SQL schema (Day 10)
└── deploy/           container and pod files (Days 28 and 43)
```

!!! warning "C++ instinct"
    `go mod init` with Go 1.26 writes `go 1.25.0`, one version **behind**
    the toolchain, on purpose: new modules default to something every
    supported toolchain can build. `course init` runs `go get go@1.26.0` to
    raise it so Go 1.26 features (like `errors.AsType` on Day 1) compile.

Each morning, from inside your workspace, pull in the day's tests:

```sh
course sync 01 .
```

It copies only `*_test.go` files and `testdata/`, rewrites the course's
module path (`example.com/payd`) to yours, and never touches your code. If
you fall behind, `course checkpoint 06 .` replaces your code with the Day 6
solution. Commit first: it refuses to run over uncommitted changes. `course
help` lists everything. Day 1 walks through it.

If you move the course clone, run `go -C tools/course install .` again from
its new place (or set `COURSE` to it).

### Check everything

| Command | You should see |
|---|---|
| `go version` | `go version go1.26.11 ...` |
| `golangci-lint version` | `golangci-lint has version 2.15.0 ...` |
| `course help` | the list of `course` commands |
| `podman info --format '{{.Host.OS}}'` | `linux` (the VM or WSL distro) |
| `echo $DOCKER_HOST` | a `unix://...podman...sock` path (macOS and Linux) |
| `go list -m -f '{{.Path}} {{.GoVersion}}'` (inside `payd`) | `github.com/YOUR-USER/payd 1.26.0` |

## Troubleshooting

`go: ... requires go >= 1.27 (running go 1.26.11; GOTOOLCHAIN=go1.26.11)`
:   A dependency's newest version needs Go 1.27. Pin the previous version
    (`go get example.com/mod@v1.2.3`). Every version in the course solutions
    builds with 1.26.

`Cannot connect to the Docker daemon` or `rootless Docker not found` in a test
:   `DOCKER_HOST` isn't set in that shell, or the Podman machine or socket
    isn't running. `podman machine start` (macOS) or
    `systemctl --user start podman.socket` (Linux).

Ryuk fails to start on macOS : The machine isn't rootful, or
`ryuk.container.privileged=true` is missing. As a last resort, `export
TESTCONTAINERS_RYUK_DISABLED=true`. The tests still remove their own
containers. Ryuk only covers crashes.

The timer chime doesn't play after a page reload
:   Browsers only allow sound after you interact with a page. Click anywhere
    on the page once after reloading.
