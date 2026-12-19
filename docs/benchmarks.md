# Benchmarks

The method, the environment and every result behind the figures in the
README's [Performance](https://github.com/i2y/orochi#performance) section. Every figure is
orochi's time divided by CPython 3.14.6's time on the same machine: lower is
faster, and below 1 orochi is faster than CPython. Means are geometric.

## Environment

| | |
|---|---|
| Machine | Apple M4 Max (10 performance and 4 efficiency cores), 36 GB of memory, macOS 27.0.1 |
| orochi | Commit 6605227 (v0.8.0), built as a release is (docs/go-api.md, "Making a release"): `go generate ./stdlib` for the standard library's compiled bytecode, then `go build ./cmd/orochi` (Go 1.27.0, with the PGO profile `cmd/orochi/default.pgo`, no build flags) |
| CPython | 3.14.6 from Homebrew, built by Clang 21 with PGO and LTO (`--enable-optimizations --with-lto`), without the experimental JIT |
| Environment variables | Both interpreters run with an empty environment, except that `bench/` gives orochi `PYTHONPATH` (the standard library's sources) and pyperformance gives both `PATH` and `HOME`. So orochi uses its default `GOGC=500`. `scripts/interpscale` is a Go program of its own and runs with Go's default `GOGC=100` |

## bench/

The 21 programs of [`bench/`](https://github.com/i2y/orochi/tree/main/bench) are small and CPU-bound, the kind of
program the interpreter loop was tuned on. Each times its own work with
`time.perf_counter()` and prints the milliseconds, so start-up is not counted.
`go run ./scripts/benchrunner -n 9` runs every program nine times on each
interpreter, alternating, and keeps the best time of each. The table gives
the means of two such runs on 2026-12-19, which differ by at most 5% on any
program. Geometric mean:
0.60. On 2026-12-16, under `GOGC=100` instead of the
command's default `GOGC=500`, it was 0.63 against 0.62.

![Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.33 for 10_global_builtin to 1.07 for 18_fannkuch; geometric mean 0.60. The table below has every value.](images/bench-light.svg#only-light)
![Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.33 for 10_global_builtin to 1.07 for 18_fannkuch; geometric mean 0.60. The table below has every value.](images/bench-dark.svg#only-dark)

| program | what it does | orochi ms | CPython ms | orochi/CPython |
|---|---|---:|---:|---:|
| `01_loop_arithmetic` | a while loop of int arithmetic | 81.6 | 221.2 | 0.37 |
| `02_function_calls` | calls of a small function | 29.4 | 69.0 | 0.43 |
| `03_fib` | recursive calls (fib) | 27.5 | 34.6 | 0.79 |
| `04_object_attr` | instance creation and an attribute load | 77.3 | 111.2 | 0.70 |
| `05_dict_update` | dict stores and loads | 29.0 | 59.0 | 0.49 |
| `06_instance_method` | instance creation and a method call | 43.8 | 54.9 | 0.80 |
| `07_dict_iter` | iteration over keys, values and items of a dict | 14.8 | 41.5 | 0.36 |
| `08_str_ops` | str methods, join and count | 14.3 | 14.8 | 0.97 |
| `09_method_calls` | method calls on one instance | 36.1 | 76.3 | 0.47 |
| `10_global_builtin` | global and builtin loads (`len`) | 27.1 | 82.1 | 0.33 |
| `11_list_ops` | list append, indexing and iteration | 33.7 | 95.6 | 0.35 |
| `12_closures` | closures | 47.2 | 88.8 | 0.53 |
| `13_generators` | generators | 17.7 | 40.2 | 0.44 |
| `14_try_except` | raising and catching exceptions | 37.6 | 36.9 | 1.02 |
| `15_str_concat_format` | str concatenation, `%`, `format` and f-strings | 29.6 | 38.8 | 0.76 |
| `16_nbody` | n-body simulation (floats) | 27.9 | 45.9 | 0.61 |
| `17_spectral_norm` | spectral norm (int and float arithmetic) | 43.8 | 80.5 | 0.54 |
| `18_fannkuch` | fannkuch (list slices and swaps) | 188.1 | 175.6 | 1.07 |
| `19_float` | float math in objects | 20.2 | 25.8 | 0.78 |
| `20_chaos` | chaos game (objects and floats) | 17.2 | 27.2 | 0.63 |
| `21_richards` | richards (classes and method calls) | 157.9 | 170.0 | 0.93 |

## pyperformance

[pyperformance](https://github.com/python/pyperformance) 1.14.0, run with
[`scripts/pyperfrun`](https://github.com/i2y/orochi/blob/main/scripts/pyperfrun/README.md) on 2026-12-19. It runs
each benchmark in process through a stand-in for pyperf, so that both
implementations do the same work: the loop count doubles until a timed call
takes 0.2 s, then one warm-up and five timed values, of which it takes the
median. Each benchmark runs three times per implementation, alternating, one
process at a time, and its time is the median of the three. The machine was
otherwise idle.

![Dot plot of orochi's time divided by CPython's for 92 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 1.07, asyncio 1.15, Python applications and libraries 1.42, work in C modules 1.40, start-up 1.07, different code on the two sides 1.93. The tables below list every value.](images/pyperformance-light.svg#only-light)
![Dot plot of orochi's time divided by CPython's for 92 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 1.07, asyncio 1.15, Python applications and libraries 1.42, work in C modules 1.40, start-up 1.07, different code on the two sides 1.93. The tables below list every value.](images/pyperformance-dark.svg#only-dark)

The groups are by where a program spends its time:

| group | rows | geometric mean | faster than CPython | examples (orochi/CPython) |
|---|---:|---:|---:|---|
| Small Python programs | 24 | 1.07 | 7 | `pidigits` 0.40, `spectral_norm` 0.56, `nbody` 0.59, `richards` 0.78, `float` 0.81, `go` 1.00, `chaos` 1.01, `raytrace` 1.09, `generators` 1.46 |
| asyncio | 19 | 1.15 | 5 | `async_tree_cpu_io_mixed` 0.89, `async_tree_io` 1.01, `async_tree` 1.16, `asyncio_websockets` 1.38, `asyncio_tcp` 1.64, `async_generators` 1.85 |
| Python applications and libraries | 25 | 1.42 | 0 | `tomli_loads` 1.15, `html5lib` 1.18, `networkx` 1.34, `docutils` 1.34, `django_template` 1.37, `sympy` 1.63, `genshi` 1.63 |
| Work in CPython's C modules, which orochi has as Go translations (`_pickle`, `_json`, `_sre`, `_decimal`, `_sqlite3`, `binascii`, `_elementtree`), and the collector (`gc_traversal`) | 15 | 1.40 | 0 | `regex_dna` 1.06, `json_dumps` 1.13, `json_loads` 1.15, `base64` 1.20, `pickle` 1.35, `regex_v8` 1.43, `xml_etree` 1.43, `telco` 1.68, `sqlite_synth` 2.65 |
| Different code on the two sides: extension modules that only CPython loads (`coverage`, `sqlalchemy_declarative`, `sphinx`, `yaml`, `mako`, `tornado_http`), `asyncio_tcp_ssl`, whose TLS is OpenSSL's in CPython and Go's `crypto/tls` in orochi | 7 | 1.93 | 0 | `yaml` 1.12, `mako` 1.38, `tornado_http` 1.58, `asyncio_tcp_ssl` 1.72, `coverage` 7.77 |

Of the 99 benchmarks selected, 92 ran on both implementations. The geometric
mean of the 92 is 1.28, of the 85 that run the same code on both (all but the
last group) 1.24, and of the 68 that run Python code (the first three groups)
1.21. Of the 7 that failed, two need a C extension (`dask` psutil, `fastapi`
pydantic_core), one `_ctypes` (`xdsl`), one a dependency that could not be
installed (`crypto_pyaes`), and `gc_collect` relies on CPython's collection of
cycles with finalizers; two failed on CPython too.

Every benchmark by group:

- Small Python programs: `pidigits` 0.40, `spectral_norm` 0.56, `nbody` 0.59, `richards` 0.78, `richards_super` 0.80, `float` 0.81, `unpack_sequence` 0.84, `go` 1.00, `chaos` 1.01, `fannkuch` 1.07, `pyflate` 1.08, `raytrace` 1.09, `hexiom` 1.18, `bpe_tokeniser` 1.26, `nqueens` 1.29, `deltablue` 1.32, `mdp` 1.39, `coroutines` 1.42, `meteor_contest` 1.43, `generators` 1.46, `comprehensions` 1.54, `unpickle_pure_python` 1.54, `pickle_pure_python` 1.55, `scimark` 1.73
- asyncio: `async_tree_cpu_io_mixed` 0.89, `async_tree_cpu_io_mixed_tg` 0.89, `async_tree_io_tg` 0.95, `async_tree_eager_io_tg` 0.96, `async_tree_eager_cpu_io_mixed_tg` 0.96, `async_tree_io` 1.01, `async_tree_eager_io` 1.01, `async_tree_memoization_tg` 1.04, `async_tree_eager_cpu_io_mixed` 1.05, `async_tree_memoization` 1.06, `async_tree_eager_memoization_tg` 1.10, `async_tree_tg` 1.14, `async_tree` 1.16, `async_tree_eager_tg` 1.20, `async_tree_eager_memoization` 1.35, `asyncio_websockets` 1.38, `asyncio_tcp` 1.64, `async_generators` 1.85, `async_tree_eager` 1.91
- Python applications and libraries: `concurrent_imap` 1.09, `tomli_loads` 1.15, `networkx_k_core` 1.16, `html5lib` 1.18, `sqlglot_v2_parse` 1.24, `sqlglot_v2_transpile` 1.25, `argparse_subparsers` 1.30, `pathlib` 1.31, `pprint` 1.32, `networkx` 1.34, `docutils` 1.34, `networkx_connected_components` 1.36, `django_template` 1.37, `chameleon` 1.44, `sqlglot_v2` 1.45, `sqlglot_v2_optimize` 1.45, `argparse` 1.46, `2to3` 1.55, `regex_compile` 1.57, `genshi` 1.63, `sympy` 1.63, `dulwich_log` 1.78, `deepcopy` 1.80, `typing_runtime_protocols` 1.89, `logging` 1.91
- Work in CPython's C modules and the collector: `regex_dna` 1.06, `json_dumps` 1.13, `json_loads` 1.15, `base64` 1.20, `pickle_list` 1.20, `pickle_dict` 1.29, `regex_effbot` 1.31, `pickle` 1.35, `regex_v8` 1.43, `xml_etree` 1.43, `unpickle_list` 1.44, `gc_traversal` 1.55, `unpickle` 1.63, `telco` 1.68, `sqlite_synth` 2.65
- Start-up: `python_startup` 0.96, `python_startup_no_site` 1.18
- Different code on the two sides: `yaml` 1.12, `sphinx` 1.35, `mako` 1.38, `tornado_http` 1.58, `asyncio_tcp_ssl` 1.72, `sqlalchemy_declarative` 2.21, `coverage` 7.77

## Start-up and memory

`orochi -I -S -c pass` takes about 13 ms, against 12 ms for CPython (medians
of 60 interleaved runs, 2026-12-17). An empty orochi process (`-c pass`)
peaks at about 35 MB of resident memory, against 15 MB for CPython (medians of
10 runs, the same day).

The `orochi` command sets `GOGC=500` when the environment does not set
`GOGC`, so the heap can grow to about six times the live data. Programs that
allocate much run faster for it, at the cost of memory.

## Interpreters in parallel

![Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.91 with two, 3.62 with four, 7.00 with eight. Separate processes, one interpreter each: 1.99, 3.74 and 7.30. A dashed line marks linear scaling.](images/parallel-light.svg#only-light)
![Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.91 with two, 3.62 with four, 7.00 with eight. Separate processes, one interpreter each: 1.99, 3.74 and 7.30. A dashed line marks linear scaling.](images/parallel-dark.svg#only-dark)

[`scripts/interpscale`](https://github.com/i2y/orochi/blob/main/scripts/interpscale/main.go) measures how the work
grows with the number of interpreters that run at once in one process. It makes
N interpreters with `orochi.New` and the embedded standard library, and each
evaluates the same function, a loop of integer arithmetic (`f(6000000)`), on
its own goroutine; a round ends when every interpreter has returned. The
chart above draws the two tables below.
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

## Compiled functions

The six programs of [`bench/compiled/`](https://github.com/i2y/orochi/tree/main/bench/compiled) are numeric functions with annotated parameters, which [`orochi-compile`](guide/compile.md) compiles whole. Like those of `bench/`, each times its own work and prints the milliseconds. `01_fib` and `02_loop_arithmetic` do the work of `bench/03_fib` and `bench/01_loop_arithmetic`, in annotated functions. `go run ./scripts/benchrunner -dir bench/compiled -compiled DIR -n 9` runs each program nine times on orochi, on CPython and as the binary of it in `DIR`, alternating, and keeps the best time of each.

![Dot plot of the six bench/compiled programs on a log scale: the time of orochi's interpreter and of the binary that orochi-compile built, each divided by CPython's. Compiled, from 0.023 for 02_loop_arithmetic to 0.551 for 01_fib; in the interpreter, from 0.46 to 0.79. The table below has every value.](images/compiled-light.svg#only-light)
![Dot plot of the six bench/compiled programs on a log scale: the time of orochi's interpreter and of the binary that orochi-compile built, each divided by CPython's. Compiled, from 0.023 for 02_loop_arithmetic to 0.551 for 01_fib; in the interpreter, from 0.46 to 0.79. The table below has every value.](images/compiled-dark.svg#only-dark)

| program | what it does | orochi ms | compiled ms | CPython ms | compiled/orochi | compiled/CPython |
|---|---|---:|---:|---:|---:|---:|
| `01_fib` | recursive calls (fib) | 27.5 | 19.07 | 34.6 | 0.693 | 0.551 |
| `02_loop_arithmetic` | a while loop of int arithmetic | 55.9 | 2.35 | 103.1 | 0.042 | 0.023 |
| `03_leibniz` | a for loop of float division (the Leibniz series) | 45.9 | 3.37 | 100.5 | 0.073 | 0.034 |
| `04_mandelbrot` | loops of float arithmetic, with a call for each point | 61.8 | 5.02 | 89.2 | 0.081 | 0.056 |
| `05_integrate` | Simpson's rule, with a call of `math.sin` for each step | 40.6 | 14.97 | 56.5 | 0.369 | 0.265 |
| `06_collatz` | loops of int arithmetic, with a call for each number | 219.3 | 20.04 | 392.3 | 0.091 | 0.051 |

Each time is the median of three runs of the runner on 2026-12-19, with Go 1.27.0. The three agree within 4%, except `02_loop_arithmetic` on orochi, which took 49 to 58 ms. The compiled code runs the loops of arithmetic 11 to 24 times as fast as the interpreter. It gains less where the work is calls: 1.4 times in `01_fib` and 2.7 times in `05_integrate`.

## Running them

    tools/fetch-cpython.sh
    go generate ./stdlib
    go build -o .cache/bin/orochi ./cmd/orochi
    go run ./scripts/benchrunner -n 9 -out bench.md
    go run ./scripts/interpscale -reps 8
    go run ./scripts/interpscale -reps 8 -procs
    go build -o .cache/bin/orochi-compile ./cmd/orochi-compile
    for f in bench/compiled/*.py; do .cache/bin/orochi-compile -orochi . -o .cache/compiled/$(basename $f .py) $f; done
    go run ./scripts/benchrunner -dir bench/compiled -compiled .cache/compiled -n 9

`go generate ./stdlib` writes the compiled bytecode of the standard library,
which a release embeds; without it, the command compiles the modules that it
imports, which slows start-up. `benchrunner` takes `-orochi` and `-python` for
the two executables. For pyperformance, fetch the suite and its dependencies
with `tools/fetch-pyperformance.sh` and `tools/fetch-pyperformance-deps.sh`,
then run `python3 -I scripts/pyperfrun/runner.py` with CPython 3.14
([its README](https://github.com/i2y/orochi/blob/main/scripts/pyperfrun/README.md) has the options).
`python3 -I scripts/benchcharts/charts.py docs/images REPORT TABLE...` draws
the README's charts from the runner's `report.md` and benchrunner's tables.
With `--parallel SCALE PROCS` before `docs/images`, naming the tables that
`interpscale` and `interpscale -procs` print, saved to files, it also draws the
chart of interpreters in parallel. With `--compiled TABLE...` at the end, naming
the tables that `benchrunner -compiled` writes with `-out`, it draws the chart
of compiled functions. With either, `docs/images` alone draws only those charts.
