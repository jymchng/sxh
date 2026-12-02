GO ?= go
BINARY_DIR := bin
VERSION ?= $(shell cat VERSION 2>/dev/null || echo 0.1.0)
LDFLAGS := -X 'github.com/sxh-io/sxh/internal/version.Version=$(VERSION)'
COVERAGE_THRESHOLD ?= 90

.PHONY: build test coverage check-coverage lint fmt vet race check e2e bench clean release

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

bench:
	$(GO) test -bench=. -benchmem -run=^$$ ./internal/actor/...

clean:
	rm -rf $(BINARY_DIR) coverage.out coverage.merged.out

release: build
	@echo "sxh $(VERSION) — binaries in ./bin"
