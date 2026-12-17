# Benchmarks

The method, the environment and every result behind the figures in the
README's [Performance](../README.md#performance) section. Every figure is
orochi's time divided by CPython 3.14.6's time on the same machine: lower is
faster, and below 1 orochi is faster than CPython. Means are geometric.

## Environment

| | |
|---|---|
| Machine | Apple M4 Max (10 performance and 4 efficiency cores), 36 GB of memory, macOS 27.0.1 |
| orochi | Commit 924fb29, built as a release is (docs/go-api.md, "Making a release"): `go generate ./stdlib` for the standard library's compiled bytecode, then `go build ./cmd/orochi` (Go 1.27.0, no PGO profile, no build flags) |
| CPython | 3.14.6 from Homebrew, built by Clang 21 with PGO and LTO (`--enable-optimizations --with-lto`), without the experimental JIT |
| Environment variables | Both interpreters run with an empty environment, except that `bench/` gives orochi `PYTHONPATH` (the standard library's sources) and pyperformance gives both `PATH` and `HOME`. So orochi uses its default `GOGC=500`. `scripts/interpscale` is a Go program of its own and runs with Go's default `GOGC=100` |

## bench/

The 21 programs of [`bench/`](../bench) are small and CPU-bound, the kind of
program the interpreter loop was tuned on. Each times its own work with
`time.perf_counter()` and prints the milliseconds, so start-up is not counted.
`go run ./scripts/benchrunner -n 5` runs every program five times on each
interpreter, alternating, and keeps the best time of each. The table gives
the means of two such runs on 2026-12-17, which differ by at most 4% on any
program. Geometric mean: 0.62. On 2026-12-16, under `GOGC=100` instead of the
command's default `GOGC=500`, it was 0.63 against 0.62.

| program | what it does | orochi ms | CPython ms | orochi/CPython |
|---|---|---:|---:|---:|
| `01_loop_arithmetic` | a while loop of int arithmetic | 81.3 | 218.5 | 0.37 |
| `02_function_calls` | calls of a small function | 29.1 | 69.7 | 0.42 |
| `03_fib` | recursive calls (fib) | 26.9 | 34.6 | 0.78 |
| `04_object_attr` | instance creation and an attribute load | 77.7 | 110.3 | 0.70 |
| `05_dict_update` | dict stores and loads | 28.9 | 57.7 | 0.50 |
| `06_instance_method` | instance creation and a method call | 44.4 | 54.6 | 0.81 |
| `07_dict_iter` | iteration over keys, values and items of a dict | 14.6 | 41.7 | 0.35 |
| `08_str_ops` | str methods, join and count | 14.4 | 14.8 | 0.97 |
| `09_method_calls` | method calls on one instance | 35.8 | 75.0 | 0.48 |
| `10_global_builtin` | global and builtin loads (`len`) | 27.0 | 80.7 | 0.33 |
| `11_list_ops` | list append, indexing and iteration | 33.0 | 95.2 | 0.35 |
| `12_closures` | closures | 47.1 | 86.5 | 0.54 |
| `13_generators` | generators | 17.4 | 40.4 | 0.43 |
| `14_try_except` | raising and catching exceptions | 39.6 | 36.9 | 1.07 |
| `15_str_concat_format` | str concatenation, `%`, `format` and f-strings | 30.6 | 39.1 | 0.78 |
| `16_nbody` | n-body simulation (floats) | 32.3 | 45.4 | 0.71 |
| `17_spectral_norm` | spectral norm (int and float arithmetic) | 42.5 | 78.9 | 0.54 |
| `18_fannkuch` | fannkuch (list slices and swaps) | 186.5 | 176.5 | 1.06 |
| `19_float` | float math in objects | 24.7 | 25.7 | 0.96 |
| `20_chaos` | chaos game (objects and floats) | 26.1 | 27.3 | 0.96 |
| `21_richards` | richards (classes and method calls) | 154.0 | 168.6 | 0.91 |

## pyperformance

[pyperformance](https://github.com/python/pyperformance) 1.14.0, run with
[`scripts/pyperfrun`](../scripts/pyperfrun/README.md) on 2026-12-17. It runs
each benchmark in process through a stand-in for pyperf, so that both
implementations do the same work: the loop count doubles until a timed call
takes 0.2 s, then one warm-up and five timed values, of which it takes the
median. Each benchmark runs three times per implementation, alternating, one
process at a time, and its time is the median of the three. The machine was
otherwise idle. The two start-up rows (`python_startup`, `python_startup_no_site`)
were run again later the same day, after changes that shortened the start-up.
`xml_etree` was run again on its own after `_elementtree` became a Go
translation (three runs per implementation: 1.48, where it was 3.52); the
geometric means of the groups and of the totals that it affects were recomputed
from the rounded ratios, not measured again.

The groups are by where a program spends its time:

| group | rows | geometric mean | faster than CPython | examples (orochi/CPython) |
|---|---:|---:|---:|---|
| Small Python programs | 24 | 1.10 | 7 | `pidigits` 0.39, `spectral_norm` 0.55, `nbody` 0.67, `richards` 0.78, `float` 0.96, `chaos` 1.02, `go` 1.06, `raytrace` 1.11, `generators` 1.41 |
| asyncio | 19 | 1.17 | 4 | `async_tree_cpu_io_mixed` 0.90, `async_tree_io` 1.02, `async_tree` 1.16, `asyncio_websockets` 1.37, `asyncio_tcp` 1.65, `async_generators` 1.86 |
| Python applications and libraries | 25 | 1.48 | 0 | `tomli_loads` 1.24, `html5lib` 1.31, `networkx` 1.36, `django_template` 1.40, `docutils` 1.47, `genshi` 1.68, `sympy` 1.70 |
| Work in CPython's C modules, which orochi has as Go translations (`_pickle`, `_json`, `_sre`, `_decimal`, `_sqlite3`, `binascii`, `_elementtree`), and the collector (`gc_traversal`) | 15 | 1.84 | 0 | `base64` 1.19, `json_dumps` 1.36, `regex_dna` 1.42, `xml_etree` 1.48, `json_loads` 1.80, `pickle` 1.86, `regex_v8` 2.01, `telco` 2.29, `sqlite_synth` 3.19 |
| Different code on the two sides: extension modules that only CPython loads (`coverage`, `sqlalchemy_declarative`, `sphinx`, `yaml`, `mako`, `tornado_http`), `asyncio_tcp_ssl`, whose TLS is OpenSSL's in CPython and Go's `crypto/tls` in orochi | 7 | 1.98 | 0 | `yaml` 1.15, `mako` 1.35, `tornado_http` 1.68, `asyncio_tcp_ssl` 1.78, `coverage` 7.62 |

Of the 99 benchmarks selected, 92 ran on both implementations. The geometric
mean of the 92 is 1.38, of the 85 that run the same code on both (all but the
last group) 1.33, and of the 68 that run Python code (the first three groups)
1.25. Of the 7 that failed, two need a C extension (`dask` psutil, `fastapi`
pydantic_core), one `_ctypes` (`xdsl`), one a dependency that could not be
installed (`crypto_pyaes`), and `gc_collect` relies on CPython's collection of
cycles with finalizers; two failed on CPython too.

Every benchmark by group:

- Small Python programs: `pidigits` 0.39, `spectral_norm` 0.55, `nbody` 0.67, `richards` 0.78, `richards_super` 0.81, `unpack_sequence` 0.91, `float` 0.96, `chaos` 1.02, `fannkuch` 1.04, `go` 1.06, `pyflate` 1.08, `raytrace` 1.11, `hexiom` 1.24, `bpe_tokeniser` 1.28, `nqueens` 1.35, `deltablue` 1.36, `generators` 1.41, `meteor_contest` 1.43, `mdp` 1.44, `coroutines` 1.44, `unpickle_pure_python` 1.53, `comprehensions` 1.57, `pickle_pure_python` 1.61, `scimark` 1.75
- asyncio: `async_tree_cpu_io_mixed` 0.90, `async_tree_cpu_io_mixed_tg` 0.93, `async_tree_io_tg` 0.95, `async_tree_eager_io_tg` 0.98, `async_tree_eager_cpu_io_mixed_tg` 1.00, `async_tree_io` 1.02, `async_tree_memoization_tg` 1.02, `async_tree_eager_io` 1.03, `async_tree_memoization` 1.06, `async_tree_eager_cpu_io_mixed` 1.07, `async_tree_eager_memoization_tg` 1.11, `async_tree_tg` 1.16, `async_tree` 1.16, `async_tree_eager_tg` 1.25, `async_tree_eager_memoization` 1.34, `asyncio_websockets` 1.37, `asyncio_tcp` 1.65, `async_generators` 1.86, `async_tree_eager` 1.96
- Python applications and libraries: `networkx_k_core` 1.17, `tomli_loads` 1.24, `concurrent_imap` 1.25, `sqlglot_v2_parse` 1.26, `sqlglot_v2_transpile` 1.28, `html5lib` 1.31, `argparse_subparsers` 1.31, `pathlib` 1.34, `pprint` 1.35, `networkx` 1.36, `django_template` 1.40, `networkx_connected_components` 1.46, `docutils` 1.47, `sqlglot_v2_optimize` 1.49, `argparse` 1.50, `sqlglot_v2` 1.52, `chameleon` 1.55, `regex_compile` 1.60, `2to3` 1.68, `genshi` 1.68, `sympy` 1.70, `dulwich_log` 1.80, `deepcopy` 1.84, `typing_runtime_protocols` 1.94, `logging` 1.96
- Work in CPython's C modules and the collector: `base64` 1.19, `json_dumps` 1.36, `regex_dna` 1.42, `xml_etree` 1.48, `json_loads` 1.80, `regex_effbot` 1.81, `pickle_list` 1.84, `pickle` 1.86, `gc_traversal` 1.88, `regex_v8` 2.01, `unpickle` 2.04, `unpickle_list` 2.09, `pickle_dict` 2.19, `telco` 2.29, `sqlite_synth` 3.19
- Start-up: `python_startup` 1.03, `python_startup_no_site` 1.28
- Different code on the two sides: `yaml` 1.15, `mako` 1.35, `sphinx` 1.49, `tornado_http` 1.68, `asyncio_tcp_ssl` 1.78, `sqlalchemy_declarative` 2.30, `coverage` 7.62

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
    go run ./scripts/benchrunner -n 5 -out bench.md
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
