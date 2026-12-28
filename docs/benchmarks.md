# Benchmarks

The method, the environment and every result behind the figures in the
README's [Performance](https://github.com/i2y/orochi#performance) section. Every figure is
orochi's time divided by CPython 3.15.3's time on the same machine: lower is
faster, and below 1 orochi is faster than CPython. Means are geometric.

## Environment

| | |
|---|---|
| Machine | Apple M4 Max (10 performance and 4 efficiency cores), 36 GB of memory, macOS 27.0.1 |
| orochi | v0.16.0, and v0.17.0 for [start-up and memory](#start-up-and-memory), built as a release is (docs/go-api.md, "Making a release"): `go generate ./stdlib` for the standard library's compiled bytecode, then `go build ./cmd/orochi` (Go 1.27.0, with the PGO profile `cmd/orochi/default.pgo`, no build flags) |
| CPython | 3.15.3, built from its source with the options of Homebrew's formula for 3.14: Clang 21, PGO and LTO (`--enable-optimizations --with-lto`), without the experimental JIT |
| Environment variables | Both interpreters run with an empty environment, except that `bench/` gives orochi `PYTHONPATH` (the standard library's sources) and pyperformance gives both `PATH` and `HOME`. So the `orochi` command sets the pace of its collector itself ([Start-up and memory](#start-up-and-memory)). `scripts/interpscale` is a Go program of its own and runs with Go's default `GOGC=100` |

## bench/

The 21 programs of [`bench/`](https://github.com/i2y/orochi/tree/main/bench) are small and CPU-bound, the kind of
program the interpreter loop was tuned on. Each times its own work with
`time.perf_counter()` and prints the milliseconds, so start-up is not counted.
`go run ./scripts/benchrunner -n 9` runs every program nine times on each
interpreter, alternating, and keeps the best time of each. The table gives
the means of two such runs on 2026-12-26, which differ by at most 11% on any
program. Geometric mean: 0.58.

![Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.35 for 07_dict_iter to 1.08 for 14_try_except; geometric mean 0.58. The table below has every value.](images/bench-light.svg#only-light)
![Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.35 for 07_dict_iter to 1.08 for 14_try_except; geometric mean 0.58. The table below has every value.](images/bench-dark.svg#only-dark)

| program | what it does | orochi ms | CPython ms | orochi/CPython |
|---|---|---:|---:|---:|
| `01_loop_arithmetic` | a while loop of int arithmetic | 82.9 | 198.3 | 0.42 |
| `02_function_calls` | calls of a small function | 25.9 | 58.0 | 0.45 |
| `03_fib` | recursive calls (fib) | 20.9 | 25.1 | 0.83 |
| `04_object_attr` | instance creation and an attribute load | 65.3 | 100.3 | 0.65 |
| `05_dict_update` | dict stores and loads | 28.5 | 47.0 | 0.61 |
| `06_instance_method` | instance creation and a method call | 36.5 | 49.8 | 0.73 |
| `07_dict_iter` | iteration over keys, values and items of a dict | 13.8 | 39.5 | 0.35 |
| `08_str_ops` | str methods, join and count | 12.7 | 13.8 | 0.92 |
| `09_method_calls` | method calls on one instance | 29.3 | 65.3 | 0.45 |
| `10_global_builtin` | global and builtin loads (`len`) | 25.3 | 66.9 | 0.38 |
| `11_list_ops` | list append, indexing and iteration | 31.9 | 85.6 | 0.37 |
| `12_closures` | closures | 35.7 | 76.6 | 0.47 |
| `13_generators` | generators | 16.9 | 39.6 | 0.43 |
| `14_try_except` | raising and catching exceptions | 37.0 | 34.3 | 1.08 |
| `15_str_concat_format` | str concatenation, `%`, `format` and f-strings | 27.0 | 35.4 | 0.76 |
| `16_nbody` | n-body simulation (floats) | 28.8 | 41.3 | 0.70 |
| `17_spectral_norm` | spectral norm (int and float arithmetic) | 35.1 | 69.0 | 0.51 |
| `18_fannkuch` | fannkuch (list slices and swaps) | 178.9 | 179.0 | 1.00 |
| `19_float` | float math in objects | 15.0 | 24.9 | 0.60 |
| `20_chaos` | chaos game (objects and floats) | 15.7 | 26.7 | 0.59 |
| `21_richards` | richards (classes and method calls) | 88.6 | 145.4 | 0.61 |

## pyperformance

[pyperformance](https://github.com/python/pyperformance) 1.14.0, run with
[`scripts/pyperfrun`](https://github.com/i2y/orochi/blob/main/scripts/pyperfrun/README.md) on 2026-12-26. It runs
each benchmark in process through a stand-in for pyperf, so that both
implementations do the same work: the loop count doubles until a timed call
takes 0.2 s, then one warm-up and five timed values, of which it takes the
median. Each benchmark runs three times per implementation, alternating, one
process at a time, and its time is the median of the three. Nothing else ran on
the machine but the background work of macOS.

![Dot plot of orochi's time divided by CPython's for 91 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 0.82, asyncio 0.86, Python applications and libraries 1.10, work in C modules 0.98, start-up 1.52, different code on the two sides 1.21. The tables below list every value.](images/pyperformance-light.svg#only-light)
![Dot plot of orochi's time divided by CPython's for 91 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 0.82, asyncio 0.86, Python applications and libraries 1.10, work in C modules 0.98, start-up 1.52, different code on the two sides 1.21. The tables below list every value.](images/pyperformance-dark.svg#only-dark)

The groups are by where a program spends its time:

| group | rows | geometric mean | faster than CPython | examples (orochi/CPython) |
|---|---:|---:|---:|---|
| Small Python programs | 24 | 0.82 | 15 | `pidigits` 0.41, `spectral_norm` 0.51, `nbody` 0.65, `float` 0.57, `richards` 0.51, `go` 0.79, `chaos` 0.86, `raytrace` 0.89, `generators` 1.29 |
| asyncio | 19 | 0.86 | 14 | `async_tree_cpu_io_mixed` 0.82, `async_tree_io` 0.65, `async_tree` 0.77, `asyncio_websockets` 1.34, `asyncio_tcp` 1.01, `async_generators` 0.66 |
| Python applications and libraries | 29 | 1.10 | 7 | `tomli_loads` 0.89, `html5lib` 0.86, `networkx` 1.08, `django_template` 1.14, `docutils` 1.10, `sympy` 1.22, `logging` 1.19, `coverage` 0.87 |
| Work in CPython's C modules, which orochi has as Go translations (`_pickle`, `_json`, `_sre`, `_decimal`, `_sqlite3`, `binascii`, `_elementtree`), and the collector (`gc_traversal`) | 15 | 0.98 | 8 | `regex_dna` 1.00, `sqlite_synth` 1.24, `xml_etree` 1.07, `json_loads` 0.84, `pickle` 0.80, `regex_v8` 1.22, `json_dumps` 0.94, `telco` 0.90, `base64` 0.68 |
| Start-up | 2 | 1.52 | 0 | `python_startup` 1.48, `python_startup_no_site` 1.55 |
| Different code on the two sides: `tornado_http`, for which only CPython loads an extension module, and `asyncio_tcp_ssl`, whose TLS is OpenSSL's in CPython and Go's `crypto/tls` in orochi | 2 | 1.21 | 0 | `tornado_http` 1.32, `asyncio_tcp_ssl` 1.11 |

Of the 99 benchmarks selected, 91 ran on both implementations. The geometric
mean of the 91 is 0.96, of the 89 that run the same code on both (all but the
last group) 0.95, and of the 72 that run Python code (the first three groups)
0.94. Of the 8 that failed, four failed on both: `genshi` and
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

For v0.14.0, measured in the same way, the mean of these 91 was 0.99. The
largest gains are those of
`coverage`, `telco`, `json_loads`, `unpickle`, `async_tree_io`, `sqlalchemy_declarative`, `spectral_norm` and `deltablue`,
which take 0.48 to 0.93 of the time that they took in v0.14.0.

Every benchmark by group:

- Small Python programs: `pidigits` 0.41, `unpack_sequence` 0.44, `richards` 0.51, `spectral_norm` 0.51, `richards_super` 0.55, `float` 0.57, `scimark` 0.62, `nbody` 0.65, `go` 0.79, `deltablue` 0.80, `hexiom` 0.82, `chaos` 0.86, `raytrace` 0.89, `coroutines` 0.94, `pyflate` 0.95, `unpickle_pure_python` 1.03, `fannkuch` 1.03, `pickle_pure_python` 1.05, `bpe_tokeniser` 1.09, `mdp` 1.24, `meteor_contest` 1.28, `nqueens` 1.28, `generators` 1.29, `comprehensions` 1.32
- asyncio: `async_tree_io` 0.65, `async_generators` 0.66, `async_tree_eager_io_tg` 0.66, `async_tree_io_tg` 0.73, `async_tree_eager_tg` 0.73, `async_tree_tg` 0.74, `async_tree_eager_io` 0.77, `async_tree` 0.77, `async_tree_memoization_tg` 0.80, `async_tree_cpu_io_mixed` 0.82, `async_tree_eager_cpu_io_mixed_tg` 0.84, `async_tree_eager_memoization_tg` 0.84, `async_tree_cpu_io_mixed_tg` 0.85, `async_tree_memoization` 0.85, `asyncio_tcp` 1.01, `async_tree_eager_cpu_io_mixed` 1.02, `async_tree_eager_memoization` 1.17, `asyncio_websockets` 1.34, `async_tree_eager` 1.64
- Python applications and libraries: `chameleon` 0.74, `html5lib` 0.86, `coverage` 0.87, `sqlglot_v2_parse` 0.88, `tomli_loads` 0.89, `sqlglot_v2_transpile` 0.91, `networkx_k_core` 0.96, `concurrent_imap` 1.04, `networkx` 1.08, `mako` 1.08, `yaml` 1.09, `networkx_connected_components` 1.09, `sphinx` 1.10, `docutils` 1.10, `deepcopy` 1.12, `sqlglot_v2` 1.13, `django_template` 1.14, `sqlglot_v2_optimize` 1.14, `argparse_subparsers` 1.16, `pprint` 1.18, `logging` 1.19, `argparse` 1.21, `sympy` 1.22, `regex_compile` 1.24, `pathlib` 1.27, `2to3` 1.36, `dulwich_log` 1.39, `typing_runtime_protocols` 1.47, `sqlalchemy_declarative` 1.57
- Work in CPython's C modules and the collector: `base64` 0.68, `pickle` 0.80, `pickle_dict` 0.83, `json_loads` 0.84, `pickle_list` 0.84, `telco` 0.90, `json_dumps` 0.94, `regex_dna` 1.00, `regex_effbot` 1.00, `unpickle` 1.02, `xml_etree` 1.07, `unpickle_list` 1.08, `regex_v8` 1.22, `sqlite_synth` 1.24, `gc_traversal` 1.51
- Start-up: `python_startup` 1.48, `python_startup_no_site` 1.55
- Different code on the two sides: `asyncio_tcp_ssl` 1.11, `tornado_http` 1.32

## Start-up and memory

`orochi -I -S -c pass` takes 10.9 ms, against 8.1 ms for CPython (medians
of 60 interleaved runs, 2026-12-26). An empty orochi process (`-I -S -c pass`)
peaks at about 30 MB of resident memory, against 13 MB for CPython (medians of
15 runs, the same day).

This is the largest memory of 20 programs of pyperformance, each a process of its
own that measures five values (the peak footprint that macOS reports; medians of
three runs for orochi, one run for CPython). The time is v0.17.0's, divided by
v0.16.0's.

| program | CPython | orochi v0.16.0 | orochi v0.17.0 | time against v0.16.0 |
|---|---:|---:|---:|---:|
| `deltablue` | 21 | 110 | 52 | 1.00 |
| `richards` | 19 | 50 | 42 | 1.00 |
| `go` | 23 | 111 | 52 | 1.00 |
| `hexiom` | 19 | 109 | 54 | 0.99 |
| `raytrace` | 19 | 111 | 59 | 0.99 |
| `chaos` | 19 | 117 | 60 | 1.01 |
| `pickle` | 19 | 114 | 64 | 1.00 |
| `json_loads` | 18 | 115 | 77 | 0.99 |
| `nbody` | 18 | 71 | 46 | 1.01 |
| `deepcopy` | 18 | 109 | 64 | 0.98 |
| `sqlglot_v2` | 21 | 141 | 74 | 0.98 |
| `docutils` | 83 | 296 | 137 | 1.01 |
| `django_template` | 34 | 232 | 100 | 0.99 |
| `mako` | 26 | 216 | 123 | 0.99 |
| `dulwich_log` | 33 | 152 | 109 | 0.98 |
| `sqlalchemy_declarative` | 44 | 146 | 121 | 0.97 |
| `async_tree` | 75 | 508 | 227 | 0.97 |
| `xml_etree` | 27 | 399 | 128 | 0.99 |
| `typing_runtime_protocols` | 19 | 114 | 62 | 0.99 |
| `sympy` | 125 | 463 | 180 | 0.99 |
| geometric mean, against v0.16.0 | | 1.00 | 0.54 | 0.99 |

A program that allocates all the time and has much live data can take longer than
with v0.16.0, as the collector runs more often. Two programs that we made for this
took 14% and 29% longer, with about half of the memory. `GOGC=500` gives the pace
of v0.16.0.

Go's garbage collector runs when a program has allocated a certain part of its
live data anew. When the environment does not set `GOGC`, the `orochi` command
chooses that part after each run of the collector: from half of the live data to
five times as much. A program that allocates fast gets more room, one with much
live data less, in proportion. The large tables of the zstd and LZMA compressors
are left out of that count: they add their own size.

## Interpreters in parallel

![Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.92 with two, 3.66 with four, 7.44 with eight. Separate processes, one interpreter each: 1.97, 3.83 and 7.55. A dashed line marks linear scaling.](images/parallel-light.svg#only-light)
![Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.92 with two, 3.66 with four, 7.44 with eight. Separate processes, one interpreter each: 1.97, 3.83 and 7.55. A dashed line marks linear scaling.](images/parallel-dark.svg#only-dark)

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
2026-12-26; the table gives the median of the ten median round times of each
count, and the throughput from them:

| interpreters | median round (ms) | throughput |
|---:|---:|---:|
| 1 | 57.3 | 1.00 |
| 2 | 59.7 | 1.92 |
| 4 | 62.5 | 3.66 |
| 8 | 61.6 | 7.44 |

Each interpreter has its own GIL, so the Python code of different interpreters
runs in parallel; they share the Go heap and its collector. With `-procs`, a
count of N runs N processes of one interpreter each instead, which share
nothing: their throughput is 1.97, 3.83 and 7.55 for 2, 4 and 8 processes
(rounds of 57.4, 58.3, 60.0 and 60.8 ms, taken the same way). So sharing a
process costs eight interpreters about 1% of the time of a round, and the rest of
what they lose against eight times the work of one, separate processes lose
too. Across the ten runs, the throughput of four interpreters varied from
3.56 to 3.76, and that of four processes from 3.76 to 3.90.

## Compiled programs

[`orochi-compile`](guide/compile.md) builds an executable of a program and translates its functions and loops to Go. The 44 programs of [`bench/compiled/plain/`](https://github.com/i2y/orochi/tree/main/bench/compiled/plain) are ordinary Python without annotations: loops of arithmetic, recursion, classes, trees, containers, strings, big ints, closures, exceptions and generators. Like those of `bench/`, each times its own work and prints the milliseconds, so start-up is not counted. `go run ./scripts/compilebench -short` runs each program five times in the interpreter, compiled and on CPython, and takes the median of each. The table gives the medians of three such runs of v0.20.0 on 2026-12-28, on the same machine.

![Dot plot of the 44 programs on a log scale: the time in orochi's interpreter and the time compiled, each divided by CPython's. Compiled, from 0.015 for loop arithmetic to 1.1 for grouping; in the interpreter, from 0.34 to 1.1. The table below has every value.](images/compiled-light.svg#only-light)
![Dot plot of the 44 programs on a log scale: the time in orochi's interpreter and the time compiled, each divided by CPython's. Compiled, from 0.015 for loop arithmetic to 1.1 for grouping; in the interpreter, from 0.34 to 1.1. The table below has every value.](images/compiled-dark.svg#only-dark)

Compiled, 43 of the 44 are faster than on CPython 3.15.3. They take 0.19 of CPython's time and 0.27 of the interpreter's (geometric means), so they run 5.2 times as fast as on CPython and 3.8 times as fast as in the interpreter. Loops over ints and floats and calls of small functions gain the most: most of them run 14 to 66 times as fast as on CPython. Programs that work with objects, lists, dicts and strings run about 2 to 12 times as fast. Little is gained where the work stays in the interpreter or in the runtime: `generators` runs in the interpreter, because generators do not compile, `dataclasses`, `wordcount` and `grouping` spend much of their time in sorting and in methods of `str` and `dict`, and `sets` in the operators of sets. The first 27 programs of the list in `bench/compiled/`, which this page had alone before, take 0.13 of CPython's time; with v0.16.0 it was 0.18.

Times in milliseconds:

| program | what it does | interpreter | compiled | CPython | CPython / compiled |
|---|---|---:|---:|---:|---:|
| loop arithmetic | sums of ints in a loop | 49.8 | 1.5 | 99.7 | 66 |
| leibniz | a series for pi | 36.7 | 1.9 | 84.3 | 44 |
| module loops | loops outside of functions | 30.2 | 2.8 | 89.3 | 32 |
| collatz | the longest Collatz sequence | 167.3 | 12.3 | 384.2 | 31 |
| power iteration | power iteration with generator expressions | 30.7 | 2.6 | 47.5 | 18 |
| nbody lists | planets as lists | 35.8 | 3.7 | 64.9 | 18 |
| mandelbrot | the Mandelbrot set, floats in nested loops | 50.9 | 4.2 | 71.9 | 17 |
| helpers | small functions called in loops | 38.0 | 5.3 | 82.4 | 16 |
| fib | recursive Fibonacci numbers | 21.1 | 1.6 | 24.8 | 16 |
| recursion | tak, Ackermann, Hanoi and other recursive functions | 24.9 | 2.4 | 33.3 | 14 |
| nbody objects | planets as objects of a class | 39.3 | 4.9 | 60.8 | 12 |
| matmul | matrix multiplication with lists of lists | 47.7 | 7.1 | 77.3 | 11 |
| dynamic programming | tables of dynamic programming | 43.8 | 5.0 | 54.1 | 11 |
| closures | closures, nonlocal, lambdas, eight queens | 30.3 | 4.7 | 41.6 | 8.9 |
| raytracer | a ray tracer: classes, inheritance, floats | 47.2 | 9.4 | 58.2 | 6.2 |
| integrate | numerical integration by Simpson's rule | 31.7 | 7.2 | 42.9 | 6.0 |
| permutations | reversals of all permutations of a list | 20.5 | 4.4 | 25.9 | 5.9 |
| messages | a simulated scheduler: objects that pass messages | 37.0 | 13.7 | 66.5 | 4.9 |
| binary trees | binary trees as objects, most of them short-lived | 28.9 | 7.6 | 34.3 | 4.5 |
| sieve | prime sieves | 43.4 | 14.7 | 65.6 | 4.5 |
| shapes | method calls on objects of four classes | 38.9 | 12.5 | 55.6 | 4.4 |
| exceptions | exceptions raised and caught in loops | 25.9 | 9.1 | 40.0 | 4.4 |
| stack machine | an interpreter of a stack machine | 64.9 | 15.3 | 59.9 | 3.9 |
| heap | a binary heap, heapsort, shortest paths | 42.4 | 17.8 | 69.2 | 3.9 |
| queues | queues with collections.deque | 40.9 | 12.2 | 44.8 | 3.7 |
| hashes | FNV-1a, CRC-32, Adler-32, a random number generator | 49.4 | 15.9 | 56.9 | 3.6 |
| red black tree | insertions and searches in a red-black tree | 36.1 | 13.5 | 45.7 | 3.4 |
| splay tree | a map as a splay tree | 42.2 | 17.9 | 58.6 | 3.3 |
| vectors | a vector class with operators | 58.2 | 24.2 | 66.3 | 2.7 |
| parser | a recursive descent parser of JSON | 38.8 | 15.3 | 39.4 | 2.6 |
| linked lists | merge sort and reversal of linked lists | 43.7 | 21.1 | 54.2 | 2.6 |
| graph search | breadth-first searches in a grid | 53.4 | 22.7 | 56.4 | 2.5 |
| huffman | Huffman codes, with heapq | 35.5 | 19.9 | 48.8 | 2.5 |
| sudoku | a sudoku solver with bit masks | 29.3 | 15.8 | 38.2 | 2.4 |
| tokenizer | a tokenizer, character by character | 51.7 | 22.4 | 54.1 | 2.4 |
| csv records | parsing and adding up of CSV records | 49.4 | 24.1 | 55.6 | 2.3 |
| generators | chains of generators | 28.6 | 26.4 | 55.5 | 2.1 |
| life | the Game of Life, with lists and with sets of tuples | 43.2 | 26.1 | 49.7 | 1.9 |
| wordcount | word and letter counts of a text | 51.6 | 32.2 | 59.8 | 1.9 |
| templates | an HTML template engine | 42.3 | 24.4 | 44.1 | 1.8 |
| big ints | digits of pi, Fibonacci numbers, square roots of big ints | 22.5 | 21.0 | 32.3 | 1.5 |
| sets | triangles and groups of a graph, with set operators | 36.9 | 35.7 | 43.3 | 1.2 |
| dataclasses | records as data classes | 49.4 | 42.7 | 46.3 | 1.1 |
| grouping | defaultdict, Counter and sorting with keys | 49.8 | 47.9 | 44.3 | 0.9 |

The programs also exist [with annotations](https://github.com/i2y/orochi/tree/main/bench/compiled). They run at the same speed, within 10% in both directions, because the compiler finds these types itself. Only `hashes` gains: 11.1 ms with annotations, 16.0 ms without.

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
