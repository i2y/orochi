# The common tasks of orochi's development. `make` (or `make help`) lists them.
#
# Variables, set as `make VAR=value`:
#   RUN, PKGS   the -run pattern and the packages of test-run, race, regcheck and test-linux
#   BIN         the orochi command that build makes and the benchmarks run
#   CPYTHON     the CPython 3.15.3 that the benchmarks compare with
#   N           the runs of each program in bench
#   ARCH        arm64 or amd64: the Linux image of linux-image and test-linux
#   CPYTHON_SRC the CPython 3.15.3 source tree that linux-image builds into the image

GO          ?= go
PYTHON      ?= python3
BIN         ?= .cache/bin/orochi
CPYTHON     ?= $(or $(OROCHI_CPYTHON),$(wildcard /opt/homebrew/bin/python3.15),$(shell command -v python3.15 2>/dev/null),python3)
RUN         ?= .
PKGS        ?= ./...
N           ?= 9
ARCH        ?= arm64
CPYTHON_SRC ?= third_party/cpython-src
LINUX_IMAGE ?= orochi-linuxci:ci315-$(ARCH)

.DEFAULT_GOAL := help
.PHONY: help generate build install fmt fmt-check vet vet-testcapi cross check fetch reference-python \
	test test-run race regcheck linux-image test-linux fetch-pyperformance bench pyperformance charts \
	interpscale pgo release-check docs-serve docs-build clean

help: ## List the targets.
	@awk 'BEGIN {FS = ":.*## "} /^[a-z][a-z-]*:.*## / {printf "  %-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# Building

generate: ## Compile the frozen modules and the embedded standard library again (after changes to the compiler).
	$(GO) generate ./internal/frozen ./stdlib

stdlib/bytecode/lib-pyc.zip:
	$(GO) generate ./stdlib

build: | stdlib/bytecode/lib-pyc.zip ## Build the orochi command into BIN (with its PGO profile, cmd/orochi/default.pgo).
	$(GO) build -o $(BIN) ./cmd/orochi

install: | stdlib/bytecode/lib-pyc.zip ## Install the orochi command (go install).
	$(GO) install ./cmd/orochi

# The checks of CI's lint job

fmt: ## Format the Go sources (gofmt -w).
	@files=$$(gofmt -l .); if [ -n "$$files" ]; then gofmt -w $$files; echo "$$files"; fi

fmt-check: ## Fail if a Go source is not gofmt-formatted.
	@files=$$(gofmt -l .); if [ -n "$$files" ]; then echo "Not gofmt-formatted:"; echo "$$files"; exit 1; fi

vet: ## go vet for Linux, macOS and Windows.
	@for goos in linux darwin windows; do echo "GOOS=$$goos"; GOOS=$$goos $(GO) vet ./... || exit 1; done

cross: ## Build the command for linux/arm64, darwin/amd64 and windows/amd64.
	@for target in linux/arm64 darwin/amd64 windows/amd64; do echo "$$target"; \
		GOOS=$${target%/*} GOARCH=$${target#*/} $(GO) build -o /dev/null ./cmd/orochi || exit 1; done

vet-testcapi: ## go vet of the C API test modules, which only the build tag testcapi has.
	$(GO) vet -tags testcapi ./internal/compiler ./internal/vm ./cmd/orochi

check: fmt-check vet vet-testcapi cross ## All of CI's lint job: fmt-check, vet, vet-testcapi and cross.

# Tests

fetch: ## Fetch the sources that the tests read (CPython's, bzip2's and xz's) into third_party.
	tools/fetch-cpython.sh
	tools/fetch-bzip2-xz.sh

reference-python: ## Build CPython 3.15.3, the reference of the differential tests, into .cache/cpython.
	tools/build-cpython.sh $(CURDIR)/.cache/cpython
	@echo "Run the tests with OROCHI_CPYTHON=$(CURDIR)/.cache/cpython/bin/python3"

test: ## The full test suite, as CI runs it (long: once per change, at the end).
	$(GO) test -timeout 170m ./...

test-run: ## Focused tests, for example: make test-run RUN=TestSandbox PKGS=.
	$(GO) test -count=1 -run '$(RUN)' $(PKGS)

race: ## Focused tests under the race detector, for example: make race RUN=TestSubinterp PKGS=.
	$(GO) test -count=1 -race -run '$(RUN)' $(PKGS)

regcheck: ## Focused tests that check each access of the evaluation loops to a register: make regcheck RUN=. PKGS=./internal/vm.
	GO='$(GO)' tools/regcheck.sh test -count=1 -timeout 170m -run '$(RUN)' $(PKGS)

linux-image: ## Build the Docker image of test-linux: Ubuntu 24.04, Go and CPython 3.15.3 built from CPYTHON_SRC (ARCH=arm64 or amd64).
	docker build --platform linux/$(ARCH) --build-context cpython=$(CPYTHON_SRC) -f tools/linux/Dockerfile -t $(LINUX_IMAGE) .

test-linux: ## The tests on Linux, in Docker: all of them, or RUN and PKGS (make linux-image first).
	OROCHI_LINUX_ARCH=$(ARCH) OROCHI_LINUX_IMAGE=$(LINUX_IMAGE) \
		tools/linux/run.sh . go test -count=1 -timeout 170m -run '$(RUN)' $(PKGS)

# Measurements (docs/benchmarks.md)

fetch-pyperformance: ## Fetch pyperformance, pyperf and the packages that its benchmarks import.
	tools/fetch-pyperformance.sh
	tools/fetch-pyperformance-deps.sh

bench: build ## Time the programs of bench/ on orochi and CPython, N runs each (OUT=file for the table).
	$(GO) run ./scripts/benchrunner -n $(N) -orochi $(abspath $(BIN)) -python $(CPYTHON) $(if $(OUT),-out $(OUT))

pyperformance: build ## Run pyperformance on orochi and CPython (ARGS: the runner's arguments, such as row names).
	$(PYTHON) -I scripts/pyperfrun/runner.py --orochi $(abspath $(BIN)) --cpython $(CPYTHON) $(ARGS)

charts: ## Draw docs/images again: make charts REPORT=<pyperformance report> BENCH='<bench tables>'.
	$(PYTHON) -I scripts/benchcharts/charts.py docs/images $(REPORT) $(BENCH)

interpscale: ## Measure how interpreters made with New scale on goroutines.
	$(GO) run ./scripts/interpscale

pgo: ## Make cmd/orochi/default.pgo again (tools/gen-pgo.sh).
	tools/gen-pgo.sh

# The documentation site (zensical.toml, docs/), with Zensical run by uv

ZENSICAL ?= uvx --from zensical==0.1.6 zensical

docs-serve: ## Preview the documentation site at http://localhost:8000.
	$(ZENSICAL) serve

# Not build --clean: Zensical keeps its cache in .cache/, where the build of
# orochi and the reference CPython are too, and --clean deletes all of it.
docs-build: ## Build the documentation site into site/.
	$(ZENSICAL) build

# Releases (docs/go-api.md, "Making a release")

release-check: ## Compile the frozen modules and the standard library again, and test them.
	$(GO) generate ./internal/frozen ./stdlib
	$(GO) test -count=1 ./stdlib ./internal/frozen
	git status --short

clean: ## Remove the command that build makes.
	rm -f $(BIN)
