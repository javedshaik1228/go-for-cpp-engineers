# Go for C++ Engineers

A 14-day, project-based course that takes a senior C++ engineer to senior-level
Go. Each day is six 20-minute Pomodoro sessions; the capstone is `payd`, a
payments and double-entry ledger service that grows every day.

Published on [GitHub Pages](https://javedshaik1228.github.io/go-for-cpp-engineers/) via `.github/workflows/site.yml`.

## Serve the site locally

```sh
make site-serve   # http://localhost:8000/
make site-build   # strict build into ./site
```

Requires Python 3.11+. The site is built with [Zensical](https://zensical.org)
from a Material-style `mkdocs.yml`.
