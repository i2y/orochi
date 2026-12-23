# Benchmarks

The method, the environment and every result behind the figures in the
README's [Performance](https://github.com/i2y/orochi#performance) section. Every figure is
orochi's time divided by CPython 3.15.3's time on the same machine: lower is
faster, and below 1 orochi is faster than CPython. Means are geometric.

## Environment

| | |
|---|---|
| Machine | Apple M4 Max (10 performance and 4 efficiency cores), 36 GB of memory, macOS 27.0.1 |
| orochi | v0.11.0, built as a release is (docs/go-api.md, "Making a release"): `go generate ./stdlib` for the standard library's compiled bytecode, then `go build ./cmd/orochi` (Go 1.27.0, with the PGO profile `cmd/orochi/default.pgo`, no build flags) |
| CPython | 3.15.3, built from its source with the options of Homebrew's formula for 3.14: Clang 21, PGO and LTO (`--enable-optimizations --with-lto`), without the experimental JIT |
| Environment variables | Both interpreters run with an empty environment, except that `bench/` gives orochi `PYTHONPATH` (the standard library's sources) and pyperformance gives both `PATH` and `HOME`. So orochi uses its default `GOGC=500`. `scripts/interpscale` is a Go program of its own and runs with Go's default `GOGC=100` |

## bench/

The 21 programs of [`bench/`](https://github.com/i2y/orochi/tree/main/bench) are small and CPU-bound, the kind of
program the interpreter loop was tuned on. Each times its own work with
`time.perf_counter()` and prints the milliseconds, so start-up is not counted.
`go run ./scripts/benchrunner -n 9` runs every program nine times on each
interpreter, alternating, and keeps the best time of each. The table gives
the means of two such runs on 2026-12-22, which differ by at most 5% on any
program. Geometric mean: 0.68.

It was 0.59 for v0.10.1 against CPython 3.14.6, because CPython got faster: on
these programs CPython 3.15.3 takes 16% less time than 3.14.6 did, and orochi
3% less than v0.10.1 did.

![Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.37 for 07_dict_iter to 1.13 for 03_fib; geometric mean 0.68. The table below has every value.](images/bench-light.svg#only-light)
![Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.37 for 07_dict_iter to 1.13 for 03_fib; geometric mean 0.68. The table below has every value.](images/bench-dark.svg#only-dark)

| program | what it does | orochi ms | CPython ms | orochi/CPython |
|---|---|---:|---:|---:|
| `01_loop_arithmetic` | a while loop of int arithmetic | 75.8 | 187.8 | 0.40 |
| `02_function_calls` | calls of a small function | 28.1 | 55.2 | 0.51 |
| `03_fib` | recursive calls (fib) | 26.7 | 23.7 | 1.13 |
| `04_object_attr` | instance creation and an attribute load | 75.6 | 93.3 | 0.81 |
| `05_dict_update` | dict stores and loads | 28.5 | 44.2 | 0.64 |
| `06_instance_method` | instance creation and a method call | 42.9 | 46.4 | 0.93 |
| `07_dict_iter` | iteration over keys, values and items of a dict | 13.8 | 37.0 | 0.37 |
| `08_str_ops` | str methods, join and count | 14.3 | 12.8 | 1.11 |
| `09_method_calls` | method calls on one instance | 34.8 | 61.8 | 0.56 |
| `10_global_builtin` | global and builtin loads (`len`) | 25.7 | 64.1 | 0.40 |
| `11_list_ops` | list append, indexing and iteration | 32.0 | 82.7 | 0.39 |
| `12_closures` | closures | 43.9 | 73.1 | 0.60 |
| `13_generators` | generators | 17.0 | 37.3 | 0.46 |
| `14_try_except` | raising and catching exceptions | 35.2 | 31.9 | 1.10 |
| `15_str_concat_format` | str concatenation, `%`, `format` and f-strings | 29.4 | 31.9 | 0.92 |
| `16_nbody` | n-body simulation (floats) | 27.4 | 38.6 | 0.71 |
| `17_spectral_norm` | spectral norm (int and float arithmetic) | 40.3 | 64.6 | 0.62 |
| `18_fannkuch` | fannkuch (list slices and swaps) | 179.2 | 164.6 | 1.09 |
| `19_float` | float math in objects | 19.6 | 23.1 | 0.85 |
| `20_chaos` | chaos game (objects and floats) | 16.4 | 24.8 | 0.66 |
| `21_richards` | richards (classes and method calls) | 150.5 | 134.4 | 1.12 |

## pyperformance

[pyperformance](https://github.com/python/pyperformance) 1.14.0, run with
[`scripts/pyperfrun`](https://github.com/i2y/orochi/blob/main/scripts/pyperfrun/README.md) on 2026-12-22. It runs
each benchmark in process through a stand-in for pyperf, so that both
implementations do the same work: the loop count doubles until a timed call
takes 0.2 s, then one warm-up and five timed values, of which it takes the
median. Each benchmark runs three times per implementation, alternating, one
process at a time, and its time is the median of the three. The machine was
otherwise idle.

![Dot plot of orochi's time divided by CPython's for 91 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 1.12, asyncio 1.19, Python applications and libraries 1.60, work in C modules 1.50, start-up 1.78, different code on the two sides 1.77. The tables below list every value.](images/pyperformance-light.svg#only-light)
![Dot plot of orochi's time divided by CPython's for 91 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 1.12, asyncio 1.19, Python applications and libraries 1.60, work in C modules 1.50, start-up 1.78, different code on the two sides 1.77. The tables below list every value.](images/pyperformance-dark.svg#only-dark)

The groups are by where a program spends its time:

| group | rows | geometric mean | faster than CPython | examples (orochi/CPython) |
|---|---:|---:|---:|---|
| Small Python programs | 24 | 1.12 | 7 | `pidigits` 0.39, `spectral_norm` 0.64, `nbody` 0.67, `float` 0.85, `richards` 0.86, `go` 1.08, `chaos` 1.16, `raytrace` 1.31, `generators` 1.52 |
| asyncio | 19 | 1.19 | 5 | `async_tree_cpu_io_mixed` 0.97, `async_tree_io` 1.07, `async_tree` 1.25, `asyncio_websockets` 1.36, `asyncio_tcp` 1.99, `async_generators` 2.08 |
| Python applications and libraries | 29 | 1.60 | 0 | `tomli_loads` 1.20, `html5lib` 1.24, `networkx` 1.32, `django_template` 1.42, `docutils` 1.44, `sympy` 1.69, `logging` 2.05, `coverage` 7.95 |
| Work in CPython's C modules, which orochi has as Go translations (`_pickle`, `_json`, `_sre`, `_decimal`, `_sqlite3`, `binascii`, `_elementtree`), and the collector (`gc_traversal`) | 15 | 1.50 | 0 | `regex_dna` 1.17, `sqlite_synth` 1.37, `xml_etree` 1.40, `json_loads` 1.43, `pickle` 1.49, `regex_v8` 1.54, `json_dumps` 1.56, `telco` 1.81, `base64` 1.82 |
| Start-up | 2 | 1.78 | 0 | `python_startup` 1.74, `python_startup_no_site` 1.82 |
| Different code on the two sides: `tornado_http`, for which only CPython loads an extension module, and `asyncio_tcp_ssl`, whose TLS is OpenSSL's in CPython and Go's `crypto/tls` in orochi | 2 | 1.77 | 0 | `tornado_http` 1.67, `asyncio_tcp_ssl` 1.87 |

Of the 99 benchmarks selected, 91 ran on both implementations. The geometric
mean of the 91 is 1.36, of the 89 that run the same code on both (all but the
last group) 1.35, and of the 72 that run Python code (the first three groups)
1.32. Of the 8 that failed, four failed on both: `genshi` and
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
of these 91 was 1.28. Since then orochi's own times have fallen by 8%, and
CPython 3.15.3 takes 14% less time than 3.14.6. That CPython was Homebrew's
framework build, whose `python3` starts a second program, which takes about 3
ms. The build used here does not, so it looks better in the start-up rows.

Every benchmark by group:

- Small Python programs: `pidigits` 0.39, `unpack_sequence` 0.43, `spectral_norm` 0.64, `nbody` 0.67, `float` 0.85, `richards` 0.86, `richards_super` 0.88, `go` 1.08, `fannkuch` 1.08, `chaos` 1.16, `pyflate` 1.26, `raytrace` 1.31, `scimark` 1.33, `hexiom` 1.35, `bpe_tokeniser` 1.35, `meteor_contest` 1.41, `nqueens` 1.44, `generators` 1.52, `deltablue` 1.53, `pickle_pure_python` 1.58, `mdp` 1.60, `comprehensions` 1.69, `unpickle_pure_python` 1.70, `coroutines` 1.80
- asyncio: `async_tree_cpu_io_mixed_tg` 0.94, `async_tree_eager_cpu_io_mixed_tg` 0.94, `async_tree_eager_io_tg` 0.94, `async_tree_cpu_io_mixed` 0.97, `async_tree_memoization_tg` 0.99, `async_tree_io_tg` 1.01, `async_tree_eager_cpu_io_mixed` 1.06, `async_tree_eager_memoization_tg` 1.06, `async_tree_eager_io` 1.07, `async_tree_io` 1.07, `async_tree_memoization` 1.07, `async_tree_tg` 1.16, `async_tree_eager_tg` 1.18, `async_tree` 1.25, `async_tree_eager_memoization` 1.35, `asyncio_websockets` 1.36, `asyncio_tcp` 1.99, `async_tree_eager` 2.03, `async_generators` 2.08
- Python applications and libraries: `networkx_k_core` 1.12, `tomli_loads` 1.20, `html5lib` 1.24, `concurrent_imap` 1.24, `pathlib` 1.29, `yaml` 1.30, `networkx` 1.32, `networkx_connected_components` 1.35, `mako` 1.37, `sqlglot_v2_transpile` 1.39, `sqlglot_v2_parse` 1.41, `django_template` 1.42, `docutils` 1.44, `sphinx` 1.45, `pprint` 1.47, `argparse_subparsers` 1.47, `argparse` 1.51, `sqlglot_v2_optimize` 1.55, `sqlglot_v2` 1.58, `chameleon` 1.62, `regex_compile` 1.67, `2to3` 1.69, `sympy` 1.69, `deepcopy` 1.83, `dulwich_log` 1.85, `logging` 2.05, `typing_runtime_protocols` 2.12, `sqlalchemy_declarative` 2.23, `coverage` 7.95
- Work in CPython's C modules and the collector: `regex_dna` 1.17, `pickle_list` 1.20, `sqlite_synth` 1.37, `pickle_dict` 1.39, `xml_etree` 1.40, `json_loads` 1.43, `unpickle_list` 1.47, `pickle` 1.49, `regex_effbot` 1.50, `regex_v8` 1.54, `json_dumps` 1.56, `gc_traversal` 1.73, `unpickle` 1.78, `telco` 1.81, `base64` 1.82
- Start-up: `python_startup` 1.74, `python_startup_no_site` 1.82
- Different code on the two sides: `tornado_http` 1.67, `asyncio_tcp_ssl` 1.87

## Start-up and memory

`orochi -I -S -c pass` takes 12.6 ms, against 8.0 ms for CPython (medians
of 60 interleaved runs, 2026-12-22). An empty orochi process (`-c pass`)
peaks at about 36 MB of resident memory, against 14 MB for CPython (medians of
10 runs, the same day).

The `orochi` command sets `GOGC=500` when the environment does not set
`GOGC`, so the heap can grow to about six times the live data. Programs that
allocate much run faster for it, at the cost of memory. The large tables of the
zstd and LZMA compressors are left out of that count: they add their own size.

## Interpreters in parallel

![Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.93 with two, 3.57 with four, 7.16 with eight. Separate processes, one interpreter each: 1.96, 3.71 and 7.28. A dashed line marks linear scaling.](images/parallel-light.svg#only-light)
![Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.93 with two, 3.57 with four, 7.16 with eight. Separate processes, one interpreter each: 1.96, 3.71 and 7.28. A dashed line marks linear scaling.](images/parallel-dark.svg#only-dark)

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
2026-12-22; the table gives the median of the ten median round times of each
count, and the throughput from them:

| interpreters | median round (ms) | throughput |
|---:|---:|---:|
| 1 | 66.5 | 1.00 |
| 2 | 69.0 | 1.93 |
| 4 | 74.6 | 3.57 |
| 8 | 74.3 | 7.16 |

Each interpreter has its own GIL, so the Python code of different interpreters
runs in parallel; they share the Go heap and its collector. With `-procs`, a
count of N runs N processes of one interpreter each instead, which share
nothing: their throughput is 1.96, 3.71 and 7.28 for 2, 4 and 8 processes
(rounds of 66.5, 67.8, 71.7 and 73.0 ms, taken the same way). So sharing a
process costs eight interpreters 2% of the time of a round, and the rest of
what they lose against eight times the work of one, separate processes lose
too. Across the ten runs, the throughput of four interpreters varied from
3.42 to 3.65, and that of four processes from 3.65 to 3.79.

## Compiled programs

[`orochi-compile`](guide/compile.md) builds an executable of a program and translates its functions and loops to Go. The 27 programs of [`bench/compiled/plain/`](https://github.com/i2y/orochi/tree/main/bench/compiled/plain) are ordinary Python without annotations: loops of arithmetic, recursion, classes, containers, strings, closures, exceptions and generators. Like those of `bench/`, each times its own work and prints the milliseconds, so start-up is not counted. `go run ./scripts/compilebench -n 7 -short` runs each program seven times in the interpreter, compiled and on CPython, and takes the median of each. This measurement is of 2026-12-23, with the version after v0.11.0 on the same machine.

![Dot plot of the 27 programs on a log scale: the time in orochi's interpreter and the time compiled, each divided by CPython's. Compiled, from 0.025 for loop arithmetic to 1.1 for dataclasses; in the interpreter, from 0.38 to 1.5. The table below has every value.](images/compiled-light.svg#only-light)
![Dot plot of the 27 programs on a log scale: the time in orochi's interpreter and the time compiled, each divided by CPython's. Compiled, from 0.025 for loop arithmetic to 1.1 for dataclasses; in the interpreter, from 0.38 to 1.5. The table below has every value.](images/compiled-dark.svg#only-dark)

Compiled, 26 of the 27 are faster than on CPython 3.15.3. They take 0.19 of CPython's time and 0.21 of the interpreter's (geometric means), so they run about five times as fast. Loops over ints and floats and calls of small functions gain the most: 11 to 40 times CPython's speed. Programs that work with objects, lists, dicts and strings run about 2 to 7 times as fast. Little is gained where the work stays in the interpreter or in the runtime: `generators` runs in the interpreter, because generators do not compile, and `dataclasses` and `wordcount` spend much of their time in sorting and in methods of `str` and `dict`.

Times in milliseconds:

| program | what it does | interpreter | compiled | CPython | CPython / compiled |
|---|---|---:|---:|---:|---:|
| loop arithmetic | sums of ints in a loop | 59.9 | 2.5 | 100.8 | 40 |
| module loops | loops outside of functions | 34.1 | 3.2 | 89.9 | 28 |
| leibniz | a series for pi | 54.6 | 3.3 | 84.4 | 26 |
| collatz | the longest Collatz sequence | 211.7 | 19.3 | 393.8 | 20 |
| mandelbrot | the Mandelbrot set, floats in nested loops | 63.9 | 4.3 | 72.9 | 17 |
| fib | recursive Fibonacci numbers | 28.9 | 1.7 | 25.1 | 15 |
| helpers | small functions called in loops | 49.4 | 6.8 | 84.0 | 12 |
| recursion | tak, Ackermann, Hanoi and other recursive functions | 32.5 | 3.1 | 33.8 | 11 |
| dynamic programming | tables of dynamic programming | 54.4 | 7.2 | 54.2 | 7.5 |
| closures | closures, nonlocal, lambdas, eight queens | 36.0 | 5.8 | 42.0 | 7.2 |
| matmul | matrix multiplication with lists of lists | 57.8 | 11.2 | 78.7 | 7.0 |
| nbody lists | planets as lists | 52.8 | 11.3 | 66.0 | 5.8 |
| integrate | numerical integration by Simpson's rule | 40.2 | 7.8 | 43.3 | 5.6 |
| sieve | prime sieves | 71.3 | 15.7 | 66.0 | 4.2 |
| nbody objects | planets as objects of a class | 65.8 | 15.0 | 62.0 | 4.1 |
| heap | a binary heap, heapsort, shortest paths | 53.6 | 19.6 | 69.9 | 3.6 |
| exceptions | exceptions raised and caught in loops | 34.9 | 11.4 | 40.4 | 3.5 |
| messages | a simulated scheduler: objects that pass messages | 62.8 | 22.2 | 67.4 | 3.0 |
| stack machine | an interpreter of a stack machine | 91.0 | 23.2 | 60.5 | 2.6 |
| graph search | breadth-first searches in a grid | 59.8 | 25.4 | 57.5 | 2.3 |
| raytracer | a ray tracer: classes, inheritance, floats | 72.4 | 27.7 | 59.4 | 2.1 |
| parser | a recursive descent parser of JSON | 50.9 | 18.9 | 40.3 | 2.1 |
| tokenizer | a tokenizer, character by character | 66.0 | 26.1 | 54.9 | 2.1 |
| vectors | a vector class with operators | 88.3 | 34.8 | 67.6 | 1.9 |
| generators | chains of generators | 31.8 | 34.0 | 56.3 | 1.7 |
| wordcount | word and letter counts of a text | 65.0 | 39.0 | 61.8 | 1.6 |
| dataclasses | records as data classes | 62.3 | 52.1 | 46.7 | 0.9 |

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
