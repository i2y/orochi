# Other Python interpreters

orochi is one of many implementations of Python, and one of several that a
Go program can use. This page compares them: what each one runs, how a Go
program uses it, what it offers for code you do not trust, and, for those
measured here, how fast it is. The facts come from each project's
documentation, linked from its name, and from runs on 2026-12-20. The
versions are those of that day.

## At a glance

| | Written in | Python | From Go | License |
|---|---|---|---|---|
| [CPython](https://www.python.org/) 3.14 | C | 3.14, the reference | with cgo, or as a separate process[^cpython-go] | PSF License |
| **orochi** v0.10.1 | Go | 3.14 (CPython 3.14.6) | a Go package, without cgo | MIT |
| [go-python](https://github.com/goccy/go-python) v0.4.0 | C: CPython 3.14.6, compiled to WebAssembly and then to Go | 3.14 | a Go package, without cgo | MIT, and CPython's PSF License |
| [gpython](https://github.com/go-python/gpython) v0.2.0 | Go | part of 3.4 | a Go package, without cgo | BSD-3-Clause |
| [RustPython](https://github.com/RustPython/RustPython) 0.6.1[^rustpython] | Rust | 3.15, not complete | as a separate process | MIT |
| [PyPy](https://pypy.org/) 8.1.1 | RPython | 3.12 and 2.7 | as a separate process | MIT |
| [GraalPy](https://github.com/oracle/graalpython) 25.6.5 | Java, on GraalVM | 3.13 | as a separate process; it embeds in Java programs | UPL-1.0 |
| [MicroPython](https://github.com/micropython/micropython) 1.29.0 | C | the syntax of 3.4, and some later features | with cgo, through its `embed` port | MIT |
| [Monty](https://github.com/pydantic/monty) 1.7.0 | Rust | a subset of 3.15 | [gomonty](https://github.com/ewhauser/gomonty), an experimental community package that loads Monty's shared library without cgo | MIT |
| [Starlark](https://github.com/google/starlark-go)[^starlark] | Go | a dialect of Python | a Go package, without cgo | BSD-3-Clause |

[^cpython-go]: With cgo, through a binding of CPython's C API such as [tliron/py4go](https://github.com/tliron/py4go); the older [go-python/cpy3](https://github.com/go-python/cpy3) supports Python 3.7 only. As a separate process, [kluctl/go-embed-python](https://github.com/kluctl/go-embed-python) embeds a CPython distribution in the Go binary and runs it.
[^rustpython]: RustPython has no release on GitHub. This is its nightly build of 2026-12-14, which reports version 0.6.1.
[^starlark]: starlark-go, the implementation of Starlark in Go. It has no releases; its last change was on 2026-12-16.

## What runs

| | Standard library | C extension modules | Threads |
|---|---|---|---|
| CPython | all of it | yes | yes; a free-threaded build, without the GIL, is optional |
| **orochi** | CPython's, with its C modules translated to Go; no `ctypes`, `readline`, `curses` or `tkinter` | no | yes, with a GIL for each interpreter |
| go-python | CPython's, built for WASI, without `ssl`, `sqlite3`, `zlib`, `gzip`, `bz2`, `lzma`, `ctypes` or `zoneinfo`[^probe] | no: its C modules are built in | no: a thread cannot start[^probe] |
| gpython | `builtins`, `marshal`, `math`, `time` and `sys`; no f-strings and no `str.format`[^probe] | no | no `threading` module[^probe] |
| RustPython | most of CPython's, with Rust versions of its C modules[^probe] | a minimal layer of CPython's C API, in development | yes[^probe] |
| PyPy | almost all of it | yes, through its emulation of the C API, which is slower than CPython | yes, with a GIL |
| GraalPy | most of it; about 85% of CPython's tests pass | experimental | yes, with a GIL |
| MicroPython | a small subset, in smaller versions | its own C modules, not CPython's | on some ports (`_thread`) |
| Monty | about 30 modules, such as `json`, `re`, `datetime` and `collections`; no `enum`, `contextlib`, `struct` or `logging`, no third-party packages, and no generators in 1.7.0 (the betas of 1.8.0 have them) | no | no |
| Starlark | none: a few built-in functions, and what the host program adds; no classes or exceptions, and no `while` or recursion unless the host allows them | no | Starlark threads run in parallel |

[^probe]: From running a program that imports these modules and starts a thread, on 2026-12-20.

## Code you do not trust

| | Sandbox | Time limit | Memory limit |
|---|---|---|---|
| CPython | none; audit hooks report what code does, but are not a sandbox | none | none |
| **orochi** | [`Options.Sandbox`](../guide/safety.md#the-sandbox) allows reading and writing under given paths, connections to given hosts and starting programs; the rest raises `PermissionError`. Audit hooks can veto events | a `context.Context`, or a budget of steps that stops the code at the same step every time | for the whole process; for one session in a [child process](../guide/agents.md#a-process-for-each-session), which the operating system confines too |
| go-python | none of the host's by default: files, the environment, the standard streams, name lookups, connections and starting programs are granted one by one | a `context.Context` | for each instance (`MaxMemoryBytes`) |
| PyPy | a prototype, which needs a build of its own | not documented | not documented |
| GraalPy | GraalVM's polyglot sandbox, in Java programs | not documented | not documented |
| Monty | no files, environment or network: only the host's functions and mounts | for each call and for each turn | for each session (`max_memory`) |
| Starlark | no input or output of its own: only what the host gives it | a step limit (`SetMaxExecutionSteps`), and `Thread.Cancel` | none: its documentation says there is no way to bound it |

gpython, RustPython and MicroPython document none of these controls. For
them, as for CPython, the way to contain code is a separate process under
the operating system's limits. That is also the advice for orochi when the
code may be hostile: see [what its controls do not
cover](../guide/safety.md#what-these-controls-do-not-cover).

## Parallelism, compilation and WebAssembly

| | Several interpreters in one process | Compilation | WebAssembly |
|---|---|---|---|
| CPython | yes, with `concurrent.interpreters`, in parallel: each has its own GIL | an experimental JIT | WASI, and Emscripten for browsers |
| **orochi** | yes, from Go or with `concurrent.interpreters`, in parallel: each has its own GIL | [`orochi-compile`](../guide/compile.md) translates the functions of a program to Go ahead of time | no |
| go-python | yes, concurrently: each instance has its own WebAssembly memory | no | programs that embed it build for `GOOS=wasip1` |
| gpython | yes, concurrently ("multi-context") | not documented | not documented |
| RustPython | not documented | an experimental JIT | WASI, and browsers |
| PyPy | not documented | a tracing JIT | not documented |
| GraalPy | several contexts in one JVM | GraalVM's JIT | not documented |
| MicroPython | not documented | native code for chosen functions (`@micropython.native`, `@micropython.viper`) | Emscripten, for browsers and Node.js |
| Monty | not documented | not documented | browsers and Node.js |
| Starlark | Starlark threads run in parallel | not documented | not documented |

## Speed

Measured as described [below](#how-it-was-measured). The times of `bench/`
are divided by CPython's, so lower is faster, and their means are
geometric; each program's time is in the table under the summary.

| | `bench/`, against CPython | Start-up | Memory |
|---|---|---|---|
| CPython 3.14.6 | 1 | a process: 12.0 ms | a process: 14 MiB |
| **orochi** v0.10.1 | 0.60, from 0.33 to 1.09 | a process: 12.4 ms; in a Go program, `New` takes 4.5 ms, and the first 7.2 ms | a process: 33.5 MiB; in a Go program, an interpreter holds 4.6 MiB of heap[^orochi-memory] |
| go-python v0.4.0 | 3.17, from 2.23 to 3.70 | in a Go program, `New` takes 9.4 ms, and the first 42 ms | in a Go program, an instance holds 38 MiB of heap |
| RustPython 0.6.1 | 3.22, from 2.10 to 4.90 | a process: 23.2 ms | a process: 33 MiB |
| Monty 1.7.0 | 1.49, from 0.52 to 4.05, over the 19 programs it runs[^monty-bench] | a session from a running pool: 0.06 ms | not measured |
| gpython v0.2.0 | not compared: it has no f-strings, which every program of `bench/` uses | not measured | not measured |
| Starlark | not compared: it is not Python | not measured | not measured |
| PyPy, GraalPy, MicroPython | not measured | not measured | not measured |

[^orochi-memory]: orochi's memory is that of v0.10.3, measured the same day. With v0.10.1, a process took 34 MiB and an interpreter 5.4 MiB.

[^monty-bench]: Monty 1.7.0 does not run `13_generators`, which uses `yield`, nor `14_try_except`, which raises `ValueError(i)` with an integer: its exceptions take one string argument or none.

After importing and using `json`, `re` and `collections`, an interpreter
holds 7.0 MiB of heap with orochi v0.10.3 and 52 MiB with go-python. Ten of
them in one Go program take 115 MiB and 393 MiB of resident memory at their
peak.
A Go program that runs `print('hello')` is 57 MB with orochi and 37 MB with
go-python, or 45 MB and 33 MB when built with `-ldflags='-s -w'`.

??? note "Each program"
    The best of 9 runs on CPython, in milliseconds, and each interpreter's
    best time divided by it. The last two rows are the programs that
    go-python's README times.

    | Program | CPython (ms) | orochi | go-python | RustPython | Monty |
    |---|---:|---:|---:|---:|---:|
    | `01_loop_arithmetic` | 219.1 | 0.38 | 3.70 | 2.25 | 0.52 |
    | `02_function_calls` | 69.4 | 0.42 | 3.22 | 2.72 | 0.95 |
    | `03_fib` | 34.4 | 0.79 | 2.62 | 4.89 | 2.05 |
    | `04_object_attr` | 110.2 | 0.69 | 3.14 | 2.78 | 1.76 |
    | `05_dict_update` | 58.3 | 0.50 | 3.42 | 2.36 | 0.96 |
    | `06_instance_method` | 53.9 | 0.81 | 3.33 | 3.57 | 2.39 |
    | `07_dict_iter` | 39.9 | 0.37 | 3.42 | 3.21 | 0.62 |
    | `08_str_ops` | 14.9 | 0.94 | 3.39 | 3.06 | 1.22 |
    | `09_method_calls` | 74.6 | 0.47 | 3.33 | 2.95 | 1.81 |
    | `10_global_builtin` | 80.0 | 0.33 | 3.60 | 3.25 | 0.65 |
    | `11_list_ops` | 93.7 | 0.36 | 3.55 | 2.10 | 0.58 |
    | `12_closures` | 86.3 | 0.53 | 3.32 | 3.54 | 1.45 |
    | `13_generators` | 40.5 | 0.43 | 3.55 | 2.94 | does not run |
    | `14_try_except` | 36.8 | 1.01 | 3.62 | 3.33 | does not run |
    | `15_str_concat_format` | 39.6 | 0.75 | 3.52 | 2.78 | 1.59 |
    | `16_nbody` | 45.7 | 0.61 | 2.78 | 4.07 | 2.69 |
    | `17_spectral_norm` | 79.6 | 0.53 | 2.90 | 3.36 | 1.41 |
    | `18_fannkuch` | 173.1 | 1.09 | 2.61 | 3.87 | 2.80 |
    | `19_float` | 25.4 | 0.79 | 2.92 | 3.79 | 2.81 |
    | `20_chaos` | 27.2 | 0.65 | 2.90 | 3.51 | 3.29 |
    | `21_richards` | 168.3 | 0.90 | 2.23 | 4.90 | 4.05 |
    | fib(28) | 18.4 | 0.82 | 2.64 | 4.91 | 2.11 |
    | sum(range(200000)) | 0.71 | 0.72 | 9.29 | 2.60 | 3.37 |

## How it was measured

On an Apple M4 Max with macOS 27.0.1, on 2026-12-20, with the versions in
the first table and CPython 3.14.6 from Homebrew:

- **`bench/`**: each program ran 9 times on each interpreter, the
  interpreters taking turns, and the best time counts, as on the
  [Performance](../benchmarks.md#bench) page. Each program times its own
  work and prints it, so start-up is not counted. CPython and orochi ran
  `-I program.py`, and RustPython `-s program.py`. go-python ran each program
  in an instance of its own, in a Go program, and Monty in a session of
  `pydantic-monty` 1.7.0 run from CPython.
- **A process**: the median of 60 runs of `-S -c pass` that take turns
  (with `-I` for CPython and orochi, `-s` for RustPython), and the median of
  the peak resident memory of 10 runs of `-c pass`.
- **In a Go program**: `New` and `Close`, medians of 50 cycles, four times
  over. orochi's interpreters import `site` here (`Options.Site`), as
  go-python's instances do. The heap is Go's, after two collections.
- **Monty's sessions**: the median of 51 sessions checked out of a running
  pool, each running `x = 1`.
- **Size**: a Go program that runs `print('hello')`, built with Go 1.27.
