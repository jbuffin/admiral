.PHONY: build test test-go test-short lint vet lint-web lint-docs lint-comments checks-history check e2e e2e-go e2e-critical release check-windows admiralw

COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)$(shell git diff --quiet HEAD 2>/dev/null || echo -dirty)
BIN ?= bin/admiral

# The dev build carries the test seam to a fake push service (cmd/admiral/push_e2e.go); make release builds without it.
build:
	npm --prefix web run build
	go build -tags e2e -trimpath -ldflags "-X main.commit=$(COMMIT)" -o $(BIN) ./cmd/admiral
	@# A released Mac binary has the hardened runtime and this entitlement, so local use and the e2e runs have it too.
	@if [ "$$(uname -s)" = Darwin ] && [ "$$(go env GOOS)" = darwin ]; then codesign --force --sign - --options runtime --identifier dev.jasonbuffin.admiral --entitlements packaging/admiral.entitlements $(BIN); fi

test: test-go
	npm --prefix web test

# internal/ships tests mostly wait on tmux and ticks, so go test's default of one at a time per core starves a
# 3-core runner: run one per core, and never fewer than 6.
ifeq ($(origin SHIPS_PARALLEL),undefined)
SHIPS_PARALLEL := $(shell n=$$(sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null); if [ "$$n" -ge 6 ] 2>/dev/null; then echo $$n; else echo 6; fi)
endif

# The Go half of make test, which CI's macos-test job runs without Vitest.
# -race fails a goroutine that touches a test's state after it ended (docs/agents/testing.md).
# internal/ships runs alone: sharing a small runner, it reaches go test's 10-minute limit for one package.
test-go:
	status=0; \
	go test -race -count=1 -parallel $(SHIPS_PARALLEL) ./internal/ships || status=$$?; \
	go test -race -count=1 $$(go list ./... | grep -v -e /e2e -e '/internal/ships$$') || status=$$?; \
	exit $$status

# The unit tests minus the ones that need tmux or macOS (they skip under
# -short). CI's ubuntu job runs this.
test-short:
	go test -race -short -count=1 $$(go list ./... | grep -v /e2e)
	npm --prefix web test
	sh scripts/clean-test-permissions_test.sh

# CI's ubuntu job: no tmux, no browser, nothing macOS-only. A pull request's
# other jobs run the rest (see AGENTS.md).
check: build lint test-short check-windows

# Windows can't run here: build and vet it, so a change that breaks it fails. The tags add the e2e build and the packaging tests.
check-windows: admiralw
	GOOS=windows GOARCH=amd64 go build ./...
	GOOS=windows GOARCH=amd64 go vet ./...
	GOOS=windows GOARCH=amd64 go vet -tags "e2e packaging" ./...
	GOOS=windows GOARCH=arm64 go build ./...
	GOOS=windows GOARCH=arm64 go vet ./...
	GOOS=windows GOARCH=arm64 go vet -tags "e2e packaging" ./...

lint: lint-docs lint-comments lint-web vet
	npm --prefix web run typecheck

# The part of make lint that depends on the OS: vet on Linux skips the macOS-only
# files, so CI's macos-test job runs it too.
vet:
	go vet ./...
	go vet -tags packaging ./e2e/
	go vet -tags e2e ./cmd/admiral

lint-comments:
	sh scripts/lint-comments.sh

# How many checks scripts/checks/ held at each commit that touched it.
checks-history:
	sh scripts/checks-history.sh

# Untyped ESLint over web/src and web/e2e; web/eslint-suppressions.json lists the exceptions.
lint-web:
	cd web && node_modules/.bin/eslint --max-warnings 0 src e2e

# Every tracked Markdown file: markdownlint, then relative links and anchors.
# External URLs are never fetched.
DOCS = $(shell git ls-files '*.md')
lint-docs:
	web/node_modules/.bin/markdownlint-cli2 $(DOCS)
	cd web && node_modules/.bin/remark --frail --quiet --no-stdout --use remark-validate-links $(addprefix ../,$(DOCS))
	sh scripts/lint-agent-docs.sh
	sh scripts/lint-agent-docs_test.sh

