GO ?= go
BINARY_DIR := bin
VERSION ?= $(shell cat VERSION 2>/dev/null || echo 0.1.0)
LDFLAGS := -X 'github.com/sxh-io/sxh/internal/version.Version=$(VERSION)'
COVERAGE_THRESHOLD ?= 90

.PHONY: build test coverage check-coverage lint fmt vet race check e2e bench clean release
.PHONY: test-short tui-e2e tui-e2e-tmux tui-e2e-race tui-e2e-cover

build:
	$(GO) build -ldflags "$(LDFLAGS)" -o $(BINARY_DIR)/sxh ./cmd/sxh
	$(GO) build -ldflags "$(LDFLAGS)" -o $(BINARY_DIR)/sxhd ./cmd/sxhd
	$(GO) build -ldflags "$(LDFLAGS)" -o $(BINARY_DIR)/sxh-tui ./cmd/sxh-tui

test:
	$(GO) test ./...

coverage:
	$(GO) test -count=1 -timeout 900s -coverprofile=coverage.out \
		-coverpkg=./internal/...,./pkg/... ./internal/... ./pkg/... ./tests/...
	python3 scripts/merge-coverage.py coverage.out coverage.merged.out
	$(GO) tool cover -func=coverage.merged.out | tail -1

check-coverage:
	COVERAGE_THRESHOLD=$(COVERAGE_THRESHOLD) sh scripts/check-coverage.sh

lint:
	golangci-lint run ./... || echo "golangci-lint not installed; skipping"

fmt:
	gofmt -w .

vet:
	$(GO) vet ./...

race:
	$(GO) test -race -count=1 ./...

check: fmt vet lint test race

e2e:
	$(GO) test -count=1 -timeout 600s ./tests/e2e/... ./tests/resilience/...

# Fast developer loop: skips every terminal-driven and subprocess test.
test-short:
	$(GO) test -short ./...

# Terminal-driven end-to-end tests of sxh-tui (docs/testing-tui.md).
# tui-e2e uses the pty + vt backend and never needs tmux. tui-e2e-tmux runs
# the same scenarios in tmux: without tmux >= 3.0 they skip, or fail when
# SXH_E2E_REQUIRE_TMUX=1. Captures land in tests/tui/artifacts/.
TUI_E2E_PKGS := ./tests/tui/...
TUI_E2E_COVERDIR := $(abspath tests/tui/artifacts/coverage)

tui-e2e:
	SXH_E2E_TMUX=0 SXH_E2E_REQUIRE_TMUX=0 $(GO) test -count=1 -timeout 900s $(TUI_E2E_PKGS)

tui-e2e-tmux:
	SXH_E2E_TMUX=1 $(GO) test -count=1 -timeout 900s $(TUI_E2E_PKGS)

tui-e2e-race:
	SXH_E2E_RACE=1 $(GO) test -race -count=1 -timeout 1800s $(TUI_E2E_PKGS)

# Coverage of the sxh-tui and sxhd binaries while the scenarios drive them
# (go build -cover + GOCOVERDIR), as a profile merge-coverage.py accepts.
tui-e2e-cover:
	rm -rf $(TUI_E2E_COVERDIR)
	mkdir -p $(TUI_E2E_COVERDIR)/data
	SXH_E2E_TMUX=0 SXH_E2E_REQUIRE_TMUX=0 SXH_E2E_COVER=1 SXH_E2E_COVERDIR=$(TUI_E2E_COVERDIR)/data \
		$(GO) test -count=1 -timeout 1800s $(TUI_E2E_PKGS)
	$(GO) tool covdata textfmt -i=$(TUI_E2E_COVERDIR)/data -o $(TUI_E2E_COVERDIR)/tui-e2e.cover.out
	$(GO) tool covdata percent -i=$(TUI_E2E_COVERDIR)/data | tail -5

bench:
	$(GO) test -bench=. -benchmem -run=^$$ ./internal/actor/...

clean:
	rm -rf $(BINARY_DIR) coverage.out coverage.merged.out

release: build
	@echo "sxh $(VERSION) — binaries in ./bin"
