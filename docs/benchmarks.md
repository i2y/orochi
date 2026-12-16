# Benchmarks

The method, the environment and every result behind the figures in the
README's [Performance](../README.md#performance) section. Every figure is
orochi's time divided by CPython 3.14.6's time on the same machine: lower is
faster, and below 1 orochi is faster than CPython. Means are geometric.

## Environment

| | |
|---|---|
| Machine | Apple M4 Max (10 performance and 4 efficiency cores), 36 GB of memory, macOS 27.0.1 |
| orochi | Built with `go build ./cmd/orochi` (Go 1.27.0, no PGO profile, no build flags). `bench/` ran commit 7dc5dbc. pyperformance ran commit 669cf31, which predates the arithmetic change (9df1b66) |
| CPython | 3.14.6 from Homebrew, built by Clang 21 with PGO and LTO (`--enable-optimizations --with-lto`), without the experimental JIT |
| Environment variables | Both interpreters run with an empty environment, except that `bench/` gives orochi `PYTHONPATH` (the standard library's sources) and pyperformance gives both `PATH` and `HOME`. So orochi uses its default `GOGC=500` |

## bench/

The 21 programs of [`bench/`](../bench) are small and CPU-bound, the kind of
program the interpreter loop was tuned on. Each times its own work with
`time.perf_counter()` and prints the milliseconds, so start-up is not counted.
`go run ./scripts/benchrunner -n 5` runs every program five times on each
interpreter, alternating, and keeps the best time of each. The table gives
the means of two such runs on 2026-12-16, which differ by at most 4% on any
program. Geometric mean: 0.62. Under `GOGC=100` instead of the command's
default `GOGC=500`, it is 0.63.

| program | what it does | orochi ms | CPython ms | orochi/CPython |
|---|---|---:|---:|---:|
| `01_loop_arithmetic` | a while loop of int arithmetic | 90.6 | 221.1 | 0.41 |
| `02_function_calls` | calls of a small function | 29.4 | 68.9 | 0.43 |
| `03_fib` | recursive calls (fib) | 27.2 | 35.3 | 0.77 |
| `04_object_attr` | instance creation and an attribute load | 76.9 | 112.0 | 0.69 |
| `05_dict_update` | dict stores and loads | 29.3 | 59.0 | 0.50 |
| `06_instance_method` | instance creation and a method call | 43.5 | 55.1 | 0.79 |
| `07_dict_iter` | iteration over keys, values and items of a dict | 14.4 | 41.0 | 0.35 |
| `08_str_ops` | str methods, join and count | 14.2 | 15.0 | 0.95 |
| `09_method_calls` | method calls on one instance | 36.2 | 75.3 | 0.48 |
| `10_global_builtin` | global and builtin loads (`len`) | 27.4 | 81.9 | 0.33 |
| `11_list_ops` | list append, indexing and iteration | 33.4 | 94.8 | 0.35 |
| `12_closures` | closures | 47.5 | 89.2 | 0.53 |
| `13_generators` | generators | 18.3 | 41.1 | 0.45 |
| `14_try_except` | raising and catching exceptions | 38.8 | 36.9 | 1.05 |
| `15_str_concat_format` | str concatenation, `%`, `format` and f-strings | 29.7 | 39.1 | 0.76 |
| `16_nbody` | n-body simulation (floats) | 32.4 | 46.5 | 0.70 |
| `17_spectral_norm` | spectral norm (int and float arithmetic) | 43.9 | 80.9 | 0.54 |
| `18_fannkuch` | fannkuch (list slices and swaps) | 187.9 | 179.2 | 1.05 |
| `19_float` | float math in objects | 25.0 | 25.9 | 0.97 |
| `20_chaos` | chaos game (objects and floats) | 26.4 | 27.5 | 0.96 |
| `21_richards` | richards (classes and method calls) | 155.0 | 171.3 | 0.91 |

## pyperformance

[pyperformance](https://github.com/python/pyperformance) 1.14.0, run with
[`scripts/pyperfrun`](../scripts/pyperfrun/README.md) on 2026-12-16. It runs
each benchmark in process through a stand-in for pyperf, so that both
implementations do the same work: the loop count doubles until a timed call
takes 0.2 s, then one warm-up and five timed values, of which it takes the
median. Each benchmark runs three times per implementation, alternating, one
process at a time, and its time is the median of the three. The machine was
busy with other work, so single benchmarks are noisy.

The groups are by where a program spends its time:

| group | rows | geometric mean | faster than CPython | examples (orochi/CPython) |
|---|---:|---:|---:|---|
| Small Python programs | 24 | 1.17 | 6 | `pidigits` 0.40, `nbody` 0.68, `richards` 0.77, `spectral_norm` 0.78, `float` 1.06, `go` 1.07, `chaos` 1.15, `raytrace` 1.20, `generators` 1.74 |
| asyncio | 17 | 1.20 | 2 | `async_tree_cpu_io_mixed` 0.93, `async_tree_io` 1.08, `async_tree` 1.22, `async_generators` 1.80 |
| Python applications and libraries | 25 | 1.60 | 0 | `tomli_loads` 1.21, `html5lib` 1.24, `networkx` 1.39, `django_template` 1.50, `docutils` 1.51, `sympy` 1.72, `genshi` 2.33 |
| Work in CPython's C modules, which orochi has as Go translations (`_pickle`, `_json`, `_sre`, `_decimal`, `_sqlite3`, `binascii`), and the collector (`gc_traversal`) | 14 | 1.92 | 0 | `base64` 1.22, `json_dumps` 1.38, `regex_dna` 1.41, `json_loads` 1.84, `pickle` 1.91, `regex_v8` 2.03, `telco` 2.42, `sqlite_synth` 3.30 |
| Different code on the two sides: extension modules that only CPython loads (`coverage`, `sqlalchemy_declarative`, `sphinx`, `yaml`, `mako`), and `xml_etree`, which CPython runs on its C `_elementtree` | 6 | 2.45 | 0 | `mako` 1.39, `yaml` 1.50, `xml_etree` 3.50, `coverage` 7.81 |

Of the 99 benchmarks selected, 88 ran on both implementations. The geometric
mean of the 88 is 1.47, and of the 66 that run Python code (the first three
groups) 1.32. Of the 11 that failed, 5 need `_ssl`, one `_ctypes`, one a C
extension (`dask`'s psutil), one a dependency that could not be installed, and
`gc_collect` relies on CPython's collection of cycles with finalizers; two
failed on CPython too. The run predates the last change to integer and float
arithmetic, which made `bench/17_spectral_norm` 27% faster.

Every benchmark by group:

- Small Python programs: `pidigits` 0.40, `nbody` 0.68, `richards` 0.77, `spectral_norm` 0.78, `richards_super` 0.80, `unpack_sequence` 0.83, `float` 1.06, `go` 1.07, `fannkuch` 1.08, `pyflate` 1.09, `chaos` 1.15, `raytrace` 1.20, `hexiom` 1.27, `deltablue` 1.31, `nqueens` 1.43, `bpe_tokeniser` 1.49, `meteor_contest` 1.53, `unpickle_pure_python` 1.57, `comprehensions` 1.58, `pickle_pure_python` 1.59, `mdp` 1.62, `generators` 1.74, `scimark` 1.78, `coroutines` 1.92
- asyncio: `async_tree_cpu_io_mixed` 0.93, `async_tree_cpu_io_mixed_tg` 0.98, `async_tree_eager_io_tg` 1.04, `async_tree_eager_cpu_io_mixed_tg` 1.05, `async_tree_io` 1.08, `async_tree_io_tg` 1.08, `async_tree_memoization` 1.08, `async_tree_eager_cpu_io_mixed` 1.10, `async_tree_eager_io` 1.10, `async_tree_memoization_tg` 1.15, `async_tree_eager_tg` 1.20, `async_tree` 1.22, `async_tree_eager_memoization_tg` 1.30, `async_tree_tg` 1.31, `async_tree_eager_memoization` 1.40, `async_generators` 1.80, `async_tree_eager` 2.02
- Python applications and libraries: `tomli_loads` 1.21, `html5lib` 1.24, `sqlglot_v2_parse` 1.28, `sqlglot_v2_transpile` 1.34, `argparse_subparsers` 1.36, `networkx_connected_components` 1.37, `pprint` 1.38, `networkx` 1.39, `pathlib` 1.42, `networkx_k_core` 1.43, `chameleon` 1.47, `django_template` 1.50, `docutils` 1.51, `argparse` 1.55, `regex_compile` 1.72, `sympy` 1.72, `sqlglot_v2_optimize` 1.75, `dulwich_log` 1.79, `sqlglot_v2` 1.80, `concurrent_imap` 1.81, `2to3` 1.93, `deepcopy` 1.95, `logging` 2.06, `genshi` 2.33, `typing_runtime_protocols` 2.35
- Work in CPython's C modules and the collector: `base64` 1.22, `json_dumps` 1.38, `regex_dna` 1.41, `regex_effbot` 1.78, `json_loads` 1.84, `gc_traversal` 1.85, `pickle` 1.91, `pickle_list` 1.94, `regex_v8` 2.03, `unpickle_list` 2.18, `unpickle` 2.19, `pickle_dict` 2.21, `telco` 2.42, `sqlite_synth` 3.30
- Start-up: `python_startup` 1.18, `python_startup_no_site` 1.50
- Different code on the two sides: `mako` 1.39, `yaml` 1.50, `sphinx` 1.57, `sqlalchemy_declarative` 2.42, `xml_etree` 3.50, `coverage` 7.81

## Start-up and memory

`orochi -I -S -c pass` takes about 16 ms, against 12 ms for CPython (medians
of 60 interleaved runs, 2026-12-16). An empty orochi process (`-c pass`)
peaks at about 33 MB of resident memory, against 15 MB for CPython
(2026-12-15).

The `orochi` command sets `GOGC=500` when the environment does not set
`GOGC`, so the heap can grow to about six times the live data. Programs that
allocate much run faster for it, at the cost of memory.

## Running them

    tools/fetch-cpython.sh
    go build -o .cache/bin/orochi ./cmd/orochi
    go run ./scripts/benchrunner -n 5

`benchrunner` takes `-orochi` and `-python` for the two executables and
`-out` for a Markdown copy of its table. For pyperformance, fetch the suite
and its dependencies with `tools/fetch-pyperformance.sh` and
`tools/fetch-pyperformance-deps.sh`, then run
`python3 -I scripts/pyperfrun/runner.py` with CPython 3.14
([its README](../scripts/pyperfrun/README.md) has the options).
