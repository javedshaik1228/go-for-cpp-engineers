# Course repo tasks. Run `make help` for the list.
SHELL := /bin/bash

# ---- Site -------------------------------------------------------------------
PYTHON   ?= python3
VENV     := .venv
ZENSICAL := $(VENV)/bin/zensical

.PHONY: help
help: ## Show available targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  %-14s %s\n", $$1, $$2}'

$(VENV)/.installed: requirements-docs.txt
	@test -x $(VENV)/bin/python || $(PYTHON) -m venv $(VENV)
	$(VENV)/bin/python -m pip install --quiet --disable-pip-version-check -r requirements-docs.txt
	@touch $@

.PHONY: venv
venv: $(VENV)/.installed ## Create the local Python venv with the pinned site toolchain

.PHONY: site-serve
site-serve: venv ## Serve the course at http://localhost:8000/ with live reload
	$(ZENSICAL) serve

.PHONY: site-build
site-build: venv ## Build the site into ./site and fail on broken links or snippets
	$(ZENSICAL) build --clean --strict

.PHONY: test-js
test-js: ## Run the site's JavaScript unit tests (Node 20+)
	node --test tests/js/*.test.js

.PHONY: new-syntax
new-syntax: ## Refresh each day's "New Go syntax on this page" list
	node tools/new-syntax.js

# ---- Go solutions -------------------------------------------------------------
# Every snapshot builds with exactly this toolchain: no Go 1.27 can leak in.
export GOTOOLCHAIN := go1.26.11

DAYS     := $(sort $(patsubst solutions/day%/,%,$(wildcard solutions/day*/)))
DAY      ?= $(lastword $(DAYS))
GOLANGCI_LINT ?= golangci-lint
LINT_CFG := $(CURDIR)/.golangci.yml

.PHONY: test
test: ## Race-test one day's solution: make test DAY=03 (a milestone day; default: the latest)
	cd solutions/day$(DAY) && go vet ./... && go test -race -count=1 ./...

.PHONY: lint
lint: ## Lint one day's solution: make lint DAY=03
	cd solutions/day$(DAY) && $(GOLANGCI_LINT) run --config $(LINT_CFG) ./...

.PHONY: fuzz
fuzz: ## Fuzz the money parser for 30s: make fuzz DAY=03
	cd solutions/day$(DAY) && go test -run='^$$' -fuzz=FuzzParse -fuzztime=30s ./internal/money

# ---- Databases (Day 10+) --------------------------------------------------------
# Podman's Docker-compatible socket: the machine's forwarded socket on macOS,
# the rootless user socket on Linux (systemctl --user start podman.socket).
PODMAN      ?= podman
PODMAN_SOCK ?= $(shell $(PODMAN) machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}' 2>/dev/null || echo $${XDG_RUNTIME_DIR}/podman/podman.sock)
DEPS_YAML    = solutions/day$(DAY)/deploy/dev-deps.yaml

.PHONY: deps-up
deps-up: ## Start Postgres (and Redis from Day 11) in a Podman pod on 127.0.0.1
	$(PODMAN) kube play --replace $(DEPS_YAML)
	@echo 'export TEST_DATABASE_URL=postgres://payd:payd@127.0.0.1:55432/payd?sslmode=disable'
	@echo 'export TEST_REDIS_URL=redis://127.0.0.1:56379/15'

.PHONY: deps-down
deps-down: ## Stop and remove the dependency pod (and its data)
	$(PODMAN) kube down $(DEPS_YAML)

.PHONY: test-integration
test-integration: ## Race-test one day with real Postgres/Redis in testcontainers on Podman
	cd solutions/day$(DAY) && \
		DOCKER_HOST=unix://$(PODMAN_SOCK) TESTCONTAINERS_PROVIDER=podman TESTCONTAINERS_RYUK_DISABLED=true \
		go test -tags=integration -race -count=1 ./...

.PHONY: test-course
test-course: ## Test the course command (init/sync/checkpoint) against every day
	cd tools/course && COURSE_E2E_ALL=1 go test -count=1 ./...

.PHONY: check
check: ## Everything: gofmt, vet, race tests and lint for all days, script, timer and site checks
	@set -e; for d in $(DAYS); do \
		echo "== day $$d"; \
		test -z "$$(cd solutions/day$$d && gofmt -l .)" || { echo "gofmt needed in day $$d"; (cd solutions/day$$d && gofmt -l .); exit 1; }; \
		$(MAKE) --no-print-directory test DAY=$$d; \
		$(MAKE) --no-print-directory lint DAY=$$d; \
	done
	@echo "== examples"; cd examples && test -z "$$(gofmt -l .)" && go vet ./... && go test -race -count=1 ./... && $(GOLANGCI_LINT) run --config $(LINT_CFG) ./hello/... ./linesrv/... ./interview/...
	$(MAKE) --no-print-directory test-scripts
	$(MAKE) --no-print-directory test-js
	$(MAKE) --no-print-directory site-build
