# Benchmarks

The method, the environment and every result behind the figures in the
README's [Performance](https://github.com/i2y/orochi#performance) section. Every figure is
orochi's time divided by CPython 3.15.3's time on the same machine: lower is
faster, and below 1 orochi is faster than CPython. Means are geometric.

## Environment

| | |
|---|---|
| Machine | Apple M4 Max (10 performance and 4 efficiency cores), 36 GB of memory, macOS 27.0.1 |
| orochi | v0.13.0, built as a release is (docs/go-api.md, "Making a release"): `go generate ./stdlib` for the standard library's compiled bytecode, then `go build ./cmd/orochi` (Go 1.27.0, with the PGO profile `cmd/orochi/default.pgo`, no build flags) |
| CPython | 3.15.3, built from its source with the options of Homebrew's formula for 3.14: Clang 21, PGO and LTO (`--enable-optimizations --with-lto`), without the experimental JIT |
| Environment variables | Both interpreters run with an empty environment, except that `bench/` gives orochi `PYTHONPATH` (the standard library's sources) and pyperformance gives both `PATH` and `HOME`. So orochi uses its default `GOGC=500`. `scripts/interpscale` is a Go program of its own and runs with Go's default `GOGC=100` |

## bench/

The 21 programs of [`bench/`](https://github.com/i2y/orochi/tree/main/bench) are small and CPU-bound, the kind of
program the interpreter loop was tuned on. Each times its own work with
`time.perf_counter()` and prints the milliseconds, so start-up is not counted.
`go run ./scripts/benchrunner -n 9` runs every program nine times on each
interpreter, alternating, and keeps the best time of each. The table gives
the means of two such runs on 2026-12-23, which differ by at most 7% on any
program. Geometric mean: 0.58.

It was 0.68 for v0.12.0. Since then orochi takes 15% less time on these
programs.

![Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.35 for 07_dict_iter to 1.06 for 14_try_except; geometric mean 0.58. The table below has every value.](images/bench-light.svg#only-light)
![Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.35 for 07_dict_iter to 1.06 for 14_try_except; geometric mean 0.58. The table below has every value.](images/bench-dark.svg#only-dark)

| program | what it does | orochi ms | CPython ms | orochi/CPython |
|---|---|---:|---:|---:|
| `01_loop_arithmetic` | a while loop of int arithmetic | 72.8 | 195.2 | 0.37 |
| `02_function_calls` | calls of a small function | 25.0 | 57.3 | 0.44 |
| `03_fib` | recursive calls (fib) | 19.7 | 24.4 | 0.81 |
| `04_object_attr` | instance creation and an attribute load | 61.2 | 98.0 | 0.62 |
| `05_dict_update` | dict stores and loads | 27.7 | 45.8 | 0.60 |
| `06_instance_method` | instance creation and a method call | 34.3 | 48.5 | 0.71 |
| `07_dict_iter` | iteration over keys, values and items of a dict | 13.5 | 38.5 | 0.35 |
| `08_str_ops` | str methods, join and count | 12.5 | 13.2 | 0.95 |
| `09_method_calls` | method calls on one instance | 29.0 | 63.5 | 0.46 |
| `10_global_builtin` | global and builtin loads (`len`) | 24.8 | 65.5 | 0.38 |
| `11_list_ops` | list append, indexing and iteration | 31.4 | 87.6 | 0.36 |
| `12_closures` | closures | 34.8 | 75.5 | 0.46 |
| `13_generators` | generators | 17.5 | 39.2 | 0.45 |
| `14_try_except` | raising and catching exceptions | 35.7 | 33.7 | 1.06 |
| `15_str_concat_format` | str concatenation, `%`, `format` and f-strings | 26.3 | 34.7 | 0.76 |
| `16_nbody` | n-body simulation (floats) | 29.1 | 40.3 | 0.72 |
| `17_spectral_norm` | spectral norm (int and float arithmetic) | 34.8 | 67.6 | 0.52 |
| `18_fannkuch` | fannkuch (list slices and swaps) | 181.8 | 174.3 | 1.04 |
| `19_float` | float math in objects | 15.0 | 24.1 | 0.63 |
| `20_chaos` | chaos game (objects and floats) | 15.6 | 25.9 | 0.60 |
| `21_richards` | richards (classes and method calls) | 96.5 | 139.9 | 0.69 |

## pyperformance

[pyperformance](https://github.com/python/pyperformance) 1.14.0, run with
[`scripts/pyperfrun`](https://github.com/i2y/orochi/blob/main/scripts/pyperfrun/README.md) on 2026-12-23. It runs
each benchmark in process through a stand-in for pyperf, so that both
implementations do the same work: the loop count doubles until a timed call
takes 0.2 s, then one warm-up and five timed values, of which it takes the
median. Each benchmark runs three times per implementation, alternating, one
process at a time, and its time is the median of the three. Nothing else ran on
the machine but the background work of macOS.

![Dot plot of orochi's time divided by CPython's for 91 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 0.88, asyncio 1.06, Python applications and libraries 1.29, work in C modules 1.11, start-up 1.55, different code on the two sides 1.59. The tables below list every value.](images/pyperformance-light.svg#only-light)
![Dot plot of orochi's time divided by CPython's for 91 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 0.88, asyncio 1.06, Python applications and libraries 1.29, work in C modules 1.11, start-up 1.55, different code on the two sides 1.59. The tables below list every value.](images/pyperformance-dark.svg#only-dark)

The groups are by where a program spends its time:

| group | rows | geometric mean | faster than CPython | examples (orochi/CPython) |
|---|---:|---:|---:|---|
| Small Python programs | 24 | 0.88 | 14 | `pidigits` 0.41, `spectral_norm` 0.57, `nbody` 0.67, `float` 0.59, `richards` 0.55, `go` 0.85, `chaos` 0.84, `raytrace` 0.92, `generators` 1.24 |
| asyncio | 19 | 1.06 | 6 | `async_tree_cpu_io_mixed` 0.97, `async_tree_io` 1.02, `async_tree` 1.13, `asyncio_websockets` 1.35, `asyncio_tcp` 1.41, `async_generators` 0.65 |
| Python applications and libraries | 29 | 1.29 | 2 | `tomli_loads` 1.15, `html5lib` 0.90, `networkx` 1.22, `django_template` 1.20, `docutils` 1.18, `sympy` 1.30, `logging` 1.27, `coverage` 8.08 |
| Work in CPython's C modules, which orochi has as Go translations (`_pickle`, `_json`, `_sre`, `_decimal`, `_sqlite3`, `binascii`, `_elementtree`), and the collector (`gc_traversal`) | 15 | 1.11 | 5 | `regex_dna` 0.99, `sqlite_synth` 1.32, `xml_etree` 1.11, `json_loads` 1.14, `pickle` 0.81, `regex_v8` 1.22, `json_dumps` 0.95, `telco` 1.28, `base64` 1.69 |
| Start-up | 2 | 1.55 | 0 | `python_startup` 1.50, `python_startup_no_site` 1.61 |
| Different code on the two sides: `tornado_http`, for which only CPython loads an extension module, and `asyncio_tcp_ssl`, whose TLS is OpenSSL's in CPython and Go's `crypto/tls` in orochi | 2 | 1.59 | 0 | `tornado_http` 1.44, `asyncio_tcp_ssl` 1.76 |

Of the 99 benchmarks selected, 91 ran on both implementations. The geometric
mean of the 91 is 1.10, of the 89 that run the same code on both (all but the
last group) 1.09, and of the 72 that run Python code (the first three groups)
1.08. Of the 8 that failed, four failed on both: `genshi` and
`sqlalchemy_imperative` do not work with the versions used here, `hg_startup`
needs pyperformance itself and `fastapi` needs `pydantic_core` for CPython
3.15. Two need a C extension on orochi (`dask` psutil, `xdsl` `_ctypes`), one a
dependency that could not be installed (`crypto_pyaes`), and `gc_collect` relies
on CPython's collection of cycles with finalizers.

The packages were installed for CPython 3.14, so CPython 3.15 cannot load the
extension modules of `coverage`, SQLAlchemy, PyYAML, MarkupSafe (`mako`) and
charset-normalizer (`sphinx`), and runs their Python code, as orochi does. With
extension modules for its version, CPython can be faster on these. `coverage`
measures through `sys.monitoring` on both sides.

For v0.12.0, measured in the same way, the mean of these 91 was 1.32. Since
then orochi's own times have fallen by 17%, most of all for `chameleon`,
`async_generators`, `coroutines`, `pickle`, `deltablue`, `pickle_dict`,
`richards` and `richards_super`, which take 0.47 to 0.67 of the time that they
took in v0.12.0.

Every benchmark by group:

- Small Python programs: `pidigits` 0.41, `unpack_sequence` 0.44, `richards` 0.55, `spectral_norm` 0.57, `richards_super` 0.59, `float` 0.59, `nbody` 0.67, `chaos` 0.84, `go` 0.85, `deltablue` 0.90, `raytrace` 0.92, `scimark` 0.92, `coroutines` 0.93, `hexiom` 0.99, `pyflate` 1.00, `fannkuch` 1.06, `bpe_tokeniser` 1.09, `pickle_pure_python` 1.12, `unpickle_pure_python` 1.20, `generators` 1.24, `mdp` 1.30, `meteor_contest` 1.30, `nqueens` 1.34, `comprehensions` 1.42
- asyncio: `async_generators` 0.65, `async_tree_eager_io_tg` 0.93, `async_tree_eager_cpu_io_mixed_tg` 0.93, `async_tree_cpu_io_mixed_tg` 0.96, `async_tree_cpu_io_mixed` 0.97, `async_tree_eager_memoization_tg` 0.97, `async_tree_io_tg` 1.00, `async_tree_eager_tg` 1.01, `async_tree_memoization_tg` 1.01, `async_tree_io` 1.02, `async_tree_eager_io` 1.02, `async_tree_memoization` 1.04, `async_tree_eager_cpu_io_mixed` 1.04, `async_tree_tg` 1.12, `async_tree` 1.13, `async_tree_eager_memoization` 1.25, `asyncio_websockets` 1.35, `asyncio_tcp` 1.41, `async_tree_eager` 1.79
- Python applications and libraries: `chameleon` 0.77, `html5lib` 0.90, `networkx_k_core` 1.00, `sqlglot_v2_parse` 1.05, `sqlglot_v2_transpile` 1.06, `concurrent_imap` 1.07, `yaml` 1.12, `tomli_loads` 1.15, `sphinx` 1.17, `docutils` 1.18, `django_template` 1.20, `sqlglot_v2_optimize` 1.22, `argparse_subparsers` 1.22, `networkx` 1.22, `sqlglot_v2` 1.22, `networkx_connected_components` 1.23, `pathlib` 1.24, `argparse` 1.25, `pprint` 1.26, `logging` 1.27, `sympy` 1.30, `deepcopy` 1.30, `mako` 1.33, `regex_compile` 1.37, `2to3` 1.39, `dulwich_log` 1.41, `typing_runtime_protocols` 1.44, `sqlalchemy_declarative` 2.06, `coverage` 8.08
- Work in CPython's C modules and the collector: `pickle` 0.81, `pickle_dict` 0.81, `pickle_list` 0.87, `json_dumps` 0.95, `regex_dna` 0.99, `regex_effbot` 1.02, `unpickle_list` 1.03, `xml_etree` 1.11, `json_loads` 1.14, `regex_v8` 1.22, `telco` 1.28, `sqlite_synth` 1.32, `unpickle` 1.35, `gc_traversal` 1.51, `base64` 1.69
- Start-up: `python_startup` 1.50, `python_startup_no_site` 1.61
- Different code on the two sides: `tornado_http` 1.44, `asyncio_tcp_ssl` 1.76

## Start-up and memory

`orochi -I -S -c pass` takes 11.5 ms, against 8.5 ms for CPython (medians
of 60 interleaved runs, 2026-12-23). An empty orochi process (`-c pass`)
peaks at about 33 MB of resident memory, against 14 MB for CPython (medians of
10 runs, the same day).

The `orochi` command sets `GOGC=500` when the environment does not set
`GOGC`, so the heap can grow to about six times the live data. Programs that
allocate much run faster for it, at the cost of memory. The large tables of the
zstd and LZMA compressors are left out of that count: they add their own size.

## Interpreters in parallel

![Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.89 with two, 3.65 with four, 7.21 with eight. Separate processes, one interpreter each: 1.94, 3.78 and 7.40. A dashed line marks linear scaling.](images/parallel-light.svg#only-light)
![Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.89 with two, 3.65 with four, 7.21 with eight. Separate processes, one interpreter each: 1.94, 3.78 and 7.40. A dashed line marks linear scaling.](images/parallel-dark.svg#only-dark)

[`scripts/interpscale`](https://github.com/i2y/orochi/blob/main/scripts/interpscale/main.go) measures how the work
grows with the number of interpreters that run at once in one process. It makes
N interpreters with `orochi.New` and the embedded standard library, and each
evaluates the same function, a loop of integer arithmetic (`f(6000000)`), on
its own goroutine; a round ends when every interpreter has returned. The
chart above draws the two tables below.
`go run ./scripts/interpscale -reps 8` runs each count in eight processes of
five rounds, of which the first is a warm-up, the counts in alternating order.
Throughput is the number of calls per second relative to one interpreter, from
the median round time (32 rounds of each count). It ran ten times on
2026-12-23; the table gives the median of the ten median round times of each
count, and the throughput from them:

| interpreters | median round (ms) | throughput |
|---:|---:|---:|
| 1 | 63.5 | 1.00 |
| 2 | 67.3 | 1.89 |
| 4 | 69.7 | 3.65 |
| 8 | 70.5 | 7.21 |

Each interpreter has its own GIL, so the Python code of different interpreters
runs in parallel; they share the Go heap and its collector. With `-procs`, a
count of N runs N processes of one interpreter each instead, which share
nothing: their throughput is 1.94, 3.78 and 7.40 for 2, 4 and 8 processes
(rounds of 63.9, 65.8, 67.7 and 69.1 ms, taken the same way). So sharing a
process costs eight interpreters 3% of the time of a round, and the rest of
what they lose against eight times the work of one, separate processes lose
too. Across the ten runs, the throughput of four interpreters varied from
3.55 to 3.70, and that of four processes from 3.76 to 3.91.

## Compiled programs

[`orochi-compile`](guide/compile.md) builds an executable of a program and translates its functions and loops to Go. The 27 programs of [`bench/compiled/plain/`](https://github.com/i2y/orochi/tree/main/bench/compiled/plain) are ordinary Python without annotations: loops of arithmetic, recursion, classes, containers, strings, closures, exceptions and generators. Like those of `bench/`, each times its own work and prints the milliseconds, so start-up is not counted. `go run ./scripts/compilebench -n 7 -short` runs each program seven times in the interpreter, compiled and on CPython, and takes the median of each. This measurement is of 2026-12-23, with v0.13.0 on the same machine.

![Dot plot of the 27 programs on a log scale: the time in orochi's interpreter and the time compiled, each divided by CPython's. Compiled, from 0.024 for loop arithmetic to 1.0 for dataclasses; in the interpreter, from 0.35 to 1.2. The table below has every value.](images/compiled-light.svg#only-light)
![Dot plot of the 27 programs on a log scale: the time in orochi's interpreter and the time compiled, each divided by CPython's. Compiled, from 0.024 for loop arithmetic to 1.0 for dataclasses; in the interpreter, from 0.35 to 1.2. The table below has every value.](images/compiled-dark.svg#only-dark)

Compiled, 26 of the 27 are faster than on CPython 3.15.3. They take 0.18 of CPython's time and 0.24 of the interpreter's (geometric means), so they run 5.5 times as fast as on CPython and 4.1 times as fast as in the interpreter. Loops over ints and floats and calls of small functions gain the most: 11 to 40 times CPython's speed. Programs that work with objects, lists, dicts and strings run about 2 to 9 times as fast. Little is gained where the work stays in the interpreter or in the runtime: `generators` runs in the interpreter, because generators do not compile, and `dataclasses` and `wordcount` spend much of their time in sorting and in methods of `str` and `dict`.

Times in milliseconds:

| program | what it does | interpreter | compiled | CPython | CPython / compiled |
|---|---|---:|---:|---:|---:|
| loop arithmetic | sums of ints in a loop | 57.5 | 2.4 | 100.4 | 42 |
| module loops | loops outside of functions | 31.4 | 3.2 | 89.3 | 28 |
| leibniz | a series for pi | 53.4 | 3.2 | 84.4 | 26 |
| collatz | the longest Collatz sequence | 194.7 | 18.9 | 389.5 | 21 |
| mandelbrot | the Mandelbrot set, floats in nested loops | 62.6 | 4.3 | 72.5 | 17 |
| fib | recursive Fibonacci numbers | 21.0 | 1.7 | 25.1 | 15 |
| helpers | small functions called in loops | 42.1 | 6.7 | 83.6 | 12 |
| recursion | tak, Ackermann, Hanoi and other recursive functions | 26.7 | 3.1 | 33.7 | 11 |
| dynamic programming | tables of dynamic programming | 45.8 | 6.2 | 54.0 | 8.7 |
| closures | closures, nonlocal, lambdas, eight queens | 32.8 | 5.2 | 41.6 | 8.0 |
| matmul | matrix multiplication with lists of lists | 53.3 | 10.8 | 78.0 | 7.2 |
| nbody lists | planets as lists | 39.9 | 11.3 | 65.3 | 5.8 |
| integrate | numerical integration by Simpson's rule | 37.5 | 7.6 | 43.3 | 5.7 |
| sieve | prime sieves | 54.9 | 15.2 | 66.9 | 4.4 |
| nbody objects | planets as objects of a class | 41.7 | 14.9 | 61.4 | 4.1 |
| exceptions | exceptions raised and caught in loops | 29.5 | 10.6 | 40.3 | 3.8 |
| heap | a binary heap, heapsort, shortest paths | 44.9 | 19.6 | 69.9 | 3.6 |
| messages | a simulated scheduler: objects that pass messages | 41.3 | 22.6 | 67.3 | 3.0 |
| stack machine | an interpreter of a stack machine | 72.7 | 24.4 | 60.5 | 2.5 |
| graph search | breadth-first searches in a grid | 55.6 | 25.5 | 57.5 | 2.3 |
| tokenizer | a tokenizer, character by character | 54.5 | 24.2 | 54.2 | 2.2 |
| raytracer | a ray tracer: classes, inheritance, floats | 50.6 | 27.3 | 59.6 | 2.2 |
| parser | a recursive descent parser of JSON | 42.1 | 18.3 | 39.9 | 2.2 |
| vectors | a vector class with operators | 67.1 | 33.5 | 67.1 | 2.0 |
| wordcount | word and letter counts of a text | 56.0 | 34.4 | 61.4 | 1.8 |
| generators | chains of generators | 29.2 | 32.1 | 56.2 | 1.8 |
| dataclasses | records as data classes | 56.1 | 48.6 | 47.3 | 1.0 |

The programs also exist [with annotations](https://github.com/i2y/orochi/tree/main/bench/compiled). They run at the same speed, within 8% in both directions, because the compiler finds these types itself.

## Running them

    tools/fetch-cpython.sh
    go generate ./stdlib
    go build -o .cache/bin/orochi ./cmd/orochi
    go run ./scripts/benchrunner -n 9 -out bench.md
    go run ./scripts/interpscale -reps 8
    go run ./scripts/interpscale -reps 8 -procs
    go run ./scripts/compilebench -build
    go run ./scripts/compilebench -n 7 -short -python python3.15

`go generate ./stdlib` writes the compiled bytecode of the standard library,
which a release embeds; without it, the command compiles the modules that it
imports, which slows start-up. `benchrunner` takes `-orochi` and `-python` for
the two executables. For pyperformance, fetch the suite and its dependencies
with `tools/fetch-pyperformance.sh` and `tools/fetch-pyperformance-deps.sh`,
then run `python3 -I scripts/pyperfrun/runner.py` with CPython 3.15
([its README](https://github.com/i2y/orochi/blob/main/scripts/pyperfrun/README.md) has the options).
`python3 -I scripts/benchcharts/charts.py docs/images REPORT TABLE...` draws
the README's charts from the runner's `report.md` and benchrunner's tables.
With `--parallel SCALE PROCS` before `docs/images`, naming the tables that
`interpscale` and `interpscale -procs` print, saved to files, it also draws the
chart of interpreters in parallel. With `--compiled TABLE` at the end, naming the
table that `compilebench -short` prints, it draws the chart of compiled
programs. With either, `docs/images` alone draws only those charts.
