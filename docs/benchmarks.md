# Benchmarks

The method, the environment and every result behind the figures in the
README's [Performance](https://github.com/i2y/orochi#performance) section. Every figure is
orochi's time divided by CPython 3.15.3's time on the same machine: lower is
faster, and below 1 orochi is faster than CPython. Means are geometric.

## Environment

| | |
|---|---|
| Machine | Apple M4 Max (10 performance and 4 efficiency cores), 36 GB of memory, macOS 27.0.1 |
| orochi | v0.12.0, built as a release is (docs/go-api.md, "Making a release"): `go generate ./stdlib` for the standard library's compiled bytecode, then `go build ./cmd/orochi` (Go 1.27.0, with the PGO profile `cmd/orochi/default.pgo`, no build flags) |
| CPython | 3.15.3, built from its source with the options of Homebrew's formula for 3.14: Clang 21, PGO and LTO (`--enable-optimizations --with-lto`), without the experimental JIT |
| Environment variables | Both interpreters run with an empty environment, except that `bench/` gives orochi `PYTHONPATH` (the standard library's sources) and pyperformance gives both `PATH` and `HOME`. So orochi uses its default `GOGC=500`. `scripts/interpscale` is a Go program of its own and runs with Go's default `GOGC=100` |

## bench/

The 21 programs of [`bench/`](https://github.com/i2y/orochi/tree/main/bench) are small and CPU-bound, the kind of
program the interpreter loop was tuned on. Each times its own work with
`time.perf_counter()` and prints the milliseconds, so start-up is not counted.
`go run ./scripts/benchrunner -n 9` runs every program nine times on each
interpreter, alternating, and keeps the best time of each. The table gives
the means of two such runs on 2026-12-23, which differ by at most 4% on any
program. Geometric mean: 0.68.

It was 0.59 for v0.10.1 against CPython 3.14.6, because CPython got faster: on
these programs CPython 3.15.3 takes 11 to 16% less time than 3.14.6 did, in two
measurements on different days, and orochi about as much as v0.10.1 did.

![Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.36 for 07_dict_iter to 1.13 for 03_fib; geometric mean 0.68. The table below has every value.](images/bench-light.svg#only-light)
![Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.36 for 07_dict_iter to 1.13 for 03_fib; geometric mean 0.68. The table below has every value.](images/bench-dark.svg#only-dark)

| program | what it does | orochi ms | CPython ms | orochi/CPython |
|---|---|---:|---:|---:|
| `01_loop_arithmetic` | a while loop of int arithmetic | 79.8 | 194.8 | 0.41 |
| `02_function_calls` | calls of a small function | 29.7 | 58.1 | 0.51 |
| `03_fib` | recursive calls (fib) | 28.2 | 24.9 | 1.13 |
| `04_object_attr` | instance creation and an attribute load | 77.4 | 98.6 | 0.79 |
| `05_dict_update` | dict stores and loads | 29.3 | 46.6 | 0.63 |
| `06_instance_method` | instance creation and a method call | 44.7 | 49.5 | 0.90 |
| `07_dict_iter` | iteration over keys, values and items of a dict | 14.2 | 39.5 | 0.36 |
| `08_str_ops` | str methods, join and count | 14.3 | 13.5 | 1.06 |
| `09_method_calls` | method calls on one instance | 36.6 | 64.6 | 0.57 |
| `10_global_builtin` | global and builtin loads (`len`) | 27.4 | 66.2 | 0.41 |
| `11_list_ops` | list append, indexing and iteration | 34.0 | 86.6 | 0.39 |
| `12_closures` | closures | 47.0 | 76.1 | 0.62 |
| `13_generators` | generators | 18.0 | 39.1 | 0.46 |
| `14_try_except` | raising and catching exceptions | 37.4 | 33.6 | 1.11 |
| `15_str_concat_format` | str concatenation, `%`, `format` and f-strings | 31.0 | 34.7 | 0.89 |
| `16_nbody` | n-body simulation (floats) | 29.4 | 40.5 | 0.73 |
| `17_spectral_norm` | spectral norm (int and float arithmetic) | 42.1 | 68.0 | 0.62 |
| `18_fannkuch` | fannkuch (list slices and swaps) | 189.9 | 175.6 | 1.08 |
| `19_float` | float math in objects | 19.2 | 24.5 | 0.79 |
| `20_chaos` | chaos game (objects and floats) | 17.7 | 26.4 | 0.67 |
| `21_richards` | richards (classes and method calls) | 156.8 | 140.9 | 1.11 |

## pyperformance

[pyperformance](https://github.com/python/pyperformance) 1.14.0, run with
[`scripts/pyperfrun`](https://github.com/i2y/orochi/blob/main/scripts/pyperfrun/README.md) on 2026-12-23. It runs
each benchmark in process through a stand-in for pyperf, so that both
implementations do the same work: the loop count doubles until a timed call
takes 0.2 s, then one warm-up and five timed values, of which it takes the
median. Each benchmark runs three times per implementation, alternating, one
process at a time, and its time is the median of the three. The machine was
otherwise idle.

![Dot plot of orochi's time divided by CPython's for 91 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 1.10, asyncio 1.16, Python applications and libraries 1.56, work in C modules 1.41, start-up 1.55, different code on the two sides 1.76. The tables below list every value.](images/pyperformance-light.svg#only-light)
![Dot plot of orochi's time divided by CPython's for 91 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 1.10, asyncio 1.16, Python applications and libraries 1.56, work in C modules 1.41, start-up 1.55, different code on the two sides 1.76. The tables below list every value.](images/pyperformance-dark.svg#only-dark)

The groups are by where a program spends its time:

| group | rows | geometric mean | faster than CPython | examples (orochi/CPython) |
|---|---:|---:|---:|---|
| Small Python programs | 24 | 1.10 | 7 | `pidigits` 0.41, `spectral_norm` 0.64, `nbody` 0.68, `float` 0.86, `richards` 0.86, `go` 1.09, `chaos` 1.10, `raytrace` 1.22, `generators` 1.50 |
| asyncio | 19 | 1.16 | 6 | `async_tree_cpu_io_mixed` 0.94, `async_tree_io` 1.10, `async_tree` 1.23, `asyncio_websockets` 1.36, `asyncio_tcp` 1.79, `async_generators` 1.44 |
| Python applications and libraries | 29 | 1.56 | 0 | `tomli_loads` 1.24, `html5lib` 1.08, `networkx` 1.31, `django_template` 1.45, `docutils` 1.36, `sympy` 1.55, `logging` 1.71, `coverage` 8.06 |
| Work in CPython's C modules, which orochi has as Go translations (`_pickle`, `_json`, `_sre`, `_decimal`, `_sqlite3`, `binascii`, `_elementtree`), and the collector (`gc_traversal`) | 15 | 1.41 | 0 | `regex_dna` 1.03, `sqlite_synth` 1.38, `xml_etree` 1.40, `json_loads` 1.32, `pickle` 1.46, `regex_v8` 1.29, `json_dumps` 1.24, `telco` 1.82, `base64` 1.82 |
| Start-up | 2 | 1.55 | 0 | `python_startup` 1.52, `python_startup_no_site` 1.58 |
| Different code on the two sides: `tornado_http`, for which only CPython loads an extension module, and `asyncio_tcp_ssl`, whose TLS is OpenSSL's in CPython and Go's `crypto/tls` in orochi | 2 | 1.76 | 0 | `tornado_http` 1.65, `asyncio_tcp_ssl` 1.87 |

Of the 99 benchmarks selected, 91 ran on both implementations. The geometric
mean of the 91 is 1.32, of the 89 that run the same code on both (all but the
last group) 1.31, and of the 72 that run Python code (the first three groups)
1.29. Of the 8 that failed, four failed on both: `genshi` and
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

In the measurement of v0.10.1 against CPython 3.14.6 on this machine, the mean
of these 91 was 1.28. Since then orochi's own times have fallen by 11%, and
CPython 3.15.3 takes 14% less time than 3.14.6. That CPython was Homebrew's
framework build, whose `python3` starts a second program, which takes about 3
ms. The build used here does not, so it looks better in the start-up rows.

Every benchmark by group:

- Small Python programs: `pidigits` 0.41, `unpack_sequence` 0.41, `spectral_norm` 0.64, `nbody` 0.68, `richards` 0.86, `float` 0.86, `richards_super` 0.89, `fannkuch` 1.08, `go` 1.09, `chaos` 1.10, `raytrace` 1.22, `pyflate` 1.28, `scimark` 1.33, `hexiom` 1.37, `bpe_tokeniser` 1.37, `coroutines` 1.38, `meteor_contest` 1.41, `nqueens` 1.43, `pickle_pure_python` 1.47, `generators` 1.50, `deltablue` 1.50, `mdp` 1.63, `comprehensions` 1.71, `unpickle_pure_python` 1.71
- asyncio: `async_tree_cpu_io_mixed` 0.94, `async_tree_eager_cpu_io_mixed_tg` 0.94, `async_tree_eager_io_tg` 0.94, `async_tree_cpu_io_mixed_tg` 0.94, `async_tree_io_tg` 0.97, `async_tree_memoization_tg` 0.97, `async_tree_eager_cpu_io_mixed` 1.05, `async_tree_eager_memoization_tg` 1.05, `async_tree_io` 1.10, `async_tree_eager_io` 1.11, `async_tree_memoization` 1.12, `async_tree_eager_tg` 1.17, `async_tree_tg` 1.17, `async_tree` 1.23, `async_tree_eager_memoization` 1.33, `asyncio_websockets` 1.36, `async_generators` 1.44, `asyncio_tcp` 1.79, `async_tree_eager` 1.99
- Python applications and libraries: `html5lib` 1.08, `networkx_k_core` 1.10, `concurrent_imap` 1.16, `yaml` 1.24, `tomli_loads` 1.24, `pathlib` 1.29, `networkx` 1.31, `networkx_connected_components` 1.34, `docutils` 1.36, `mako` 1.36, `sqlglot_v2_transpile` 1.40, `sphinx` 1.40, `argparse_subparsers` 1.40, `sqlglot_v2_parse` 1.41, `django_template` 1.45, `pprint` 1.46, `argparse` 1.47, `sympy` 1.55, `2to3` 1.58, `sqlglot_v2_optimize` 1.58, `sqlglot_v2` 1.63, `chameleon` 1.65, `regex_compile` 1.67, `logging` 1.71, `dulwich_log` 1.82, `deepcopy` 1.87, `typing_runtime_protocols` 2.15, `sqlalchemy_declarative` 2.22, `coverage` 8.06
- Work in CPython's C modules and the collector: `regex_dna` 1.03, `regex_effbot` 1.11, `pickle_list` 1.22, `json_dumps` 1.24, `regex_v8` 1.29, `json_loads` 1.32, `pickle_dict` 1.38, `sqlite_synth` 1.38, `xml_etree` 1.40, `pickle` 1.46, `unpickle_list` 1.49, `gc_traversal` 1.63, `unpickle` 1.80, `telco` 1.82, `base64` 1.82
- Start-up: `python_startup` 1.52, `python_startup_no_site` 1.58
- Different code on the two sides: `tornado_http` 1.65, `asyncio_tcp_ssl` 1.87

## Start-up and memory

`orochi -I -S -c pass` takes 11.2 ms, against 8.1 ms for CPython (medians
of 60 interleaved runs, 2026-12-23). An empty orochi process (`-c pass`)
peaks at about 35 MB of resident memory, against 14 MB for CPython (medians of
10 runs, the same day).

The `orochi` command sets `GOGC=500` when the environment does not set
`GOGC`, so the heap can grow to about six times the live data. Programs that
allocate much run faster for it, at the cost of memory. The large tables of the
zstd and LZMA compressors are left out of that count: they add their own size.

## Interpreters in parallel

![Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.93 with two, 3.71 with four, 7.43 with eight. Separate processes, one interpreter each: 1.97, 3.86 and 7.59. A dashed line marks linear scaling.](images/parallel-light.svg#only-light)
![Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.93 with two, 3.71 with four, 7.43 with eight. Separate processes, one interpreter each: 1.97, 3.86 and 7.59. A dashed line marks linear scaling.](images/parallel-dark.svg#only-dark)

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
| 1 | 69.0 | 1.00 |
| 2 | 71.7 | 1.93 |
| 4 | 74.5 | 3.71 |
| 8 | 74.3 | 7.43 |

Each interpreter has its own GIL, so the Python code of different interpreters
runs in parallel; they share the Go heap and its collector. With `-procs`, a
count of N runs N processes of one interpreter each instead, which share
nothing: their throughput is 1.97, 3.86 and 7.59 for 2, 4 and 8 processes
(rounds of 69.3, 70.2, 71.9 and 73.0 ms, taken the same way). So sharing a
process costs eight interpreters 2% of the time of a round, and the rest of
what they lose against eight times the work of one, separate processes lose
too. Across the ten runs, the throughput of four interpreters varied from
3.65 to 3.83, and that of four processes from 3.76 to 3.94.

## Compiled programs

[`orochi-compile`](guide/compile.md) builds an executable of a program and translates its functions and loops to Go. The 27 programs of [`bench/compiled/plain/`](https://github.com/i2y/orochi/tree/main/bench/compiled/plain) are ordinary Python without annotations: loops of arithmetic, recursion, classes, containers, strings, closures, exceptions and generators. Like those of `bench/`, each times its own work and prints the milliseconds, so start-up is not counted. `go run ./scripts/compilebench -n 7 -short` runs each program seven times in the interpreter, compiled and on CPython, and takes the median of each. This measurement is of 2026-12-23, with v0.12.0 on the same machine.

![Dot plot of the 27 programs on a log scale: the time in orochi's interpreter and the time compiled, each divided by CPython's. Compiled, from 0.024 for loop arithmetic to 1.1 for dataclasses; in the interpreter, from 0.37 to 1.5. The table below has every value.](images/compiled-light.svg#only-light)
![Dot plot of the 27 programs on a log scale: the time in orochi's interpreter and the time compiled, each divided by CPython's. Compiled, from 0.024 for loop arithmetic to 1.1 for dataclasses; in the interpreter, from 0.37 to 1.5. The table below has every value.](images/compiled-dark.svg#only-dark)

Compiled, 26 of the 27 are faster than on CPython 3.15.3. They take 0.19 of CPython's time and 0.21 of the interpreter's (geometric means), so they run about five times as fast. Loops over ints and floats and calls of small functions gain the most: 11 to 40 times CPython's speed. Programs that work with objects, lists, dicts and strings run about 2 to 7 times as fast. Little is gained where the work stays in the interpreter or in the runtime: `generators` runs in the interpreter, because generators do not compile, and `dataclasses` and `wordcount` spend much of their time in sorting and in methods of `str` and `dict`.

Times in milliseconds:

| program | what it does | interpreter | compiled | CPython | CPython / compiled |
|---|---|---:|---:|---:|---:|
| loop arithmetic | sums of ints in a loop | 53.3 | 2.4 | 100.2 | 42 |
| module loops | loops outside of functions | 33.5 | 3.2 | 89.6 | 28 |
| leibniz | a series for pi | 56.1 | 3.2 | 84.2 | 26 |
| collatz | the longest Collatz sequence | 211.8 | 18.8 | 390.6 | 21 |
| mandelbrot | the Mandelbrot set, floats in nested loops | 63.1 | 4.5 | 72.6 | 16 |
| fib | recursive Fibonacci numbers | 29.1 | 1.6 | 24.9 | 16 |
| helpers | small functions called in loops | 48.5 | 6.7 | 83.4 | 12 |
| recursion | tak, Ackermann, Hanoi and other recursive functions | 32.4 | 3.0 | 33.6 | 11 |
| closures | closures, nonlocal, lambdas, eight queens | 36.4 | 5.5 | 41.8 | 7.6 |
| dynamic programming | tables of dynamic programming | 53.9 | 7.2 | 54.3 | 7.5 |
| matmul | matrix multiplication with lists of lists | 57.1 | 11.0 | 77.1 | 7.0 |
| nbody lists | planets as lists | 51.8 | 11.2 | 65.5 | 5.8 |
| integrate | numerical integration by Simpson's rule | 38.7 | 7.6 | 43.3 | 5.7 |
| nbody objects | planets as objects of a class | 64.9 | 15.0 | 61.8 | 4.1 |
| sieve | prime sieves | 70.5 | 16.0 | 64.7 | 4.0 |
| exceptions | exceptions raised and caught in loops | 34.5 | 11.2 | 40.3 | 3.6 |
| heap | a binary heap, heapsort, shortest paths | 54.9 | 20.6 | 69.9 | 3.4 |
| messages | a simulated scheduler: objects that pass messages | 62.7 | 22.3 | 66.9 | 3.0 |
| stack machine | an interpreter of a stack machine | 92.4 | 22.7 | 60.3 | 2.7 |
| graph search | breadth-first searches in a grid | 58.2 | 24.7 | 56.6 | 2.3 |
| tokenizer | a tokenizer, character by character | 65.1 | 25.0 | 54.3 | 2.2 |
| raytracer | a ray tracer: classes, inheritance, floats | 72.4 | 27.7 | 59.4 | 2.1 |
| parser | a recursive descent parser of JSON | 50.6 | 18.8 | 40.3 | 2.1 |
| vectors | a vector class with operators | 87.1 | 33.9 | 67.0 | 2.0 |
| generators | chains of generators | 31.1 | 33.4 | 55.7 | 1.7 |
| wordcount | word and letter counts of a text | 63.7 | 37.6 | 62.4 | 1.7 |
| dataclasses | records as data classes | 60.6 | 51.2 | 46.2 | 0.9 |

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
