# chantty — development and release tasks.
# Run `make` or `make help` for a summary of targets.

SHELL   := /bin/sh
BINARY  := chantty
MODULE  := chantty
PREFIX  ?= /usr/local
DESTDIR ?=
GO      ?= go
PYTHON  ?= python3

# Version stamping: override with `make build VERSION=0.1.0 COMMIT=abc1234`.
VERSION ?= 0.1.0
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || true)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION) -X $(MODULE)/internal/version.Date=$(DATE)
ifneq ($(strip $(COMMIT)),)
LDFLAGS += -X $(MODULE)/internal/version.Commit=$(COMMIT)
endif

.DEFAULT_GOAL := help
.PHONY: help build install test race vet fmt smoke live-test release-dry bench clean

help: ## Show this help
	@echo "chantty make targets:"
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  %-13s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build bin/chantty (CGO_ENABLED=0, -trimpath, version stamped via -ldflags)
	@mkdir -p bin
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/chantty
	@echo "built bin/$(BINARY) (VERSION=$(VERSION))"

install: build ## Install the binary to $(DESTDIR)$(PREFIX)/bin (default /usr/local/bin)
	@mkdir -p "$(DESTDIR)$(PREFIX)/bin"
	install -m 0755 bin/$(BINARY) "$(DESTDIR)$(PREFIX)/bin/$(BINARY)"
	@echo "installed $(DESTDIR)$(PREFIX)/bin/$(BINARY)"

test: ## Run the offline test suite (go test -count=1 ./...)
	$(GO) test -count=1 ./...

race: ## Run the test suite with the race detector
	$(GO) test -race -count=1 ./...

vet: ## Run go vet, including a compile check of the opt-in live tests
	$(GO) vet ./...
	$(GO) vet -tags=live ./...
	@echo "go vet clean"

fmt: ## Verify gofmt formatting (fails and lists files if not clean)
	@files="$$(gofmt -l .)"; \
	if [ -n "$$files" ]; then echo "gofmt needed:"; echo "$$files"; exit 1; fi; \
	echo "gofmt clean"

smoke: ## Build a temporary binary and run the end-to-end PTY smoke test (--demo)
	@set -e; \
	tmp="$$(mktemp -d)"; \
	trap 'rm -rf "$$tmp"' EXIT; \
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o "$$tmp/$(BINARY)" ./cmd/chantty; \
	$(PYTHON) scripts/pty_smoke.py "$$tmp/$(BINARY)" --demo

live-test: ## Opt-in live 4chan API + real s.jpg thumbnail test (not for CI)
	$(GO) test -tags=live -v ./internal/api ./internal/media

release-dry: ## Build folder-wrapped cross-platform archives + checksums.txt into dist/
	VERSION="$(VERSION)" COMMIT="$(strip $(COMMIT))" DATE="$(DATE)" bash scripts/package.sh dist

bench: ## Run the thread rendering benchmarks with allocation stats
	$(GO) test -run '^$$' -bench=. -benchmem ./internal/tui

clean: ## Remove local build outputs (bin/, dist/)
	rm -rf bin dist