# The Go e2e tests run in parallel, E2E_PARALLEL at a time (each starts its
# own Admiral and tmux server). Twelve was the fastest setting that passed run
# after run on a 16-core Mac, so the default keeps that share: 3/4 of the cores
# (at least 1), or 12 when the core count can't be read.
ifeq ($(origin E2E_PARALLEL),undefined)
E2E_PARALLEL := $(shell n=$$(sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null); if [ "$$n" -ge 1 ] 2>/dev/null; then p=$$((n * 3 / 4)); echo $$((p > 0 ? p : 1)); else echo 12; fi)
endif
# The Go e2e suite's one clock: its waits have no budgets of their own, so a hang
# fails here, with the stuck Admirals' goroutines in the log.
E2E_TIMEOUT ?= 20m

e2e: build
	go test -count=1 -timeout $(E2E_TIMEOUT) -parallel $(E2E_PARALLEL) ./e2e/...
	npm --prefix web run e2e

# The Go e2e tests with the packaging checks, which `make e2e` leaves out: what the
# linux-e2e job runs, and the first half of e2e-critical.
e2e-go: build
	go test -count=1 -timeout $(E2E_TIMEOUT) -parallel $(E2E_PARALLEL) -tags packaging ./e2e/...

# What macos-e2e runs, on pull requests and in the release: the Go e2e tests, the
# packaging checks (build tag packaging, which make e2e leaves out) and the
# @critical browser journeys. The macOS runner's virtual GPU resets under WebKit
# about 40 times a minute, so the full browser suite runs on CI's ubuntu runners.
e2e-critical: e2e-go
	npm --prefix web run e2e -- --grep @critical

# The release: a clean UI build, then a tarball with its checksum in $(DIST) for
# each target, every binary stamped with the version and commit. On a Mac the
# targets are darwin/arm64 (checked with codesign) and both Linux builds; on
# Linux, only the Linux builds. $(BIN) is the binary for the machine running
# this, so its --version runs. A shared build never carries official logos, so
# the target refuses when the folder holds any. Never strip the darwin binary:
# the Go linker's ad-hoc signature covers it. The darwin tarball goes through
# packaging/sign-macos.sh next, which signs and notarizes it.
# One version rule: tag v<x.y.z>, version <x.y.z>. A leading v is dropped here,
# once, so the tarball name, --version, install.sh and the formula agree.
# VERSION and OFFICIAL_LOGOS come from the command line only, never the
# environment; BIN and DIST may come from either.
ifeq ($(origin VERSION),command line)
RAW_VERSION := $(VERSION)
else
RAW_VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
endif
override VERSION := $(patsubst v%,%,$(RAW_VERSION))
DIST ?= dist
OFFICIAL_LOGOS = web/logos/official
# uname, not GOOS or GOARCH: a caller's Go environment must not pick the set.
# A GOOS=windows argument does: it builds the Windows zips, both architectures
# unless a GOARCH argument names one.
BUILD_OS := $(shell uname -s | tr '[:upper:]' '[:lower:]')
BUILD_ARCH := $(shell uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')
INSTALLER = packaging/install.sh
ifeq ($(origin GOOS),command line)
WINDOWS_ARCHES = amd64 arm64
ifeq ($(origin GOARCH),command line)
RELEASE_ARCHES = $(filter $(WINDOWS_ARCHES),$(GOARCH))
else
RELEASE_ARCHES = $(WINDOWS_ARCHES)
endif
RELEASE_TARGETS = $(addprefix windows/,$(RELEASE_ARCHES))
INSTALLER = packaging/install.ps1
# Only a Windows machine has a binary of its own among these.
BIN_TARGET = $(shell go env GOHOSTOS)/$(shell go env GOHOSTARCH)
else ifeq ($(BUILD_OS),darwin)
RELEASE_TARGETS = darwin/arm64 linux/amd64 linux/arm64
BIN_TARGET = darwin/arm64
else
RELEASE_TARGETS = linux/amd64 linux/arm64
BIN_TARGET = linux/$(BUILD_ARCH)
endif

# Not $(MAKE) in the recipe: make runs such a line even under -n, and this one is the whole release.
SUBMAKE = $(MAKE)

# The one place admiralw is built: the GUI subsystem keeps Windows from giving it a console window.
ADMIRALW ?= bin/admiralw.exe
admiralw:
	CGO_ENABLED=0 GOOS=windows go build -trimpath -ldflags "-H=windowsgui" -o $(ADMIRALW) ./cmd/admiralw

release:
	@test -n "$(VERSION)" || { echo "make release: VERSION is empty; give a version or build from a git checkout" >&2; exit 1; }
ifeq ($(origin GOOS),command line)
	@test '$(GOOS)' = windows || { echo "make release: the only GOOS it takes is windows" >&2; exit 1; }
	@test -n '$(RELEASE_TARGETS)' || { echo "make release: GOARCH must be amd64 or arm64" >&2; exit 1; }
else
	@case ' $(RELEASE_TARGETS) ' in *' $(BIN_TARGET) '*) ;; *) echo "make release: no release target for $(BUILD_OS)/$$(uname -m); it builds on x86_64 and aarch64 only" >&2; exit 1;; esac
