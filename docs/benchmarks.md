# Benchmarks

The method, the environment and every result behind the figures in the
README's [Performance](../README.md#performance) section. Every figure is
orochi's time divided by CPython 3.14.6's time on the same machine: lower is
faster, and below 1 orochi is faster than CPython. Means are geometric.

## Environment

| | |
|---|---|
| Machine | Apple M4 Max (10 performance and 4 efficiency cores), 36 GB of memory, macOS 27.0.1 |
| orochi | Commit 4a9c5bc, built as a release is (docs/go-api.md, "Making a release"): `go generate ./stdlib` for the standard library's compiled bytecode, then `go build ./cmd/orochi` (Go 1.27.0, with the PGO profile `cmd/orochi/default.pgo`, no build flags) |
| CPython | 3.14.6 from Homebrew, built by Clang 21 with PGO and LTO (`--enable-optimizations --with-lto`), without the experimental JIT |
| Environment variables | Both interpreters run with an empty environment, except that `bench/` gives orochi `PYTHONPATH` (the standard library's sources) and pyperformance gives both `PATH` and `HOME`. So orochi uses its default `GOGC=500`. `scripts/interpscale` is a Go program of its own and runs with Go's default `GOGC=100` |

## bench/

The 21 programs of [`bench/`](../bench) are small and CPU-bound, the kind of
program the interpreter loop was tuned on. Each times its own work with
`time.perf_counter()` and prints the milliseconds, so start-up is not counted.
`go run ./scripts/benchrunner -n 9` runs every program nine times on each
interpreter, alternating, and keeps the best time of each. The table gives
the means of two such runs on 2026-12-17, which differ by at most 8% on any
program: other builds and tests ran on the machine at the same time. Geometric
mean: 0.62. On 2026-12-16, under `GOGC=100` instead of the
command's default `GOGC=500`, it was 0.63 against 0.62.

| program | what it does | orochi ms | CPython ms | orochi/CPython |
|---|---|---:|---:|---:|
| `01_loop_arithmetic` | a while loop of int arithmetic | 83.2 | 228.3 | 0.36 |
| `02_function_calls` | calls of a small function | 30.5 | 71.8 | 0.42 |
| `03_fib` | recursive calls (fib) | 28.6 | 36.5 | 0.78 |
| `04_object_attr` | instance creation and an attribute load | 78.3 | 113.2 | 0.69 |
| `05_dict_update` | dict stores and loads | 29.6 | 59.7 | 0.50 |
| `06_instance_method` | instance creation and a method call | 45.7 | 57.3 | 0.80 |
| `07_dict_iter` | iteration over keys, values and items of a dict | 15.9 | 44.2 | 0.36 |
| `08_str_ops` | str methods, join and count | 15.1 | 15.5 | 0.98 |
| `09_method_calls` | method calls on one instance | 38.2 | 78.8 | 0.49 |
| `10_global_builtin` | global and builtin loads (`len`) | 29.0 | 86.9 | 0.33 |
| `11_list_ops` | list append, indexing and iteration | 35.1 | 98.5 | 0.36 |
| `12_closures` | closures | 48.9 | 90.2 | 0.54 |
| `13_generators` | generators | 18.3 | 42.5 | 0.43 |
| `14_try_except` | raising and catching exceptions | 40.5 | 38.9 | 1.04 |
| `15_str_concat_format` | str concatenation, `%`, `format` and f-strings | 31.6 | 41.1 | 0.77 |
| `16_nbody` | n-body simulation (floats) | 34.5 | 48.7 | 0.71 |
| `17_spectral_norm` | spectral norm (int and float arithmetic) | 45.8 | 84.3 | 0.54 |
| `18_fannkuch` | fannkuch (list slices and swaps) | 196.6 | 185.6 | 1.06 |
| `19_float` | float math in objects | 25.6 | 27.1 | 0.95 |
| `20_chaos` | chaos game (objects and floats) | 27.3 | 28.7 | 0.95 |
| `21_richards` | richards (classes and method calls) | 161.9 | 177.7 | 0.91 |

## pyperformance

[pyperformance](https://github.com/python/pyperformance) 1.14.0, run with
[`scripts/pyperfrun`](../scripts/pyperfrun/README.md) on 2026-12-17. It runs
each benchmark in process through a stand-in for pyperf, so that both
implementations do the same work: the loop count doubles until a timed call
takes 0.2 s, then one warm-up and five timed values, of which it takes the
median. Each benchmark runs three times per implementation, alternating, one
process at a time, and its time is the median of the three. Other builds and
tests ran on the machine at the same time. The alternation spreads their load
over both implementations, but single rows vary more than on an idle machine.

The groups are by where a program spends its time:

| group | rows | geometric mean | faster than CPython | examples (orochi/CPython) |
|---|---:|---:|---:|---|
| Small Python programs | 24 | 1.09 | 8 | `pidigits` 0.42, `spectral_norm` 0.56, `nbody` 0.67, `richards` 0.77, `float` 0.96, `chaos` 0.99, `go` 1.04, `raytrace` 1.07, `generators` 1.51 |
| asyncio | 19 | 1.16 | 6 | `async_tree_cpu_io_mixed` 0.90, `async_tree_io` 1.01, `async_tree` 1.15, `asyncio_websockets` 1.38, `asyncio_tcp` 1.72, `async_generators` 1.82 |
| Python applications and libraries | 25 | 1.44 | 0 | `networkx` 1.25, `html5lib` 1.25, `tomli_loads` 1.29, `django_template` 1.35, `docutils` 1.43, `sympy` 1.59, `genshi` 1.61 |
| Work in CPython's C modules, which orochi has as Go translations (`_pickle`, `_json`, `_sre`, `_decimal`, `_sqlite3`, `binascii`, `_elementtree`), and the collector (`gc_traversal`) | 15 | 1.80 | 0 | `base64` 1.18, `json_dumps` 1.32, `xml_etree` 1.44, `regex_dna` 1.45, `json_loads` 1.74, `pickle` 1.84, `regex_v8` 2.00, `telco` 2.17, `sqlite_synth` 2.94 |
| Different code on the two sides: extension modules that only CPython loads (`coverage`, `sqlalchemy_declarative`, `sphinx`, `yaml`, `mako`, `tornado_http`), `asyncio_tcp_ssl`, whose TLS is OpenSSL's in CPython and Go's `crypto/tls` in orochi | 7 | 1.98 | 0 | `yaml` 1.14, `mako` 1.35, `tornado_http` 1.71, `asyncio_tcp_ssl` 1.81, `coverage` 7.86 |

Of the 99 benchmarks selected, 92 ran on both implementations. The geometric
mean of the 92 is 1.35, of the 85 that run the same code on both (all but the
last group) 1.31, and of the 68 that run Python code (the first three groups)
1.23. Of the 7 that failed, two need a C extension (`dask` psutil, `fastapi`
pydantic_core), one `_ctypes` (`xdsl`), one a dependency that could not be
installed (`crypto_pyaes`), and `gc_collect` relies on CPython's collection of
cycles with finalizers; two failed on CPython too.

Every benchmark by group:

- Small Python programs: `pidigits` 0.42, `spectral_norm` 0.56, `nbody` 0.67, `richards` 0.77, `richards_super` 0.79, `unpack_sequence` 0.89, `float` 0.96, `chaos` 0.99, `go` 1.04, `raytrace` 1.07, `pyflate` 1.08, `fannkuch` 1.13, `hexiom` 1.18, `nqueens` 1.27, `bpe_tokeniser` 1.29, `deltablue` 1.33, `mdp` 1.35, `meteor_contest` 1.40, `coroutines` 1.44, `generators` 1.51, `unpickle_pure_python` 1.53, `comprehensions` 1.54, `pickle_pure_python` 1.62, `scimark` 1.74
- asyncio: `async_tree_cpu_io_mixed_tg` 0.89, `async_tree_cpu_io_mixed` 0.90, `async_tree_io_tg` 0.95, `async_tree_eager_cpu_io_mixed_tg` 0.97, `async_tree_eager_io_tg` 0.97, `async_tree_eager_io` 0.98, `async_tree_io` 1.01, `async_tree_memoization_tg` 1.04, `async_tree_eager_cpu_io_mixed` 1.04, `async_tree_memoization` 1.04, `async_tree_eager_memoization_tg` 1.13, `async_tree` 1.15, `async_tree_tg` 1.16, `async_tree_eager_tg` 1.24, `async_tree_eager_memoization` 1.32, `asyncio_websockets` 1.38, `asyncio_tcp` 1.72, `async_generators` 1.82, `async_tree_eager` 1.86
- Python applications and libraries: `concurrent_imap` 1.08, `networkx_k_core` 1.13, `networkx` 1.25, `html5lib` 1.25, `sqlglot_v2_parse` 1.25, `sqlglot_v2_transpile` 1.25, `argparse_subparsers` 1.29, `tomli_loads` 1.29, `pathlib` 1.29, `pprint` 1.34, `django_template` 1.35, `networkx_connected_components` 1.40, `sqlglot_v2_optimize` 1.41, `docutils` 1.43, `argparse` 1.44, `sqlglot_v2` 1.46, `chameleon` 1.53, `2to3` 1.56, `regex_compile` 1.58, `sympy` 1.59, `genshi` 1.61, `dulwich_log` 1.73, `logging` 1.89, `deepcopy` 1.90, `typing_runtime_protocols` 2.01
- Work in CPython's C modules and the collector: `base64` 1.18, `json_dumps` 1.32, `xml_etree` 1.44, `regex_dna` 1.45, `gc_traversal` 1.46, `json_loads` 1.74, `regex_effbot` 1.83, `pickle` 1.84, `unpickle` 1.93, `regex_v8` 2.00, `unpickle_list` 2.06, `pickle_list` 2.15, `telco` 2.17, `pickle_dict` 2.27, `sqlite_synth` 2.94
- Start-up: `python_startup` 0.95, `python_startup_no_site` 1.17
- Different code on the two sides: `yaml` 1.14, `mako` 1.35, `sphinx` 1.44, `tornado_http` 1.71, `asyncio_tcp_ssl` 1.81, `sqlalchemy_declarative` 2.22, `coverage` 7.86

## Start-up and memory

`orochi -I -S -c pass` takes about 13 ms, against 12 ms for CPython (medians
of 60 interleaved runs, 2026-12-17). An empty orochi process (`-c pass`)
peaks at about 35 MB of resident memory, against 15 MB for CPython (medians of
10 runs, the same day).

The `orochi` command sets `GOGC=500` when the environment does not set
`GOGC`, so the heap can grow to about six times the live data. Programs that
allocate much run faster for it, at the cost of memory.

## Interpreters in parallel

[`scripts/interpscale`](../scripts/interpscale/main.go) measures how the work
grows with the number of interpreters that run at once in one process. It makes
N interpreters with `orochi.New` and the embedded standard library, and each
evaluates the same function, a loop of integer arithmetic (`f(6000000)`), on
its own goroutine; a round ends when every interpreter has returned. The
README's chart of interpreters in parallel draws the two tables below.
`go run ./scripts/interpscale -reps 8` runs each count in eight processes of
five rounds, of which the first is a warm-up, the counts in alternating order.
Throughput is the number of calls per second relative to one interpreter, from
the median round time (32 rounds of each count, 2026-12-17):

| interpreters | median round (ms) | throughput |
|---:|---:|---:|
| 1 | 65.3 | 1.00 |
| 2 | 68.3 | 1.91 |
| 4 | 72.1 | 3.62 |
| 8 | 74.7 | 7.00 |

Each interpreter has its own GIL, so the Python code of different interpreters
runs in parallel; they share the Go heap and its collector. With `-procs`, a
count of N runs N processes of one interpreter each instead, which share
nothing: their throughput is 1.99, 3.74 and 7.30 for 2, 4 and 8 processes
(rounds of 66.0, 66.4, 70.6 and 72.3 ms). So sharing a process costs eight
interpreters 3% of the time of a round, and the rest of what they lose against
eight times the work of one, separate processes lose too. Across five runs,
the throughput of four interpreters varied from 3.46 to 3.71.

## Running them

    tools/fetch-cpython.sh
    go generate ./stdlib
    go build -o .cache/bin/orochi ./cmd/orochi
    go run ./scripts/benchrunner -n 9 -out bench.md
    go run ./scripts/interpscale -reps 8
    go run ./scripts/interpscale -reps 8 -procs

`go generate ./stdlib` writes the compiled bytecode of the standard library,
which a release embeds; without it, the command compiles the modules that it
imports, which slows start-up. `benchrunner` takes `-orochi` and `-python` for
the two executables. For pyperformance, fetch the suite and its dependencies
with `tools/fetch-pyperformance.sh` and `tools/fetch-pyperformance-deps.sh`,
then run `python3 -I scripts/pyperfrun/runner.py` with CPython 3.14
([its README](../scripts/pyperfrun/README.md) has the options).
`python3 -I scripts/benchcharts/charts.py docs/images REPORT TABLE...` draws
the README's charts from the runner's `report.md` and benchrunner's tables.
With `--parallel SCALE PROCS` before `docs/images`, naming the tables that
`interpscale` and `interpscale -procs` print, saved to files, it also draws the
chart of interpreters in parallel.
