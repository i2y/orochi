# Other Python interpreters

orochi is one of many implementations of Python, and one of several that a
Go program can use. CPython is the reference for all of them: it defines the
language, and orochi is built on its source, its standard library and its
tests. This page compares the implementations: what each one runs, how a Go
program uses it, what it offers for code you do not trust, and, for those
measured here, how fast it is. The facts come from each project's
documentation, linked from its name, and from runs on 2026-12-24. The versions
are those of that day.

## At a glance

| | Written in | Python | From Go | License |
|---|---|---|---|---|
| [CPython](https://www.python.org/) 3.15 | C | 3.15, the reference | with cgo, or as a separate process[^cpython-go] | PSF License |
| **orochi** v0.14.0 | Go | 3.15 (CPython 3.15.3)[^orochi-314] | a Go package, without cgo | MIT, and CPython's PSF License |
| [go-python](https://github.com/goccy/go-python) v0.4.0 | C: CPython 3.14.6, compiled to WebAssembly and then to Go | 3.14 | a Go package, without cgo | MIT, and CPython's PSF License |
| [gpython](https://github.com/go-python/gpython) v0.2.0 | Go | part of 3.4 | a Go package, without cgo | BSD-3-Clause |
| [RustPython](https://github.com/RustPython/RustPython) 0.6.1[^rustpython] | Rust | 3.15, not complete | as a separate process | MIT |
| [PyPy](https://pypy.org/) 8.1.1 | RPython | 3.12 and 2.7 | as a separate process | MIT |
| [GraalPy](https://github.com/oracle/graalpython) 25.6.5 | Java, on GraalVM | 3.13 | as a separate process; it embeds in Java programs | UPL-1.0 |
| [MicroPython](https://github.com/micropython/micropython) 1.29.0 | C | the syntax of 3.4, and some later features | with cgo, through its `embed` port | MIT |
| [Monty](https://github.com/pydantic/monty) 1.7.0 | Rust | a subset of 3.15 | [gomonty](https://github.com/ewhauser/gomonty), an experimental community package that loads Monty's shared library without cgo | MIT |
| [Starlark](https://github.com/google/starlark-go)[^starlark] | Go | a dialect of Python | a Go package, without cgo | BSD-3-Clause |

[^cpython-go]: With cgo, through a binding of CPython's C API such as [tliron/py4go](https://github.com/tliron/py4go); the older [go-python/cpy3](https://github.com/go-python/cpy3) supports Python 3.7 only. As a separate process, [kluctl/go-embed-python](https://github.com/kluctl/go-embed-python) embeds a CPython distribution in the Go binary and runs it.
[^orochi-314]: The versions v0.10.x of orochi run Python 3.14 and go on with repairs: see [Python 3.15](../guide/python315.md).
[^rustpython]: RustPython has no release on GitHub. This is its nightly build of 2026-12-14, which reports version 0.6.1.
[^starlark]: starlark-go, the implementation of Starlark in Go. It has no releases; its last change was on 2026-12-21.

## What runs

| | Standard library | C extension modules | Threads |
|---|---|---|---|
| CPython | all of it | yes | yes; a free-threaded build, without the GIL, is optional |
| **orochi** | CPython's, with its C modules translated to Go; no `ctypes`, `readline`, `curses` or `tkinter` | no; the compiled parts of [some packages](../guide/packages.md#compiled-packages-that-work) are built in, translated to Go: pydantic-core, asyncpg, greenlet and a part of cryptography | yes, with a GIL for each interpreter |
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
| **orochi** | [`Options.Sandbox`](../guide/safety.md#the-sandbox) allows reading and writing under given paths, connections to given hosts and starting programs; the rest raises `PermissionError`. Audit hooks can veto events | a `context.Context`, or a budget of steps that stops the code at the same step every time | for the whole process; for one session in a [child process](../guide/agents.md#a-process-for-each-session), which the operating system confines too |
| go-python | none of the host's by default: files, the environment, the standard streams, name lookups, connections and starting programs are granted one by one | a `context.Context` | for each instance (`MaxMemoryBytes`) |
| PyPy | a prototype, which needs a build of its own | not documented | not documented |
| GraalPy | GraalVM's polyglot sandbox, in Java programs | not documented | not documented |
| Monty | no files, environment or network: only the host's functions and mounts | for each call and for each turn | for each session (`max_memory`) |
| Starlark | no input or output of its own: only what the host gives it | a step limit (`SetMaxExecutionSteps`), and `Thread.Cancel` | none: its documentation says there is no way to bound it |

For the others, the way to contain code is a separate process under the
operating system's limits. That is also the advice for orochi when the code
may be hostile: see [what its controls do not
cover](../guide/safety.md#what-these-controls-do-not-cover).

## Parallelism, compilation and WebAssembly

| | Several interpreters in one process | Compilation | WebAssembly |
|---|---|---|---|
| CPython | yes, with `concurrent.interpreters`, in parallel: each has its own GIL | an experimental JIT | WASI, and Emscripten for browsers |
| **orochi** | yes, from Go or with `concurrent.interpreters`, in parallel: each has its own GIL | [`orochi-compile`](../guide/compile.md) translates the functions and loops of a program to Go ahead of time, and builds one executable | no |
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
| CPython 3.15.3 | 1 | a process: 8.2 ms | a process: 13.5 MiB |
| **orochi** v0.14.0 | 0.59, from 0.35 to 1.07 | a process: 10.8 ms; in a Go program, `New` takes 3.7 ms, and the first 5.6 ms | a process: 31.9 MiB; in a Go program, an interpreter holds 2.8 MiB of heap |
| go-python v0.4.0 | 3.72, from 2.75 to 4.46 | in a Go program, `New` takes 9.2 ms, and the first 42 ms | in a Go program, an instance holds 38 MiB of heap |
| RustPython 0.6.1 | 3.82, from 2.36 to 7.20 | a process: 22.5 ms | a process: 33.1 MiB |
| Monty 1.7.0 | 1.77, from 0.62 to 5.07, over the 19 programs it runs[^monty-bench] | a session from a running pool: 0.06 ms | not measured |
| gpython v0.2.0 | not compared: it has no f-strings, which every program of `bench/` uses | not measured | not measured |
| Starlark | not compared: it is not Python | not measured | not measured |
| PyPy, GraalPy, MicroPython | not measured | not measured | not measured |

[^monty-bench]: Monty 1.7.0 does not run `13_generators`, which uses `yield`, nor `14_try_except`, which raises `ValueError(i)` with an integer: its exceptions take one string argument or none.

After importing and using `json`, `re` and `collections`, an interpreter
holds 4.8 MiB of heap with orochi and 52 MiB with go-python. Ten of
them in one Go program take 82 MiB and 406 MiB of resident memory at their
peak.
A Go program that runs `print('hello')` is 64.5 MB with orochi and 36.8 MB with
go-python, or 50.3 MB and 33.1 MB when built with `-ldflags='-s -w'`.

??? note "Each program"
    The best of 9 runs on CPython, in milliseconds, and each interpreter's
    best time divided by it. The last two rows are the programs that
    go-python's README times.

    | Program | CPython (ms) | orochi | go-python | RustPython | Monty |
    |---|---:|---:|---:|---:|---:|
    | `01_loop_arithmetic` | 191.6 | 0.42 | 4.35 | 2.67 | 0.62 |
    | `02_function_calls` | 56.5 | 0.45 | 4.09 | 3.46 | 1.21 |
    | `03_fib` | 24.3 | 0.81 | 3.78 | 7.20 | 3.00 |
    | `04_object_attr` | 98.1 | 0.62 | 3.60 | 3.23 | 2.04 |
    | `05_dict_update` | 46.1 | 0.60 | 4.46 | 3.08 | 1.26 |
    | `06_instance_method` | 47.8 | 0.71 | 3.89 | 4.15 | 2.77 |
    | `07_dict_iter` | 38.0 | 0.35 | 3.62 | 3.49 | 0.67 |
    | `08_str_ops` | 13.1 | 0.92 | 3.98 | 3.63 | 1.40 |
    | `09_method_calls` | 64.2 | 0.44 | 3.96 | 3.56 | 2.18 |
    | `10_global_builtin` | 65.5 | 0.38 | 4.39 | 4.10 | 0.82 |
    | `11_list_ops` | 86.8 | 0.36 | 3.70 | 2.36 | 0.63 |
    | `12_closures` | 75.4 | 0.46 | 3.90 | 4.20 | 1.70 |
    | `13_generators` | 38.8 | 0.45 | 3.81 | 3.15 | does not run |
    | `14_try_except` | 33.3 | 1.07 | 4.01 | 3.80 | does not run |
    | `15_str_concat_format` | 33.1 | 0.77 | 4.34 | 3.42 | 1.98 |
    | `16_nbody` | 39.5 | 0.72 | 3.31 | 4.85 | 3.21 |
    | `17_spectral_norm` | 66.5 | 0.53 | 3.60 | 4.13 | 1.74 |
    | `18_fannkuch` | 170.8 | 1.04 | 2.75 | 4.04 | 2.93 |
    | `19_float` | 23.8 | 0.61 | 3.17 | 4.15 | 3.10 |
    | `20_chaos` | 25.4 | 0.61 | 3.19 | 3.90 | 3.62 |
    | `21_richards` | 138.0 | 0.69 | 2.81 | 6.19 | 5.07 |
    | fib(28) | 13.1 | 0.86 | 3.80 | 7.64 | 2.98 |
    | sum(range(200000)) | 0.80 | 0.73 | 8.40 | 2.37 | 2.95 |

## How it was measured

On an Apple M4 Max with macOS 27.0.1, on 2026-12-24, with the versions in the
first table and CPython 3.15.3, built from its source with profile-guided and
link-time optimization:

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
