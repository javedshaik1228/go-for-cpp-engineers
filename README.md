# Go for C++ Engineers

A 14-day, project-based course that takes a senior C++ engineer to senior-level
Go. Each day is six 20-minute Pomodoro sessions; the capstone is `payd`, a
payments and double-entry ledger service that grows every day.

[![Open in GitHub Codespaces](https://github.com/codespaces/badge.svg)](https://codespaces.new/javedshaik1228/go-for-cpp-engineers?quickstart=1)

Nothing to install: open the course in GitHub Codespaces and the dev container
(`.devcontainer/`) brings Go 1.26.11, golangci-lint, your own `payd` repo, and
the Postgres and Redis the second week needs. Concept snippets on the site run
in place on the Go Playground.

Published on [GitHub Pages](https://javedshaik1228.github.io/go-for-cpp-engineers/) via `.github/workflows/site.yml`.

## Serve the site locally

```sh
make site-serve   # http://localhost:8000/
make site-build   # strict build into ./site
```

Requires Python 3.11+. The site is built with [Zensical](https://zensical.org)
from a Material-style `mkdocs.yml`.
