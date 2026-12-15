GO ?= go
GOOS ?= linux
GOARCH ?= $(shell $(GO) env GOARCH)
VERSION ?= dev
DIST ?= dist
ARCHES ?= amd64 arm64

LDFLAGS := -s -w -X main.version=$(VERSION)
TEST_BIN := $(DIST)/klepkg-test-linux-amd64

.PHONY: build release test-bin vet test lint e2e verify-static check clean

build:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) \
		$(GO) build -trimpath -ldflags '$(LDFLAGS)' \
		-o $(DIST)/klepkg ./cmd/klepkg

release:
	@mkdir -p $(DIST)
	@set -eu; \
	names=""; \
	for arch in $(ARCHES); do \
		out="klepkg-$(VERSION)-linux-$$arch"; \
		names="$$names $$out"; \
		CGO_ENABLED=0 GOOS=linux GOARCH="$$arch" \
			$(GO) build -trimpath -ldflags '$(LDFLAGS)' \
			-o "$(DIST)/$$out" ./cmd/klepkg; \
	done; \
	cd "$(DIST)" && sha256sum $$names > SHA256SUMS.tmp && mv SHA256SUMS.tmp SHA256SUMS

test-bin:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
		$(GO) build -trimpath -ldflags '-s -w -X main.version=test' \
		-o $(TEST_BIN) ./cmd/klepkg

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

lint:
	uv --directory test sync --locked
	uv --directory test run --locked ruff check .
	uv --directory test run --locked ruff format --check .

e2e: test-bin
	KLEPKG_E2E=1 KLEPKG_BIN="$(abspath $(TEST_BIN))" \
		uv --directory test run --locked pytest e2e -v

verify-static:
	@set -eu; \
	for file in "$(DIST)"/klepkg-*; do \
		[ -e "$$file" ] || continue; \
		if ldd "$$file" 2>&1 | grep -q 'not a dynamic executable\|not found'; then \
			continue; \
		fi; \
		echo "$$file is dynamically linked" >&2; \
		exit 1; \
	done

check: vet test lint

clean:
	rm -rf $(DIST) coverage.out
