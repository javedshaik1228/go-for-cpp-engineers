# Go for C++ Engineers

A project-based course that takes a senior C++ engineer to senior-level Go,
one hour a day at your own pace. Each day is three 20-minute Pomodoro
sessions: learn, build, then finish and explain. The capstone is `payd`, a
payments and double-entry ledger service that grows every day.

[![Open in GitHub Codespaces](https://github.com/codespaces/badge.svg)](https://codespaces.new/javedshaik1228/go-for-cpp-engineers?quickstart=1)

Nothing to install: open the course in GitHub Codespaces. The dev container
(`.devcontainer/`) brings Go 1.26.11, golangci-lint, your own `payd` repo,
and the Postgres and Redis that Part 4 needs. Concept snippets on the site
run in place on the Go Playground.

Prefer your own machine? With Go 1.26.11 installed, the `course` command
creates the `payd` workspace (folders, pinned `go.mod`, linter config) and
downloads its dependencies. It's plain Go in `tools/course`, the same on
Windows, macOS and Linux:

```sh
go -C tools/course install .
course init $HOME/code/payd github.com/YOUR-USER/payd
```

The [setup page](https://javedshaik1228.github.io/go-for-cpp-engineers/setup/)
also has a prompt that lets your AI coding agent do all of it.

Read the course on the published site:
[GitHub Pages](https://javedshaik1228.github.io/go-for-cpp-engineers/), deployed by `.github/workflows/site.yml`.

## Editing the site

```sh
make site-serve   # http://localhost:8000/
make site-build   # strict build into ./site
```

Requires Python 3.11+. The site is built with [Zensical](https://zensical.org)
from a Material-style `mkdocs.yml`.
