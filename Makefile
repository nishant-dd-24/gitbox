GO      ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -s -w -X github.com/nishant-dd-24/gitbox/internal/version.Version=$(VERSION) \
           -X github.com/nishant-dd-24/gitbox/internal/version.Commit=$(COMMIT)

.PHONY: build test vet vet-windows fmt-check check integration

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o bin/gitbox ./cmd/gitbox

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

# The code and tests for Windows, compiled and vetted from any system;
# CI runs the tests themselves on Windows.
vet-windows:
	GOOS=windows CGO_ENABLED=0 $(GO) vet ./...

fmt-check:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

# check is the gate every commit must pass.
check: fmt-check vet vet-windows test build

# integration runs sandbox tests against the built binary; needs bubblewrap
# and must run as an unprivileged user.
integration: build
	GITBOX_BIN=$(CURDIR)/bin/gitbox $(GO) test -tags integration -count=1 ./test/...
	# The Git journeys again, with Trusted Mode's local steps (PLAN 18.6).
	GITBOX_BIN=$(CURDIR)/bin/gitbox $(GO) test -count=1 ./internal/app/ ./internal/trusted/
