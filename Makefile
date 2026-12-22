.PHONY: build build-linux-amd64 build-linux-arm64 release-bundle hermit-manifest install vet test validate check fmt clean

GO := ./bin/go
LDFLAGS := -s -w
DEFAULT_PREFIX := $(shell if [ -d /opt/homebrew/bin ] && [ -w /opt/homebrew/bin ]; then echo /opt/homebrew/bin; else echo "$(HOME)/bin"; fi)
PREFIX ?= $(DEFAULT_PREFIX)

build:
	@mkdir -p dist
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/validate-factory ./cmd/validate-factory
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/verify-gate ./cmd/verify-gate
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/garden-init ./cmd/garden-init
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/trellis-run ./cmd/trellis-run
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/trellis-retro ./cmd/trellis-retro

build-linux-amd64:
	@mkdir -p dist
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/validate-factory-linux-amd64 ./cmd/validate-factory
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/verify-gate-linux-amd64 ./cmd/verify-gate
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/garden-init-linux-amd64 ./cmd/garden-init
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/trellis-run-linux-amd64 ./cmd/trellis-run
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/trellis-retro-linux-amd64 ./cmd/trellis-retro

build-linux-arm64:
	@mkdir -p dist
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/validate-factory-linux-arm64 ./cmd/validate-factory
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/verify-gate-linux-arm64 ./cmd/verify-gate
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/garden-init-linux-arm64 ./cmd/garden-init
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/trellis-run-linux-arm64 ./cmd/trellis-run
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o dist/trellis-retro-linux-arm64 ./cmd/trellis-retro

release-bundle:
	./scripts/package-release.sh "$(VERSION)"

CHECKSUMS ?= dist/release/SHA256SUMS.txt
OUT ?= dist/release/software-factory.hcl

hermit-manifest:
	$(GO) run ./scripts/hermit-manifest --version "$(VERSION)" --checksums "$(CHECKSUMS)" $(if $(MANIFEST),--manifest "$(MANIFEST)") --out "$(OUT)" $(if $(REPO),--repo "$(REPO)")

install: build
	@mkdir -p "$(PREFIX)"
	cp dist/validate-factory dist/verify-gate dist/garden-init dist/trellis-run dist/trellis-retro "$(PREFIX)/"
	@echo "Installed factory CLIs to $(PREFIX)"

vet:
	$(GO) vet ./...

test:
	$(GO) test -v ./...
	$(GO) test -v -overlay=docs/specs/testdata/HND-2026-0006/overlay.json -run '^TestReplay' ./cmd/trellis-run

validate: build
	./dist/validate-factory --strict --check-recipes
	./dist/verify-gate assumption-graph --repo . --dirs docs --schemas schemas --require-nodes

check: build vet test validate

fmt:
	./bin/gofmt -w cmd internal scripts

clean:
	rm -rf dist