endif
	@for d in '$(OFFICIAL_LOGOS)' web/logos/official; do \
		if [ -n "$$(find -L "$$d" ! -type d ! -name '.*' 2>/dev/null)" ]; then \
		echo "make release: $$d holds official logos; a shared build ships the placeholders. Move them away and run again." >&2; exit 1; fi; done
	rm -rf web/dist
	npm --prefix web run build
	@for l in Cl Co Cx; do grep -rq "\"$$l\"" web/dist/assets || { echo "make release: the built UI has no $$l placeholder logo" >&2; exit 1; }; done
	mkdir -p $(DIST)
	cp $(INSTALLER) $(DIST)/$(notdir $(INSTALLER))
	@set -e; for t in $(RELEASE_TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; name=admiral-$(VERSION)-$$os-$$arch; stage=$(DIST)/$$name; \
		if [ "$$os" = windows ]; then exe=admiral.exe; pkg=$$name.zip; else exe=admiral; pkg=$$name.tar.gz; fi; \
		rm -rf $$stage $(DIST)/$$pkg $(DIST)/$$pkg.sha256; \
		mkdir -p $$stage; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "-X main.version=$(VERSION) -X main.commit=$(COMMIT)" -o $$stage/$$exe ./cmd/admiral; \
		if [ "$$os" = darwin ]; then codesign -v $$stage/admiral; fi; \
		if [ "$$os" = windows ]; then "$(SUBMAKE)" admiralw GOARCH=$$arch ADMIRALW=$$stage/admiralw.exe; fi; \
		if [ "$$t" = '$(BIN_TARGET)' ]; then mkdir -p $(dir $(BIN)); cp $$stage/$$exe $(BIN)$${exe#admiral}; \
			if [ "$$os" = windows ]; then cp $$stage/admiralw.exe $(dir $(BIN))admiralw.exe; fi; fi; \
		cp LICENSE $$stage/LICENSE; \
		GOOS=$$os GOARCH=$$arch sh packaging/notices.sh > $$stage/THIRD_PARTY_NOTICES; \
		if [ "$$os" = windows ]; then GOOS= GOARCH= go run ./packaging/makezip $(DIST) $$name; else sh packaging/make-tarball.sh $(DIST) $$name; fi; \
		if command -v sha256sum >/dev/null 2>&1; then sum="sha256sum"; else sum="shasum -a 256"; fi; \
		(cd $(DIST) && $$sum $$pkg > $$pkg.sha256); \
		rm -rf $$stage; \
		echo "$(DIST)/$$pkg"; \
	done
