# orochi

orochi is a Python 3.14 interpreter written in pure Go. It needs no cgo and no
installed Python: the standard library is embedded in the binary. It follows
CPython 3.14.6 for the behavior of the language, the built-in types and error
messages, and much of its source is a direct translation of CPython's C files
into Go (the tokenizer, the parser, the symbol table, `_sqlite3`, `_decimal`,
`_lzma`, `_bz2` and others). It is meant to be
used in two ways: as a `python3`-style command, and as a library that Go
programs embed to run Python code and expose Go functions to it. It has a GIL,
and one interpreter can be open in a process at a time.

## Status

orochi is a work in progress. It is not a drop-in replacement for CPython, and
it does not load C extension modules (CPython's C API is a non-goal).

The pure-Python standard library runs unmodified. Compatibility is checked
by running CPython 3.14.6's own tests under orochi and by comparing orochi's
output with CPython's. Some results of CPython's test modules, each run as
`orochi -m unittest test.<name>` from the `Lib` directory of CPython's sources
(2026-12-16, darwin/arm64, tests counted by unittest):

| module | tests | result |
|---|---:|---|
| test_argparse | 1893 | OK |
| test_datetime | 1804 | OK, 29 skipped |
| test_pickle | 999 | OK, 78 skipped |
| test_unittest | 948 | 14 failures, 5 skipped (AsyncMock assertions, one command-line test) |
| test_decimal | 732 | OK, 10 skipped |
| test_sqlite3 | 508 | OK, 10 skipped (CPython: 6 skipped) |
| test_zipfile | 380 | OK, 36 skipped |
| test_functools | 325 | 2 failures (`test_lru_cache_weakrefable`), 3 skipped |
| test_re | 165 | OK, 13 skipped |
| test_hmac | 145 | OK, 31 skipped |
| test_str | 138 | OK, 8 skipped |
| test_dict | 120 | 1 failure, 10 skipped |
| test_hashlib | 82 | OK, 3 skipped |
| test_list | 68 | 1 failure (`test_free_after_iterating`), 2 skipped |
| test_faulthandler | 48 | OK, 9 skipped (CPython: 5 skipped) |

Most failures come from the difference in object lifetime described under
"Differences from CPython".

Development and testing happen on macOS on Apple silicon (darwin/arm64), where
the Go test suite (`go test ./...`) passed on 2026-12-16. orochi also builds
for linux/amd64, linux/arm64 and windows/amd64, but its tests have not been run
on those platforms yet, so expect problems there.

## Install and run

    go install github.com/i2y/orochi/cmd/orochi@latest

or, from a clone, `go build ./cmd/orochi`. The binary runs anywhere: it needs
no files outside itself. It is about 42 MB on darwin/arm64, of which about
6 MB is SQLite; build with `-tags orochi_nosqlite` to leave `_sqlite3` out.

The command takes the options of CPython's `python3` command, and
`orochi --help` prints them:

    orochi [option] ... [-c cmd | -m mod | file | -] [arg] ...

Supported options: `-b`/`-bb`, `-B`, `-c`, `-E`, `-h`, `-i`, `-I`, `-m`, `-O`/`-OO`,
`-P`, `-q`, `-s`, `-S`, `-u`, `-v`, `-V`, `-W`, `-x`, `-X`,
`--check-hash-based-pycs`, `--help-env`, `--help-xoptions` and `--help-all`.

With no file or `-c`, it reads a program from standard input, and starts an
interactive session when standard input is a terminal. Examples:

    orochi -c 'import sys; print(sys.version)'
    orochi script.py arg1 arg2
    orochi -m http.server

Three environment variables are specific to the command. `GOGC` is set to 500
when the environment does not set it (see Performance), and a value in the
environment overrides that. `OROCHI_CPUPROFILE=file` writes a Go CPU profile,
and `OROCHI_CPUPROFILE_HZ` sets its rate.

Compiled bytecode of the embedded standard library is cached in the user cache
directory (`os.UserCacheDir()` plus `/orochi`).

## Embedding in Go

The root package, `github.com/i2y/orochi`, creates interpreters, runs Python,
converts values between Go and Python, and lets Python call Go functions.
This program defines a host module with a Go function, calls it from Python,
and reads a result back:

    package main

    import (
        "context"
        "fmt"

        "github.com/i2y/orochi"
        "github.com/i2y/orochi/stdlib"
    )

    func main() {
        add := orochi.FuncOf("add", func(a, b int64) int64 { return a + b })
        host := orochi.NewModule("host", orochi.Members{"add": add})

        interp, err := orochi.New(orochi.Options{
            Stdlib:  stdlib.FS,
            Modules: []*orochi.Module{host},
        })
        if err != nil {
            panic(err)
        }
        defer interp.Close()

        err = interp.Run(context.Background(), func(t *orochi.Thread) error {
            err := t.Exec("import host, json\n" +
                "data = {'sum': host.add(40, 2), 'items': [1, 2]}")
            if err != nil {
                return err
            }
            obj, err := t.Eval("json.dumps(data)")
            if err != nil {
                return err
            }
            text, err := t.String(obj)
            if err != nil {
                return err
            }
            fmt.Println(text) // {"sum": 42, "items": [1, 2]}
            return nil
        })
        if err != nil {
            panic(err)
        }
    }

The main pieces:

- `orochi.New(Options)` opens an interpreter. The zero `Options` is isolated,
  as `python -I` is: no `PYTHON*` variables, an empty environment, and a module
  path that is exactly `Options.Path`. `Stdlib: stdlib.FS` gives it the
  embedded standard library. `Stdin`, `Stdout`, `Stderr`, `Args`, `Env`,
  `Modules` and `Site` configure the rest. Only one interpreter may be open in a
  process at a time; `New` fails while another is open.
- `Interpreter.Exec`, `Eval`, `Import`, `RunFile` and `RunModule` are shortcuts
  for single operations. `Interpreter.Run(ctx, func(*Thread) error)` takes the
  GIL for the duration of the function; a `Thread` has the operations that
  touch Python objects (`Eval`, `Exec`, `Attr`, `Call`, `CallMethod`, `Item`,
  `Iter`, `Repr`, `Str`, `Compare`, `Import` and so on).
- `Object` is a handle to a Python object. It is garbage collected, so it has
  no `Close`.
- `Thread.FromGo` and `Thread.ToGo` convert between Go values (numbers,
  strings, slices, maps, structs) and Python objects.
- `orochi.NewModule(name, Members{...})` makes a host module that Python
  imports as a built-in module. `orochi.FuncOf` wraps a Go function of ordinary
  Go types, and `orochi.Func` takes a function of `(*Thread, Args)` for full
  control, with `Args.Unpack` for argument parsing.
- Python exceptions come back as `*orochi.Exception`, which carries the type
  name, the message and the formatted traceback.
- A host function that blocks in Go calls `Thread.Detach(fn)` so that other
  Python threads run meanwhile.

Limits: `ctx` is checked when `Run` starts; cancelling it does not interrupt
Python code that is already running (see docs/go-api.md). Interpreters share
process-wide state, which is why only one is open at a time. More examples are
in `example_test.go`, and docs/go-api.md has the design.

## Performance

orochi has no JIT. Numbers below are ratios of orochi's time to CPython 3.14.6's
time (1.0 is equal, above 1.0 is slower), measured on an Apple M4 Max
(darwin/arm64) against CPython 3.14.6 from Homebrew, with the two
interpreters run alternately on the same machine.

- The 21 small programs in `bench/` (loops, calls, attributes, strings, dicts,
  generators, nbody, fannkuch, richards and others): geometric mean 0.62
  (`scripts/benchrunner -n 5`, two runs, 2026-12-16). orochi is faster on 19
  of them, from 0.33 (`10_global_builtin`) to 0.96; `14_try_except` (1.04 to
  1.07) and `18_fannkuch` (1.05) are slower. These are small, CPU-bound
  programs of the kind the interpreter loop was tuned on, so they show orochi
  at its best.
- pyperformance 1.14.0 (2026-12-16): the speed depends on what the program
  spends its time in. Small Python programs run at 1.17 of CPython's time, and
  6 of them are faster than CPython; Python applications and libraries run at
  1.60, and the programs whose work is in CPython's C modules at 1.92. Over the
  82 rows that run the same code on both, the geometric mean is 1.41. The
  groups are in the table below.
- Start-up: `orochi -I -S -c pass` takes about 16 ms against CPython's 12 ms
  (medians of 60 interleaved runs, 2026-12-16).
- Memory: the command sets `GOGC=500`, so the heap can grow to about six times
  the live data. This makes the `bench/` programs a little faster than Go's
  default (geometric mean 0.62 against 0.63 under `GOGC=100`, 2026-12-16), and
  the programs that allocate more gain more, at the cost of memory. Set `GOGC`
  yourself to change it. An empty orochi process uses about twice the memory of
  CPython's (33 MB against 15 MB, 2026-12-15).
- In micro-benchmarks, the operations furthest from CPython are calls with `**kwargs` (about
  3x), creating small tuples (2.2x), instance attribute loads and stores (2.0
  to 2.7x), and methods on instances with a real `__dict__` (3.3x); allocation
  in Go costs more than CPython's free lists.

### bench/ by program

`go run ./scripts/benchrunner -n 5`, run twice on 2026-12-16. Each program
measures its own work (after start-up) in milliseconds; benchrunner keeps the
best of five runs of each interpreter, alternating, and the table gives the
mean of the two runs' best times.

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

### pyperformance by kind of program

pyperformance 1.14.0, run through `scripts/pyperfrun` on 2026-12-16: 99 rows
selected, 88 ran on both implementations, each three times, alternating. The
machine was busy, so single rows are noisy. The groups are by where a program
spends its time:

| group | rows | geometric mean | faster than CPython | examples (orochi/CPython) |
|---|---:|---:|---:|---|
| Small Python programs | 24 | 1.17 | 6 | `pidigits` 0.40, `nbody` 0.68, `richards` 0.77, `spectral_norm` 0.78, `float` 1.06, `go` 1.07, `chaos` 1.15, `raytrace` 1.20, `generators` 1.74 |
| asyncio | 17 | 1.20 | 2 | `async_tree_cpu_io_mixed` 0.93, `async_tree_io` 1.08, `async_tree` 1.22, `async_generators` 1.80 |
| Python applications and libraries | 25 | 1.60 | 0 | `tomli_loads` 1.21, `html5lib` 1.24, `networkx` 1.39, `django_template` 1.50, `docutils` 1.51, `sympy` 1.72, `genshi` 2.33 |
| Work in CPython's C modules, which orochi has as Go translations (`_pickle`, `_json`, `_sre`, `_decimal`, `_sqlite3`, `binascii`), and the collector (`gc_traversal`) | 14 | 1.92 | 0 | `base64` 1.22, `json_dumps` 1.38, `regex_dna` 1.41, `json_loads` 1.84, `pickle` 1.91, `regex_v8` 2.03, `telco` 2.42, `sqlite_synth` 3.30 |
| Start-up | 2 | 1.33 | 0 | `python_startup` 1.18, `python_startup_no_site` 1.50 |
| Different code on the two sides: extension modules that only CPython loads (`coverage`, `sqlalchemy_declarative`, `sphinx`, `yaml`, `mako`), and `xml_etree`, which CPython runs on its C `_elementtree` | 6 | 2.45 | 0 | `mako` 1.39, `yaml` 1.50, `xml_etree` 3.50, `coverage` 7.81 |

<details>
<summary>Every row by group (orochi/CPython)</summary>

- Small Python programs: `pidigits` 0.40, `nbody` 0.68, `richards` 0.77, `spectral_norm` 0.78, `richards_super` 0.80, `unpack_sequence` 0.83, `float` 1.06, `go` 1.07, `fannkuch` 1.08, `pyflate` 1.09, `chaos` 1.15, `raytrace` 1.20, `hexiom` 1.27, `deltablue` 1.31, `nqueens` 1.43, `bpe_tokeniser` 1.49, `meteor_contest` 1.53, `unpickle_pure_python` 1.57, `comprehensions` 1.58, `pickle_pure_python` 1.59, `mdp` 1.62, `generators` 1.74, `scimark` 1.78, `coroutines` 1.92
- asyncio: `async_tree_cpu_io_mixed` 0.93, `async_tree_cpu_io_mixed_tg` 0.98, `async_tree_eager_io_tg` 1.04, `async_tree_eager_cpu_io_mixed_tg` 1.05, `async_tree_io` 1.08, `async_tree_io_tg` 1.08, `async_tree_memoization` 1.08, `async_tree_eager_cpu_io_mixed` 1.10, `async_tree_eager_io` 1.10, `async_tree_memoization_tg` 1.15, `async_tree_eager_tg` 1.20, `async_tree` 1.22, `async_tree_eager_memoization_tg` 1.30, `async_tree_tg` 1.31, `async_tree_eager_memoization` 1.40, `async_generators` 1.80, `async_tree_eager` 2.02
- Python applications and libraries: `tomli_loads` 1.21, `html5lib` 1.24, `sqlglot_v2_parse` 1.28, `sqlglot_v2_transpile` 1.34, `argparse_subparsers` 1.36, `networkx_connected_components` 1.37, `pprint` 1.38, `networkx` 1.39, `pathlib` 1.42, `networkx_k_core` 1.43, `chameleon` 1.47, `django_template` 1.50, `docutils` 1.51, `argparse` 1.55, `regex_compile` 1.72, `sympy` 1.72, `sqlglot_v2_optimize` 1.75, `dulwich_log` 1.79, `sqlglot_v2` 1.80, `concurrent_imap` 1.81, `2to3` 1.93, `deepcopy` 1.95, `logging` 2.06, `genshi` 2.33, `typing_runtime_protocols` 2.35
- Work in CPython's C modules and the collector: `base64` 1.22, `json_dumps` 1.38, `regex_dna` 1.41, `regex_effbot` 1.78, `json_loads` 1.84, `gc_traversal` 1.85, `pickle` 1.91, `pickle_list` 1.94, `regex_v8` 2.03, `unpickle_list` 2.18, `unpickle` 2.19, `pickle_dict` 2.21, `telco` 2.42, `sqlite_synth` 3.30
- Start-up: `python_startup` 1.18, `python_startup_no_site` 1.50
- Different code on the two sides: `mako` 1.39, `yaml` 1.50, `sphinx` 1.57, `sqlalchemy_declarative` 2.42, `xml_etree` 3.50, `coverage` 7.81

</details>

The geometric mean of all 88 rows is 1.47, and of the 66 rows of Python code
(the first three groups) 1.32. Of the 11 rows that failed, 5 need `_ssl`, one
`_ctypes`, one a C extension (`dask`'s psutil), one a dependency that could not
be installed, and `gc_collect` relies on CPython's collection of cycles with
finalizers; two failed on CPython too. The run predates the last change to
integer and float arithmetic, which made `bench/17_spectral_norm` 27% faster.

The harnesses are `go run ./scripts/benchrunner` (for `bench/`) and
`scripts/pyperfrun/runner.py` (for pyperformance; see its README.md).

## Missing modules

These modules of CPython 3.14 are not available:

- `ctypes` (`_ctypes`)
- `curses` (`_curses`)
- `readline`
- `tkinter`
- `tracemalloc` (`_tracemalloc`)
- `ssl` (`_ssl`; in progress, not in this release)
- `cProfile` (`_lsprof`); `profile` works
- the subinterpreter modules (`_interpreters`, `_interpqueues`,
  `_interpchannels`)
- `compression.zstd` (`_zstd`)
- `_dbm` (so `dbm.gnu` and `dbm.ndbm`), `syslog`, `_uuid`, `_remote_debugging`
- `_locale`: `locale` falls back to its C-locale emulation
- `idlelib` and `turtledemo` are not embedded

These accelerator modules are absent, and the pure-Python fallbacks are used:
`_datetime`, `_elementtree`, `_zoneinfo`.

`sqlite3` is included. It is CPython's `Modules/_sqlite` translated to Go over
modernc.org/sqlite (SQLite 3.54.1). Loadable extensions and FTS3/FTS4 are not
available.

## Differences from CPython

- **Garbage collection.** Go's collector manages memory; there is no reference
  counting. An object is not freed when its last reference goes, and
  `__del__` methods, weakref callbacks and file closing do not run at that
  moment. A finalizer runs when Go has found the object unreachable and a
  thread next reaches a safe point, or at `gc.collect()`, which runs Go's
  collector and then the pending finalizers. `del x` alone runs nothing. At
  exit, every live object that has a finalizer is finalized. Code that relies
  on prompt closing of files or on the order of `__del__` calls (for example
  `open(...).read()` in a loop) should use `with` and explicit `close()`.
- **Cycles with finalizers.** An object that has a finalizer and is part of a
  reference cycle is never freed by Go. Its finalizer runs at exit and its
  memory stays until then. `gc.garbage` stays empty and `gc.collect()` returns
  0. CPython's tests of such cycles (test_finalization, parts of test_gc)
  fail for this reason.
- **Bytecode.** orochi compiles to its own register bytecode. `dis` shows
  orochi's instructions, `co_code` is not CPython's, and the `.pyc` magic
  number is orochi's own (compiled files are not shared with CPython).
- **No C extensions.** Modules with a C API (`.so` files, NumPy and the like)
  cannot be loaded. The C modules of the standard library are Go translations
  built into the binary.
- **Threads.** A GIL serializes Python code, as in CPython.
- **Not implemented.** The modules listed above, and some `sys` facilities
  (for example `sys._settraceallthreads`).
- **Asyncio.** Futures and tasks are not finalizers, so
  `Task was destroyed but it is pending!` is not reported, and
  `coroutine ... was never awaited` is reported only for some coroutines
  (DESIGN.md, Finalization).

## Building from source and testing

    git clone https://github.com/i2y/orochi
    cd orochi
    go build ./cmd/orochi

The Go version is 1.27 (see `go.mod`). The build needs nothing outside the
repository. The tests and the code generators also read CPython's sources,
which `tools/fetch-cpython.sh` downloads (CPython 3.14.6, checked against a
SHA-256) into `third_party/cpython-src`. Differential tests compare orochi with a
CPython 3.14 binary: `$OROCHI_CPYTHON`, else `/opt/homebrew/bin/python3`, else
`python3` on `PATH`. They skip when none is found.

    tools/fetch-cpython.sh
    go test ./...

On an Apple M4 Max, `internal/vm` takes about six minutes and the other
packages under a minute each. `tools/fetch-pyperformance.sh` and
`tools/fetch-pyperformance-deps.sh` fetch what the pyperformance harness
needs. The generated files (the parser, the frozen modules and the embedded standard
library) are checked in; the generators are under `tools/`.

DESIGN.md describes the architecture (the pipeline from tokenizer to bytecode
interpreter, values and objects, execution, finalization, imports, the embedding
API and testing).

## License

orochi is released under the MIT License (see LICENSE).

Much of orochi is translated from CPython's C sources, and the binary embeds
CPython's standard library; those parts remain under the Python Software
Foundation License Version 2. THIRD_PARTY_NOTICES.md lists them and the other
third-party code orochi contains or links, with their licenses.
