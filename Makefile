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
site-serve: venv ## Preview at http://localhost:8000/go-for-cpp-engineers/ with live reload
	$(ZENSICAL) serve

.PHONY: site-build
site-build: venv ## Build the site into ./site and fail on broken links or snippets
	$(ZENSICAL) build --clean --strict

.PHONY: test-js
test-js: ## Run the Pomodoro timer unit tests (Node 20+)
	node --test tests/js/*.test.js
