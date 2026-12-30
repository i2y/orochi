# Development

## Build

```console
$ git clone https://github.com/i2y/orochi
$ cd orochi
$ make build          # the command, in .cache/bin/orochi
```

You need Go 1.27. The build needs nothing outside the repository, and `go build ./cmd/orochi` works too. `make build` also compiles the embedded standard library's bytecode once, for a fast start-up, and builds with the profile-guided optimization profile `cmd/orochi/default.pgo`.

## The Makefile

Run `make` to list every target. The ones you use most:

| Target | What it does |
|---|---|
| `make build` | Build the command into `.cache/bin/orochi` |
| `make fetch` | Download the sources that the tests read: CPython's, bzip2's and xz's |
| `make test` | The full test suite, as continuous integration runs it |
| `make test-run RUN=TestSandbox PKGS=.` | Focused tests |
| `make race RUN=TestSubinterp PKGS=.` | Focused tests under the race detector |
| `make check` | gofmt, `go vet` for three systems, and cross-builds: the lint job of CI |
| `make linux-image`, `make test-linux` | The tests on Linux, in Docker |
| `make bench` | Time the programs of `bench/` on orochi and on CPython |
| `make pyperformance` | Run the pyperformance benchmarks on both |
| `make generate` | Compile the frozen modules and the standard library again, after compiler changes |
| `make docs-serve` | Preview this site at http://localhost:8000 |

## Tests

The tests read CPython's sources, and many of them compare orochi's output with a real CPython 3.15.3:

```console
$ make fetch
$ make test
```

The differential tests look for CPython in `$OROCHI_CPYTHON`, then `/opt/homebrew/bin/python3`, then `python3` on your `PATH`. They skip when they find none. `make reference-python` builds the exact CPython 3.15.3 that they expect.

On an Apple M4 Max, `internal/vm` takes about eight minutes, the root package about three, and each other package about a minute or less.

### On Linux, from a Mac

`tools/linux` has a Docker image with Ubuntu 24.04, Go and CPython 3.15.3:

```console
$ make linux-image                  # once, about five minutes
$ make test-linux                   # the full suite
$ make test-linux RUN=TestSandbox PKGS=.
```

`ARCH=amd64` uses an x86-64 image instead. On Apple silicon, it runs under emulation.

### The C API tests

CPython tests its C API with extension modules written in C: `_testcapi`, `_testlimitedcapi`, `_testinternalcapi`, `_testbuffer`, `_testclinic` and others. orochi has Go translations of them, for the functions whose C API orochi's Go code has too, so that `test_capi`, `test_import`, `test_buffer`, `test_clinic` and others test that code. They are in the files `*testcapi*.go` of `internal/vm`, behind the build tag `testcapi`: the normal command has none of them.

```console
$ tools/build-testcapi.sh /tmp/testcapi              # the command, in /tmp/testcapi/bin/orochi
$ PYTHONPATH=third_party/cpython-src/Lib /tmp/testcapi/bin/orochi -m test test_capi
```

The comment at the top of each file says how the file differs from C's and which functions it leaves out. A test of a function that is left out fails or is skipped. After a change to a Go function that has the name of a C API function, run `make vet-testcapi`, as CI does: the translations call many functions that nothing else calls.

### The registers of the evaluation loops

The table `bytecode.RegEffects` (`internal/bytecode/defassign.go`) says which registers each instruction reads and writes. The interpreter relies on it to drop values that nothing reads again, and `orochi-compile` to translate the instructions. The regcheck build compares it with what the evaluation loops really do:

```console
$ make regcheck RUN=. PKGS=./internal/vm                          # the tests of the interpreter
$ tools/regcheck.sh build -o /tmp/orochi-regcheck ./cmd/orochi    # a command, for programs of your own
```

A difference ends the process with a message that names the instruction and the line in the Go code. Run it after a change to the loops, to that table or to an instruction, and before a release that has such a change. CI only tests that the build finds faults.

`tools/regcheckgen` makes copies of the sources in which each access to `regs` calls the checker, and `go build -overlay` compiles those. It fails for a use of `regs` that it does not know. The comment at the top of `internal/vm/regcheck_on.go` says what is checked and what is not.

## Continuous integration

GitHub Actions runs the tests:

- on Ubuntu 24.04 (x86-64) on every push to `main` and on every pull request;
- on macOS 26 (arm64) once a day on `main`, and on every pull request.

Before a release, `gh workflow run ci.yml --ref main` runs both for the commit that is released.

Both build the CPython 3.15.3 that the tests compare with (`tools/build-cpython.sh`) and keep it in the cache of Actions. They also fetch uv (`tools/fetch-uv.sh`), which some tests of `orochi.sync` run; on your computer these tests use the uv on `PATH`, and skip without one.

It also checks formatting and runs `go vet` for Linux, macOS and Windows, and vets and loads the C API test modules. It also builds the command for linux/arm64, darwin/amd64 and windows/amd64.

## The Python package

`python/` has the package [`orochi-sandbox`](../guide/python.md): the client in Python, and `python/runtime`, a Go module of its own that is built from a released version of orochi.

```console
$ python3 python/build_wheel.py                  # the wheel for this system, in python/dist
$ python3 -m venv .cache/venv && .cache/venv/bin/pip install python/dist/*.whl
$ .cache/venv/bin/python -m unittest discover -s python/tests
```

After a release of orochi, raise the version in `python/runtime/go.mod` (`go get github.com/i2y/orochi@vX.Y.Z` there) and in `python/pyproject.toml`; a repair of the package alone is `X.Y.Z.post1`. Then `gh workflow run python.yml -f publish=true` builds the wheels, tests them on Linux and macOS, and publishes them on PyPI.

## Measuring performance

```console
$ make bench OUT=bench.md                       # bench/, nine runs each
$ make fetch-pyperformance && make pyperformance
$ make charts REPORT=<report> BENCH='bench.md'  # redraw docs/images
```

[Performance](../benchmarks.md) explains the method and the environment of the published numbers.

## Generated code

The parser, the frozen modules and the embedded standard library are generated and checked in, and the generators are under `tools/`. `make generate` brings the frozen modules and the standard library's bytecode up to date. `make pgo` makes the PGO profile again.

## This site

The site is built with [Zensical](https://zensical.org) from `zensical.toml` and `docs/`. Some pages include sections of `README.md`. `make docs-serve` previews it, and the `Docs` workflow publishes it.
