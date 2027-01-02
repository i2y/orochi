<h1>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.svg">
  <img alt="orochi" src="docs/images/logo-light.svg" width="360">
</picture>
</h1>

[![Go Reference](https://pkg.go.dev/badge/github.com/i2y/orochi.svg)](https://pkg.go.dev/github.com/i2y/orochi)
[![Documentation](https://img.shields.io/badge/docs-i2y.github.io%2Forochi-blue)](https://i2y.github.io/orochi/)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/gopher-wave-dark.svg">
  <img alt="A gopher in a blue and yellow knitted hat waves" src="docs/images/gopher-wave.svg" width="150" align="right">
</picture>

orochi is Python 3.15 in pure Go. It comes with a sandbox, a compiler and a
package for Go programs:

- **A sandbox**: code that you do not trust gets no file, network host or
  process that you did not allow, and stops after the time, the steps or the
  memory that you give it. `orochi --allow-net db:5432 app.py` runs a whole
  program so, with its packages, and `orochi.bundle` and `orochi-compile` build
  these permissions into an executable.
- **A compiler**: `orochi-compile` translates the functions and loops of a
  Python program to Go and builds one executable that needs no Python. The
  program needs no type annotations and no changes.
- **A Go package**: a Go program runs Python inside its own process. Go calls
  Python and Python calls Go, without cgo, and async Python code can `await` a
  Go function.

The `orochi` command runs Python programs as `python3` does. It needs no
installed Python: the standard library is embedded in the binary.

orochi builds on the work of the people who make CPython. It follows CPython
3.15.3 for the behavior of the language, the built-in types and the error
messages, much of its source is a direct translation of CPython's C files into
Go, and the standard library is CPython's own. The interpreter has a register
bytecode of its own and no JIT. The Go API is unstable. See [Status](#status).

Web applications with FastAPI or Django run on it, and SQLAlchemy and SQLObject
with PostgreSQL, MySQL and SQLite: the compiled parts of Pydantic, asyncpg,
greenlet, rpds-py and, as far as they need it, cryptography are built in, and
pure-Python packages install with pip.

The documentation is at https://i2y.github.io/orochi/: how to install, embed
and compile, guides to running untrusted code, code from AI agents, web
applications and databases, and the reference of the Go API. For AI agents,
[orochi-codemode](https://github.com/i2y/orochi-codemode) gives code mode to
Eino, ADK Go, Genkit Go and four more: the model writes one Python program that
calls the tools of the agent, and orochi runs it in the sandbox.

    go install github.com/i2y/orochi/cmd/orochi@latest    # or: pip install orochi-sandbox
    orochi app.py                   # run a program
    orochi --sandbox app.py         # with no file, host or secret but its own
    orochi -m orochi.bundle -o app app.py    # make one executable of it, without Go

    go install github.com/i2y/orochi/cmd/orochi-compile@latest
    orochi-compile -o app app.py    # compile it to an executable
    ./app

    go install github.com/i2y/orochi/cmd/orochi-build@latest
    orochi-build -with ./fastgeo -o orochi-geo    # orochi with an extension module in Go

From Python, the package `orochi-sandbox` ([python/](python/README.md)) runs code
that you do not trust, such as that of an AI agent, in the sandbox:

```python
import orochi_sandbox

orochi_sandbox.run("sum(range(10))").value    # 45
```

From Go, this program defines a module of Go functions, runs Python that calls
it, and reads a result back:

```go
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
```

## Performance

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/bench-dark.svg">
  <img alt="Bar chart of orochi's time divided by CPython's for the 21 bench/ programs, from 0.35 for 07_dict_iter to 1.08 for 14_try_except; geometric mean 0.58. docs/benchmarks.md has every value." src="docs/images/bench-light.svg" width="760">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/pyperformance-dark.svg">
  <img alt="Dot plot of orochi's time divided by CPython's for 91 pyperformance benchmarks in six groups, each group with its geometric mean: small Python programs 0.82, asyncio 0.86, Python applications and libraries 1.10, work in C modules 0.98, start-up 1.52, different code on the two sides 1.21. docs/benchmarks.md has every value." src="docs/images/pyperformance-light.svg" width="760">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/compiled-dark.svg">
  <img alt="Dot plot of the 44 programs of bench/compiled/plain on a log scale: the time in orochi's interpreter and the time compiled with orochi-compile, each divided by CPython's. Compiled, from 0.016 for loop arithmetic to 0.84 for sets; in the interpreter, from 0.33 to 1.1. docs/benchmarks.md has every value." src="docs/images/compiled-light.svg" width="760">
</picture>

Each value is orochi's time divided by CPython 3.15.3's on the same machine.
Lower is faster: below 1, orochi is faster than CPython.

- **`bench/`**, 21 small CPU-bound programs: geometric mean 0.58, and orochi
  is faster on 20 of them. They are the kind of program the interpreter loop
  was tuned on, so they show orochi at its best.
- **pyperformance 1.14.0**: small Python programs run at 0.82 of CPython's
  time, asyncio programs at 0.86, Python applications and libraries at 1.10,
  and programs whose work is in CPython's C modules (Go translations in
  orochi) at 0.98. Over the 89 benchmarks that run the same code on both, the
  geometric mean is 0.95. In v0.14.0 it was 0.99.
- **Compiled programs**: compiled with `orochi-compile`, 44 small programs
  without annotations take 0.19 of CPython's time and 0.26 of the
  interpreter's. Most loops of arithmetic run 14 to 64 times as fast as in CPython,
  programs that work with objects, lists, dicts and strings about 2 to 12 times
  ([table](docs/benchmarks.md#compiled-programs)).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/parallel-dark.svg">
  <img alt="Line chart of throughput against the number of interpreters, relative to one. Interpreters in one process: 1.92 with two, 3.66 with four, 7.44 with eight. Separate processes, one interpreter each: 1.97, 3.83 and 7.55. A dashed line marks linear scaling." src="docs/images/parallel-light.svg" width="760">
</picture>

- **Interpreters in parallel**: interpreters that one Go program opens with
  `orochi.New`, each running a CPU-bound loop on its own goroutine, do 1.92
  times the work of one with two, 3.66 times with four and 7.44 times with
  eight. Separate processes do 1.97, 3.83 and 7.55 times, so sharing a
  process costs eight interpreters about 1%.
- **Start-up and memory**: `orochi -I -S -c pass` takes 10.9 ms, against
  8.1 ms, and an empty process about 30 MB of memory, against 13 MB.
  At their largest, 20 programs of pyperformance need 0.54 of the memory that
  they needed in v0.16.0, and 2.9 times CPython's
  ([table](docs/benchmarks.md#start-up-and-memory)). The command chooses how
  often Go's garbage collector runs; set `GOGC` to choose yourself.
- **Slowest operations**: calls of class methods, creating tuples, fields of
  named tuples, products of large ints and class attributes read through an
  instance (1.9x to 2.0x), sorting ten items, `itertools.chain`, `str.split`
  and calls with `**kwargs` (1.8x), and set comprehensions of a few elements,
  calls with `*args`, `operator.itemgetter`, `__getitem__` written in Python
  and substring tests (1.6x to 1.7x). Allocation in Go costs more than
  CPython's free lists.

Measured on 2026-12-26: Apple M4 Max, macOS 27.0.1, orochi v0.16.0 (start-up
and memory: v0.17.0) built by go1.27.0 with the command's PGO profile, against
CPython 3.15.3 built from its source with PGO and LTO. See [docs/benchmarks.md](docs/benchmarks.md) for
the method, the environment and every result.

## Design

orochi follows the design of [Ekuma](https://github.com/hajimehoshi/ekuma), a
JavaScript engine in pure Go, where the two languages allow it, and CPython
wherever the behavior of Python is concerned. The front end is CPython's,
translated to Go: the tokenizer, the PEG parser (generated from CPython's
grammar), the AST and the symbol table. The compiler emits register bytecode,
which Python-to-Python calls run on an interpreter stack of their own, with
inline caches keyed on type versions. The loop is in two parts: a fast loop
for the common instructions, and the general one for the rest. Objects are Go
values that Go's garbage collector manages, without reference counts. A GIL
serializes Python threads, as in CPython. CPython's C modules (`_pickle`,
`_json`, `_sre`, `_decimal`, `_sqlite3`, `_lzma`, `_bz2`, `_zstd`, `pyexpat`
and others) are Go translations. The standard library is embedded in the binary,
with its compiled bytecode in the commits of release tags. See
[DESIGN.md](DESIGN.md) for the architecture.

## Go API

The root package, `github.com/i2y/orochi`, creates interpreters, runs Python,
converts values between Go and Python, and lets Python call Go functions.
[docs/go-api.md](docs/go-api.md) describes its design, and
[`example_test.go`](example_test.go) has more examples.

### Interpreters

`orochi.New(Options)` opens an interpreter. The zero `Options` is isolated, as
`python -I` is: no `PYTHON*` variables, an empty environment, and a module path
that is exactly `Options.Path`. `Stdlib: stdlib.FS` gives it the embedded
standard library. `Stdin`, `Stdout`, `Stderr`, `Args`, `Env`, `Modules` and
`Site` configure the rest, and `Sandbox` limits what the code may reach (see
[Execution limits](#execution-limits)). Interpreters may be open at once in a process, each
with its own host modules. Each has its own GIL, so the code of different
interpreters runs in parallel on different goroutines, while the threads of
one interpreter take turns, as in CPython.

Some state is the process's, so interpreters share it: the working directory,
the environment, the umask and the resource limits; the actions of signals (a
signal from outside the process reaches every interpreter); the Go heap, which
`gc.collect()` collects whole and whose `GOGC` is one setting; and the hash
secret. [docs/go-api.md](docs/go-api.md#process-wide-state) lists it.

`Options.Stdlib` takes any `fs.FS`. `go run
github.com/i2y/orochi/cmd/orochi-stdlib -o pystdlib main.py` writes a package,
`pystdlib`, whose `FS` holds only the modules of the standard library that
`main.py` may import, found with Python's `ast` module, and lists them in
`modules.txt`. It follows the imports inside functions too, so even a program
that imports nothing gets 169 of the 599 modules (6.6 MB with bytecode,
instead of 18.0 MB for the whole library in a release). The flags, and the
imports the analysis cannot see, are in
[docs/go-api.md](docs/go-api.md#a-library-of-the-modules-a-program-needs-cmdorochi-stdlib).

### Running code

`Interpreter.Exec`, `Eval`, `Import`, `RunFile` and `RunModule` run single
operations. `Interpreter.Run(ctx, func(*Thread) error)` takes the GIL for the
duration of the function. A `Thread` has the operations that touch Python
objects: `Eval`, `Exec`, `Attr`, `Call`, `CallMethod`, `Item`, `Iter`, `Repr`,
`Str`, `Compare`, `Import` and so on. Python exceptions come back as
`*orochi.Exception`, which carries the type name, the message and the formatted
traceback.

### Values

`Object` is a handle to a Python object. It is garbage collected, so it has no
`Close`. `Thread.FromGo` and `Thread.ToGo` convert between Go values (numbers,
strings, slices, maps, structs) and Python objects. `orochi.NewClass` declares
a Python type whose objects are Go values themselves, without a copy: Python
code reaches them only through the attributes, methods and mapping that the
class declares, and only until the Run that bound them returns.

### Host modules

`orochi.NewModule(name, Members{...})` makes a host module that Python imports
as a built-in module. `orochi.FuncOf` wraps a Go function of ordinary Go types,
and `orochi.Func` takes a function of `(*Thread, Args)` for full control, with
`Args.Unpack` for argument parsing.

`orochi.AsyncFuncOf` and `orochi.AsyncFunc` make functions that Python code
awaits. Each call runs on a goroutine of its own while asyncio's event loop goes
on with other tasks, and its `context.Context` is done when the `await` is
cancelled:

```go
fetch := orochi.AsyncFuncOf("fetch", func(ctx context.Context, url string) (string, error) {
	return get(ctx, url)
})
```

```python
a, b = await asyncio.gather(host.fetch(url_a), host.fetch(url_b))
```

### Threads

A host function that blocks in Go calls `Thread.Detach(fn)`, so that other
Python threads run meanwhile.

### The start and the end

`orochi.New` and `Interpreter.Close` run Python code, and `Close` waits for the
threads and the `atexit` functions of the program. `orochi.NewWithContext(ctx,
opts)` and `Interpreter.CloseContext(ctx)` do the same within the time that
`ctx` gives them.

If a mistake in orochi's own code makes Go panic, only the interpreter in which
it happened ends. `Run` returns an error that wraps
`orochi.ErrInterpreterEnded`, with the panic in an `*orochi.InternalError`, and
your program and its other interpreters go on
([docs/go-api.md](docs/go-api.md#faults)).

## Command

`go install github.com/i2y/orochi/cmd/orochi@latest` installs the command, or
`go build ./cmd/orochi` builds it from a clone. The binary runs anywhere: it
needs no files outside itself. On darwin/arm64 it is about 78 MB, of which
about 18 MB is the embedded standard library (the sources compressed, the
compiled bytecode not), about 6 MB is SQLite, about 4 MB is `pydantic_core`,
about 2.5 MB is the web server `orochi.serve`, about 1 MB is the PostgreSQL
driver asyncpg, and about 4 MB is TLS, which
`_ssl` and the web server use. `-ldflags='-s -w'` leaves out the symbol table
(about 60 MB), and the build tags `orochi_nosqlite`, `orochi_nossl`,
`orochi_nopydantic`, `orochi_noserve`, `orochi_noasyncpg`, `orochi_nogreenlet`,
`orochi_nocryptography` and `orochi_norpds` leave the parts out.
`orochi_nobytecode` leaves out the compiled bytecode: imports then compile the
sources once, into the user's cache directory.

The command takes the options of CPython's `python3` command, and
`orochi --help` prints them:

    orochi [option] ... [-c cmd | -m mod | file | -] [arg] ...

Supported options: `-b`/`-bb`, `-B`, `-c`, `-d`, `-E`, `-h`, `-i`, `-I`,
`-m`, `-O`/`-OO`, `-P`, `-q`, `-s`, `-S`, `-u`, `-v`, `-V`, `-W`, `-x`, `-X`,
`--check-hash-based-pycs`, `--help-env`, `--help-xoptions` and `--help-all`.

With no file or `-c`, it reads a program from standard input, and starts an
interactive session when standard input is a terminal. Examples:

    orochi script.py arg1 arg2
    orochi -m http.server

The interactive session is CPython's REPL (`_pyrepl`), with multi-line
editing, completion, colors, paste mode and the history of
`~/.python_history` (or `PYTHON_HISTORY`). `PYTHON_BASIC_REPL=1` selects the
basic REPL, which reads lines without editing, as CPython does without its
`readline` module, which orochi does not have. A program that
`KeyboardInterrupt` ends makes the command end by SIGINT, as `python3` does.

Three environment variables are specific to the command. `GOGC` sets how often
Go's garbage collector runs; without it the command chooses, after each run of
the collector. `OROCHI_CPUPROFILE=file` writes a Go CPU profile, and
`OROCHI_CPUPROFILE_HZ` sets its rate.

Compiled bytecode of the embedded standard library is cached in the user cache
directory (`os.UserCacheDir()` plus `/orochi`).

### Environments and tools

`orochi -m venv .venv` makes a virtual environment with pip in it, from the
pip wheel that the standard library embeds, as `python3 -m venv` does. pip
installs pure-Python packages from PyPI; a package that needs a C extension
does not work, since orochi does not load them. The environment has no
activate scripts: `venv` copies them from the files of its own directory,
which the embedded standard library does not have. Run its commands by their
path, or make the environment with uv or virtualenv, which write their own
scripts:

    orochi -m venv .venv
    .venv/bin/pip install pytest
    .venv/bin/pytest

    uv venv --python "$(command -v orochi)" .venv
    .venv/bin/python -m ensurepip --default-pip

- On macOS the system checks the certificates of servers for pip, httpx2 and
  the other packages that use truststore, with the authorities of the keychain,
  as with CPython. truststore calls the system through `ctypes`, and orochi has
  that part of it built in, in Go.
- Build backends run under orochi: `pip install -e .` and `pip wheel` work
  with setuptools and hatchling.
- In the environment markers of requirements, `implementation_name` is
  `orochi`, but `platform_python_implementation` is `CPython`: that is what
  `platform.python_implementation()` returns, as CPython's `platform` module
  does for an implementation it does not know (it knows PyPy and Jython).
- pytest runs, with its rewriting of `assert` statements.
- ty checks code against the packages of an environment:
  `uvx ty check --python .venv`.
- uv manages a project and locks its dependencies, and
  `python -m orochi.sync` installs them: it has uv bring `uv.lock` up to
  date and make `.venv`, installs the locked packages and the project, and
  removes what the lock file does not have:

      uv add --no-sync httpx
      orochi -m orochi.sync
      uv run --no-sync app.py

  uv's own commands that install packages (`uv sync`, `uv pip install`,
  `uv tool`) stop with `Unknown implementation: orochi`, because uv computes
  the wheel tags of CPython, PyPy, GraalPy and Pyston only. The guide has
  the options and limits of `orochi.sync`
  (<https://i2y.github.io/orochi/guide/packages/>), and a tutorial that
  develops a project (<https://i2y.github.io/orochi/start/project/>).

- `python -m orochi.install` installs a `pylock.toml` without pip and
  without the network once its cache holds the files (below).
- Tools that make an environment for an interpreter given by its path work
  with orochi when CPython runs them: pipx (`pipx install --python
  "$(command -v orochi)" black`), virtualenv (`virtualenv -p`), nox
  (`python=` the path of orochi) and tox (`base_python =` the path).

#### Installing a lock file

`orochi.install` installs the packages of a `pylock.toml` (PEP 751) into the
environment of the interpreter that runs it, as pip would, or into a
directory with `--target DIR`. It comes with the `orochi` binary and is
started with `-m`:

    uv lock
    uv export --format pylock.toml --no-emit-project -o pylock.toml
    orochi -m venv .venv
    .venv/bin/python -m orochi.install pylock.toml

It selects the packages as packaging's `Pylock.select` does, with the
markers, the lock's `environments` and the wheel tags of this interpreter
(`--extras`, `--group`, `--only-group` choose the extras and dependency
groups), and installs wheels only: `py3-none-any` and the pure wheels of
the platform (`py3-none-macosx_11_0_arm64`). It requires the sha256 of every
file and checks it; it downloads with `urllib.request` (the default SSL
context, and the proxies that urllib finds, such as `https_proxy`),
several files at once, into a cache keyed by the
hash (`~/Library/Caches/orochi` on macOS, `~/.cache/orochi` on Linux;
`--cache-dir`, `--no-cache`), so a second installation needs no network,
and `--offline` uses the cache only. It writes the files, scripts,
`INSTALLER` (`orochi`), `RECORD`, `REQUESTED` and `direct_url.json` and the
pyc files as pip 26.1 does (`--no-compile` skips the pyc files); `pip
list`, `pip check` and `pip uninstall` work afterwards. An installed package
of another version is replaced; one of the same version is left alone.
Nothing of a package is in place until all of it is: a failure leaves the
packages before it installed and the others as they were. `--dry-run`
prints the plan, `-v` a line per package, `-q` nothing but errors. With
the two locks we timed, it took 27% and 54% of pip's time
(warm caches).

What it does not do:

- It does not resolve: the lock file is the list. Requirements files are
  pip's.
- It runs no package code. A package without a usable wheel is an error;
  `--allow-sdist` gives its sdist, downloaded and checked like a wheel, to
  the environment's pip, which builds and installs it: `pip install
  --no-deps -r pylock.toml`, with a lock file of that package alone whose
  sdist is the checked local file, so pip does not fetch it again and
  records what it records for the package of the whole lock (no
  `direct_url.json`). A package already installed at the locked version
  needs neither. pip fetches the build dependencies (setuptools, say) from
  its index, so `--offline --allow-sdist`, which passes `--no-index`, works
  only when pip finds them without an index.
- Packages from VCS or from a directory, and archives with a
  `subdirectory`, are not supported.
- It does not replace a package installed with `.egg-info` metadata
  (`setup.py install`); uninstall it with pip first.
- Outside a virtual environment it installs into the interpreter's
  site-packages, as pip does, and stops at an `EXTERNALLY-MANAGED` marker;
  it has no `--user`.
- Ctrl-C stops the downloads and removes their files, but not the
  unpacking and compiling, which run to their end before the interpreter
  sees `KeyboardInterrupt`. A process killed while it moves a package into place leaves
  that package half replaced, with the replaced files beside it as
  `.~orochi-*`.

### Web applications

orochi runs FastAPI, Starlette, Django and other ASGI and WSGI applications.
`pydantic_core`, the Rust core of Pydantic, is built in as a translation to
Go, and so is a web server:

    orochi -m venv .venv
    .venv/bin/pip install --only-binary pydantic-core fastapi
    .venv/bin/orochi -m orochi.serve main:app

In a Go program, the packages `asgi` and `wsgi` make an `http.Handler` of an
application, which Go's `net/http` serves beside the program's own routes.
Several interpreters can run the application at once, and it can call Go
functions of the program. See [docs/guide/web.md](docs/guide/web.md).

### One executable

`python -m orochi.bundle` puts a program, its packages and orochi into one file,
which runs on a machine without Python. It takes about a quarter of a second and
needs no Go, so the command of `pip install orochi-sandbox` is enough:

    orochi -m orochi.bundle -o app app.py                        # a script
    orochi -m orochi.bundle -o server -m orochi.serve main:app   # a web server
    ./server --port 8080

The packages of the virtual environment go in, and the files that `--data` names.
With the flags of the sandbox (`--allow-net db:5432`) the executable always runs
in it, and `--runtime` makes one for another system, macOS or Linux. See
[docs/guide/bundle.md](docs/guide/bundle.md).

### Compiled programs

`orochi-compile` translates the functions of a program to Go ahead of time and
builds one executable of the program. The program needs no annotations and no
changes:

    go install github.com/i2y/orochi/cmd/orochi-compile@latest
    orochi-compile -o app app.py    # the executable
    ./app arg1 arg2
    orochi-compile -report app.py   # which functions compile, and why the others do not

It finds the types in the program itself: in its annotations, its constants
and its calls, and in a recorded run where the source does not show them
(`-record`, `-types`). Functions with numbers, strings, containers and
instances of the program's classes compile, and so do loops at module level.
The compiled code gives the interpreter's results, exceptions and tracebacks,
and what does not compile runs in the interpreter, in the same program.

The executable holds orochi, the standard library, the program and the
packages of `-path`, so it runs on a machine without Python. Building needs
the `go` command. `orochi-compile -out kernels app.py` writes the compiled
functions as a Go package instead, for a Go program that embeds orochi. See
[docs/guide/compile.md](docs/guide/compile.md).

## Execution limits

The `ctx` of `Interpreter.Run` interrupts the Python code that the Run runs
when it is cancelled or reaches its deadline: the code raises
`KeyboardInterrupt` at its next loop, call or blocking wait (`time.sleep`,
locks, queues, `select`, sockets, pipes, `subprocess`), cannot swallow it,
and has `Options.CancelGrace` (one second by default) for its `finally`
blocks and `__exit__` methods. `Run` then returns an error that wraps
`ctx.Err()`, and the interpreter can run code again. Go code that the Python
code calls is not interrupted (docs/go-api.md, "Cancellation and budgets").
`Options.MaxSteps` is a budget of steps for each Run, as Starlark-go's
`SetMaxExecutionSteps` is: a step is a loop's iteration, a call of a Python
function or the resumption of a generator, an item of an iterator such as
`itertools.count`, or the periodic check of a regular expression's match.
Past it, the code is interrupted in the same way, and `Run` returns an error
that wraps `orochi.ErrMaxSteps`. The count depends on the code, not on the
machine or its load, so the same program stops at the same place in every run.
`orochi.SetMemoryLimit` limits the memory of the process: past it, Python code
raises `MemoryError` where the process would run out of memory. Code that
recurses too deeply gets `RecursionError`, also in built-in functions and with a
raised recursion limit, before Go's stack is full. `Options.Audit` is a Go
function that sees
each audit event (PEP 578) of the code, such as `open`, `socket.connect` and
`subprocess.Popen`, and can deny the operation by returning an error.

`Options.Sandbox` is an allow-list of the files that the code may read or
write, the network hosts it may reach and whether it may start processes. It is
checked in orochi's own code wherever the interpreter reaches the operating
system (files and directories, sockets and name resolution, TLS files, SQLite
databases, subprocesses), with symbolic links resolved as Go's `os.Root`
resolves them, and the operations that change the whole process (signals to
processes, user ids, limits, the working directory) are refused. The code may
use only the descriptors that it opened, its standard streams and those that the
host grants; to it, the other descriptors of the process are not open. A refusal
raises `PermissionError`. It does not cover Go code (host functions) or
resources: code that you do not trust should also run in a process of its own,
under the isolation and the resource limits of the operating system. docs/go-api.md
("Sandbox") gives each rule and what it leaves out; it is not available on
Windows. The flags `--sandbox`, `--allow-read`, `--allow-write`, `--allow-net`,
`--allow-env` and `--allow-exec` of the `orochi` command give one to a whole
program, also to an application that `orochi.serve` serves, and those of
`orochi.bundle` and `orochi-compile` build it into an executable; there the
operating system confines the process too. [The guide](https://i2y.github.io/orochi/guide/malicious-package/)
has a table of what a malicious package can do without them and with them, which
`orochi examples/malicious-package/compare.py` makes. A limit of the stack's depth that the host sets is on the
[roadmap](#roadmap).

`orochi.Executor` puts these together for the code that an AI agent writes,
as CodeAct and code mode have a model write code that calls its tools.
`Execute` runs the code in a session that keeps its names, as a notebook does.
The sandbox allows nothing unless the host gives a `Sandbox` or says
`NoSandbox`. There are limits on the time, the steps, the output and the calls
of the Go functions that the code gets as tools. `Execute` returns a `Result`,
which encodes to JSON: why the code stopped, its output, the `repr()` of its
last expression, its exception with the traceback, and what it used.

The `ChildProcess` backend runs each session in a child process of its own,
with the same API. The child has a memory limit of its own, is killed when the
grace runs out, and is confined to the sandbox by the operating system before
it runs any code (Landlock and seccomp on Linux, Seatbelt on macOS).

The code may use `await` at its top level. A tool with `Async` is a function
that the code awaits, so that `asyncio.gather` makes several calls at once. The
executor limits the tool calls that run at once
(`Limits.MaxConcurrentToolCalls`), and keeps a call of a tool that changes
state apart from the calls that touch the same keys (`Tool.Mutating` and
`Tool.Keys`). `orochi.RunCode` runs one program in a fresh interpreter
(docs/go-api.md, "Running code from AI agents"). `orochi --mcp` serves an
executor to MCP clients, such as Claude Desktop and Claude Code, over its
standard input and output (docs/guide/mcp.md). The modules in examples/agents
give it to Eino, ADK Go, Genkit, the Microsoft Agent Framework, LangChainGo
and the Anthropic and OpenAI SDKs as a tool (docs/guide/frameworks.md).
[orochi-codemode](https://github.com/i2y/orochi-codemode) has these tools ready
made, and turns the tools that an agent already has into functions that the code
calls.

```go
interp, err := orochi.New(orochi.Options{
    Stdlib: stdlib.FS,
    Sandbox: &orochi.Sandbox{
        Read:  []string{"./data"},              // read-only
        Write: []string{"./out"},               // read and write
        Net:   []string{"api.example.com:443"}, // one host, one port
        // Exec: false, so no subprocesses
    },
})
```

## Status

<!-- --8<-- [start:status] -->
orochi is a work in progress. It is not a drop-in replacement for CPython, and
it does not load C extension modules (CPython's C API is a non-goal). The
pure-Python standard library runs unmodified.

### CPython's tests

Compatibility is checked by running CPython 3.15.3's own tests under orochi
and by comparing orochi's output with CPython's. Some results of CPython's test
modules, each run with `-m test` (2026-12-22, darwin/arm64, tests counted by
unittest, with the skipped ones):

| module | tests | result |
|---|---:|---|
| test_argparse | 1970 | OK |
| test_datetime | 1160 | OK, 56 skipped (CPython: 33); runs the pure-Python and the `_datetime` halves |
| test_pickle | 1083 | OK, 65 skipped (CPython: 47) |
| test_unittest | 1102 | 1 failure (the warning about a coroutine that was never awaited comes later), 3 skipped |
| test_decimal | 673 | 1 failure (`test_signaldict_repr`), 11 skipped |
| test_sqlite3 | 517 | OK, 10 skipped (CPython: 6) |
| test_zipfile | 391 | OK, 3 skipped |
| test_pyrepl | 369 | OK, 23 skipped (CPython: 19) |
| test_functools | 338 | OK, 3 skipped |
| test_ssl | 224 | 9 failures, 39 skipped (TLS 1.3 cipher suites, signature algorithms, an alert, `msg_callback`, the key log) |
| test_re | 170 | OK, 14 skipped |
| test_hmac | 147 | OK, 3 skipped |
| test_dict | 146 | 1 failure (`test_oob_indexing_dictiter_iternextitem`), 13 skipped |
| test_str | 139 | OK, 11 skipped |
| test_hashlib | 94 | OK, 16 skipped |
| test_list | 69 | 3 failures (`test_free_after_iterating`, a reference count, a module of CPython's own tests), 2 skipped |
| test_faulthandler | 51 | OK, 10 skipped (CPython: 6) |

Most failures come from the difference in object lifetime described under
[Differences from CPython](#differences-from-cpython).

### Platforms

The `orochi` binary is statically linked: it needs no C library and no other
files at run time. Building it needs Go 1.27. The state on 2026-12-22:

| platform | state |
|---|---|
| macOS on Apple silicon (`darwin/arm64`) | The development platform. The Go test suite passes, and the test modules above were run here. |
| Linux on arm64 and on x86-64 (`linux/arm64`, `linux/amd64`) | Run in containers on the Mac above (x86-64 under emulation), as a user other than root. The test modules above give the same results as on macOS, except one more error in `test_re`, which starts a process with `multiprocessing`'s default start method on Linux (see [Differences from CPython](#differences-from-cpython)); a few platform-specific tests are skipped on one side only. CPython's tests of the interfaces to the operating system were run on linux/arm64 too (below). The Go test suite passes on arm64 but for seven tests. Five compare the last bits of floating-point results (complex division, `statistics`): the CPython that they compare with is built with GCC, which does not fuse multiplies and adds there, and orochi gives the results of macOS. Two compare the version of the C library, which is newer in the container than the one orochi's modules follow. Continuous integration runs the Go test suite on x86-64 (see [Building and testing](https://github.com/i2y/orochi#building-and-testing)). |
| macOS on Intel (`darwin/amd64`) | The binary builds, but has not been run. |
| Windows on x86-64 (`windows/amd64`) | The binary builds, but does not work yet: the modules for files, sockets, signals and processes (`_io`, `nt`, `_socket`, `_signal`) are not translated for Windows, so most of the standard library cannot be imported. |
| Other targets | Not supported. 32-bit targets and FreeBSD do not build; others were not tried. |

<details>
<summary>CPython's tests of the interfaces to the operating system, on macOS and on Linux</summary>

The modules of CPython 3.15.3, each run with `-m test`, on darwin/arm64 and in
a linux/arm64 container (2026-12-22, tests counted by unittest, with the
skipped ones):

| module | tests | macOS | Linux |
|---|---:|---|---|
| test_fcntl | 14 | OK | OK |
| test_ioctl | 4 | OK | OK |
| test_select | 6 | OK | OK |
| test_poll | 7 | OK | OK |
| test_epoll | 11 | (Linux only) | OK |
| test_kqueue | 22 | OK | (macOS only) |
| test_selectors | 121 | OK | OK |
| test_os.test_posix | 186 | 2 errors | 3 errors |
| test_os.test_os | 368 | 3 failures | 3 failures |
| test_stat | 22 | OK | OK |
| test_shutil | 229 | OK | OK |
| test_tempfile | 124 | 1 error | 1 error |
| test_subprocess | 368 | 1 failure, 6 errors | 1 failure, 7 errors |
| test_signal | 57 | OK | OK |
| test_time | 52 | OK | OK |
| test_locale | 68 (Linux: 45) | OK | OK |
| test_utf8_mode | 12 | OK | OK |
| test_c_locale_coercion | 8 | OK | OK |
| test_pty | 6 | 2 errors | 2 errors |
| test_wait4 | | skipped (needs `os.fork`) | skipped (needs `os.fork`) |

Most failures are in what needs a process started without `subprocess`
(`os.fork`, `preexec_fn`, `pty.fork`), in the messages of `os.spawnv`, in the
timing of finalization, and in a program started with a closed descriptor 0
to 2, on which Go's runtime opens `/dev/null`. One error is Linux's own in
each of two modules: `test_subprocess` runs one more test of `preexec_fn`
there, and the user of the container has no entry in `/etc/passwd`
(`test_os.test_posix`), so CPython has that error too.

</details>

### Missing

These modules of CPython 3.15 are not available:

- `ctypes` (`_ctypes`)
- `curses` (`_curses`)
- `readline`
- `tkinter`, and `turtle`, which needs it
- `_gdbm` (`dbm.gnu`), and on Linux `_dbm` (`dbm.ndbm`)
- the parts of `_remote_debugging` that look into another process:
  `RemoteUnwinder` and the rest raise the errors of a platform where CPython
  does not support it, so `profiling.sampling` and `python -m asyncio ps` and
  `pstree` only say so. `BinaryReader` and `BinaryWriter` are absent
- `_locale` on Windows: `locale` falls back to its C-locale emulation there.
  On macOS the locales are complete. On Linux, numbers, dates, money and the
  order of strings have the C locale (`C`, `POSIX`, `C.UTF-8`) only:
  `locale.setlocale` raises `locale.Error` for another name in those
  categories and in `LC_ALL`. `LC_CTYPE` and `LC_MESSAGES` take the name of any
  installed locale, for its encoding and its `gettext` catalogs, and
  `setlocale(LC_ALL, "")` sets these two and leaves the others at `C`
- `idlelib` and `turtledemo` are not embedded

`tracemalloc` can be imported, but it cannot trace. CPython notes the Python
line of an allocation in its own memory allocator; in orochi the Go runtime
allocates the objects, and it does not know the line. So `tracemalloc.start()`
raises `NotImplementedError`, `is_tracing()` is always False,
`get_object_traceback()` returns None, and a ResourceWarning does not say where
its object was allocated. With `-X tracemalloc` or `PYTHONTRACEMALLOC`,
`orochi` prints a line on stderr that says so and runs the program without
tracing. Snapshots that CPython saved can be loaded and compared. To see what
uses the memory of a Go program that embeds orochi, take a heap profile with
Go's `runtime/pprof`; it shows Go functions, not Python lines.

`os` has no `fork` and no `forkpty` (`subprocess`, `os.system`, `posix_spawn`,
`posix_spawnp`, and the `spawn*` and `exec*` functions work). How the other
functions differ from CPython's is at the top of `internal/vm/posixmodule.go`.
Without `fork`, `socketserver` has no `ForkingMixIn` and none of the servers
made with it.

`sys.activate_stack_trampoline` raises `ValueError`: there is no support for
Linux's `perf`.

The accelerator modules `_datetime`, `_elementtree` and `_zoneinfo` are built
in (`internal/vm/datetimemodule.go`, `internal/vm/elementtreemodule.go` and
`internal/vm/zoneinfomodule.go`, translated from `_datetimemodule.c`,
`_elementtree.c` and `_zoneinfo.c`).

`sqlite3` is included. It is CPython's `Modules/_sqlite` translated to Go over
modernc.org/sqlite (SQLite 3.54.1). Loadable extensions and FTS3/FTS4 are not
available.

### Differences from CPython

- **Garbage collection.** Go's collector manages memory; there is no reference
  counting. An object is not freed when its last reference goes, and
  `__del__` methods, weakref callbacks and file closing do not run at that
  moment. A finalizer runs when Go has found the object unreachable and a
  thread next reaches a safe point, or at `gc.collect()`, which runs Go's
  collector and then the pending finalizers. A weakref callback written in
  Python waits, for 100 ms at most, until the running functions of its own
  package have returned: it does not find the package's data in the middle of
  a change. `del x` alone runs nothing. While
  the program waits (for input, a lock, a sleep), the `orochi` command
  collects after 100 ms, so a socket that was dropped is closed then. In a
  program that wakes up again and again and opens nothing, that can take up to
  10 s. At
  exit, every live object that has a finalizer is finalized, except what a
  daemon thread still holds. `gc.get_objects()` and `gc.get_referrers()` return
  empty lists, as Go's collector does not tell which objects exist.
- **Files that are not closed.** CPython writes and closes a file when the
  program drops the file object. orochi does so before the program, or a
  process that it starts, looks at the file: after
  `open(path, 'w').write(text)` a read, `os.stat()`, a rename and a copy see
  the text, and so do the archives and databases of the standard library
  (`gzip`, `zipfile`, `wave`, `shelve` and so on). Another process that was
  running before finds the text once the threads of the program wait, or after
  the next collection. After a crash it may be missing. A program that runs
  out of file descriptors closes the files, sockets and pipes that it dropped
  and goes on, and `fcntl.flock()` takes the lock of a dropped file. Use
  `with` or `close()` where that matters, and where the order of `__del__`
  calls does.
- **What a dropped object holds.** The peer of a dropped socket or pipe sees
  its end a moment later, when the threads of the program wait, or after the
  next collection. What only Python code releases waits for that too: a lock
  or a transaction in the `with` statement of a generator that a program
  leaves before its end, a dropped `TemporaryDirectory` and the connection of a
  dropped `http.client.HTTPResponse`. In an embedding program it stays until
  Python code runs again after a collection, so a thread that waits for it can
  wait for ever. Close them.
- **sqlite3 cursors with rows left.** A cursor that the program drops before
  it has fetched all rows of a query keeps its lock on the database until the
  next collection. orochi collects when a call of the same program meets the
  lock, or would read old data in WAL mode, which takes time in a loop.
  Another process can get `database is locked`. Fetch all rows, or call
  `cursor.close()`.
- **sqlite3 callbacks that use their own connection.** SQLite's documentation
  tells an authorizer and a progress handler not to do that. orochi raises
  `sqlite3.ProgrammingError` where a callback of any kind comes in the middle
  of a statement that SQLite runs itself, for a virtual table (FTS5, R*Tree),
  `VACUUM` or `ALTER TABLE`, and `sqlite3.OperationalError` where one changes
  the schema, a function or a collation while SQLite compiles a statement. In a
  sandbox an authorizer and a progress handler can only call `interrupt()`.
- **Cycles with finalizers.** An object that has a finalizer and is part of a
  reference cycle is never freed by Go. Its finalizer runs at exit and its
  memory stays until then. The same holds for an object that keeps a
  `memoryview` of itself, when its class defines `__release_buffer__` in
  Python. `gc.garbage` stays empty and `gc.collect()` returns
  0. CPython's tests of such cycles (test_finalization, parts of test_gc)
  fail for this reason. A subprocess of `asyncio` with `stdin=PIPE` leaves such
  a cycle: about 6 kB stay for each one that a program starts.
- **Identity of numbers.** Most ints and floats are not objects of their own,
  so `is` compares their values: `float("nan") is float("nan")` is True, and a
  list, set or dict takes two NaNs with the same bits for the same one.
- **Bytecode.** orochi runs its own register bytecode, and the `.pyc` magic
  number is orochi's own (compiled files are not shared with CPython).
  `co_code` is made from it for the programs that read it, in the code units
  of CPython 3.15, which the lines, positions, jumps, exception table and
  `f_lasti` count too: `dis`, `inspect.getclosurevars`, `modulefinder`,
  cloudpickle and the branch coverage of `coverage` work. `modulefinder` names
  the modules of the embedded standard library that a program imports, but does
  not look into them for what they import. `dis` lists most functions as
  CPython does. In 98% of the code objects of the standard library the
  instructions and their arguments are the same but for one difference: the call
  of a function of an imported module has the method form of `LOAD_ATTR`, where
  CPython has `LOAD_ATTR` and `PUSH_NULL`. A few functions, such as very large
  ones, are listed without the loads and stores of local variables. The
  positions of some loads differ, and `co_stacksize` is not CPython's.
  `sys.monitoring` and `f_trace_opcodes` have no event for the loads and stores
  of local variables that are part of another instruction in orochi's bytecode.
  What runs is not `co_code`: `code()` and
  `code.replace()` take the `co_code` of a code object together with its
  `co_exceptiontable`, which is therefore never empty, and raise `ValueError`
  for one that a program wrote or changed itself.
- **No C extensions.** Modules with a C API (`.so` files, NumPy and the like)
  cannot be loaded. The C modules of the standard library are Go translations
  built into the binary, and so are `pydantic_core`, which Pydantic and FastAPI
  need, those of the PostgreSQL driver asyncpg, greenlet, rpds-py, and a part of
  cryptography. NumPy's are being translated (see the
  [roadmap](https://i2y.github.io/orochi/project/roadmap/)). Packages whose C extensions are optional install and
  run their Python code, such as markupsafe (which jinja2 needs) and PyYAML.
  Extension modules can be written in Go
  ([guide](https://i2y.github.io/orochi/guide/extensions/)).
- **Source of the standard library.** The library is inside the binary, not in
  files. For the modules that CPython freezes (`os`, `io`, `abc`, `codecs`,
  `collections.abc` and others) and for the classes in them,
  `inspect.getsource` raises `OSError`. It finds the source of their functions
  and of the library's other Python modules.
- **Closed standard streams.** When the process starts with descriptor 0, 1 or
  2 closed, Go's runtime opens `/dev/null` on it: `sys.stdin`, `sys.stdout` or
  `sys.stderr` is a stream on it, where CPython has None.
- **Threads.** A GIL serializes Python code, as in CPython.
  `time.thread_time()` reads the clock of the system's thread that runs the
  code at that moment. Go moves Python threads between the system's threads,
  and its collector works on them too, so the difference of two calls can hold
  the time of other work, or miss some of the code's own.
  `time.process_time()` counts the whole process, as in CPython.
- **Signals.** Go's runtime takes the signals, so orochi emulates the `EINTR`
  that a signal gives a blocking call in C (DESIGN.md, Signals). A signal with
  a Python handler interrupts the waits of the main thread for locks, thread
  joins, events and queues, `time.sleep`, `signal.pause`, `select`, `poll`,
  `epoll` and `kqueue` (so `selectors` and `asyncio`'s loop) and the sockets
  with a timeout. It interrupts the reads and writes of files, pipes and
  blocking sockets (`os.read`, `os.write`, `input()`, `recv`, `send`,
  `accept`, `connect`), the open of a FIFO, `fcntl.flock`, `fcntl.lockf` and
  `os.waitpid` too, unless `signal.siginterrupt(sig, False)` gave its action
  `SA_RESTART`, as in C. The differences:
  - Only the main thread is interrupted, as signals reach it in CPython.
  - A goroutine of orochi passes each signal on to its handler, where the C
    handler of CPython marks it at once, so the Python handler runs a little
    later. On a busy machine, a signal that came just before
    `signal.signal()` replaced the handler can run the new handler, and the
    last signal of a timer can come just after `signal.setitimer()` stopped it.
  - `SIGPROF` with the default action does nothing, where it ends CPython's
    process.
  - A process that starts with `SIGINT`, `SIGTERM`, `SIGHUP` or `SIGQUIT`
    blocked has them unblocked: Go's runtime does this before orochi runs. One
    that arrives while the process starts ends it.
  - On Linux, a lock wait is interrupted even when `signal.siginterrupt(sig,
    False)` gave the action `SA_RESTART`, where CPython's semaphore wait is
    restarted (on macOS, CPython's lock wait ends either way).
- **The C library.** The `math` functions that CPython takes from the C
  library (`sin`, `exp`, `pow`, `erf` and the others) return correctly
  rounded results in orochi, on every platform: they are CORE-MATH's
  functions translated to Go, with the special values of macOS's C library
  (the signs and payloads of NaNs). CPython's results are the platform's C
  library's, which rounds most of them correctly but not all: on random
  arguments, macOS's differ from the correctly rounded ones for 4% of `sin`
  and `cos`, 0.1% of `exp` and `pow`, 42% of `tan` and `erf` and 34% of
  `erfc` (by up to 5 units in the last place). `cmath`, `math.gamma` and
  `math.lgamma` compute their results from these functions, as CPython does.
  Local time follows macOS's C library on every platform. On Linux, CPython's
  differs from it in the time zone's name before the zone's first change
  (`LMT`), in the name for an empty or invalid `TZ`, and in `time.mktime` of a
  time whose `tm_isdst` the zone does not have then. `time.strftime` formats
  as the C library of the platform does. The signs of some NaNs are macOS's
  on Linux too.
  The other functions of the C library behave on Linux as in CPython built
  on Ubuntu 24.04: name resolution, terminal attributes and shared memory as
  in glibc 2.39, with the constants of the headers of Linux 6.8.
  `os.confstr("CS_GNU_LIBC_VERSION")` is the version of the system's own
  glibc; a system without one does not have the name.
- **No `fork`.** A Go program cannot go on running in a forked child, so
  `os.fork`, `os.forkpty` and what calls them (`pty.fork`, `pty.spawn`,
  the `preexec_fn` of `subprocess`) do not work; `subprocess`, `os.system`,
  `os.posix_spawn`, and the `os.spawn*` and `os.exec*` functions do. The
  `os.spawn*` functions do not call the callables of `os.register_at_fork`,
  and the audit events of `os.exec` come in the calling process.
  `multiprocessing` works
  with the `spawn` start method, the default on macOS. On Linux its default
  is `forkserver`, which needs `os.fork`: call
  `multiprocessing.set_start_method("spawn")` or use
  `multiprocessing.get_context("spawn")`.
- **Attributes of a thread on Linux.** The kernel keeps the priority, the
  scheduling, the CPU affinity and the namespaces of each thread. A Python
  thread runs on any thread of the process, so `os.nice`, `os.setpriority`,
  `os.sched_setscheduler`, `os.sched_setparam`, `os.sched_setaffinity`,
  `os.setns` and `os.unshare` change all the threads when they are called for
  the calling process. A process with more than one thread cannot enter a new
  user, mount, PID or time namespace, so `os.unshare` fails with `EINVAL` for
  these.
- **`ssl`.** `_ssl` puts CPython's `ssl` API on Go's `crypto/tls`, with
  OpenSSL 3.6.4's certificate verification translated to Go (chains, host
  names, name constraints, policies and CRLs). The rest is what `crypto/tls`
  offers: TLS 1.2 and 1.3 only (`HAS_TLSv1` and `HAS_TLSv1_1` are `False`, and
  `PROTOCOL_TLSv1` and `PROTOCOL_TLSv1_1` do not exist, as in a CPython whose
  OpenSSL is built without these versions), and only the TLS 1.2 cipher suites that it
  implements securely (a default context lists 9 ciphers, CPython's 17; no
  DHE, CCM, ARIA or CAMELLIA suites), no X448 or finite-field groups, no
  pre-shared keys and no post-handshake authentication (`HAS_PSK`,
  `HAS_PSK_TLS13` and `HAS_PHA` are `False`), no
  `msg_callback`, and no TLS 1.3 channel binding. `num_tickets` and
  `OP_NO_TICKET` have no effect. `set_ciphersuites` does not restrict the TLS
  1.3 cipher suite of a connection, and `set_client_sigalgs` and
  `set_server_sigalgs` restrict only the signatures that this side makes. A
  peer's certificate must also parse with Go's x509 parser, even under
  `CERT_NONE`. A client sends a server name
  without its trailing dot, and a server refuses a client hello whose server
  name has one. Some
  alerts differ: `bad_certificate` where OpenSSL sends `unknown_ca`, and
  `internal_error` for an exception in `sni_callback`.
  `ssl.OPENSSL_VERSION` is `OpenSSL 3.6.4 compatible (Go crypto/tls)`.
- **`hashlib`.** It has the algorithms that every Python has, and `sha512_224`
  and `sha512_256`. `ripemd160`, `sm3` and the like, which CPython takes from
  OpenSSL, are not there.
- **Not implemented.** The modules listed above.
- **Asyncio.** `coroutine ... was never awaited`,
  `Task was destroyed but it is pending!` and
  `Task exception was never retrieved` are reported at the next garbage
  collection or at exit, not when the last reference goes (a statement `f()`
  that drops its coroutine is reported at once). A pending task that waits
  inside a `try` or `with` of the program is reported only at exit. The task,
  future and exception that an exception handler of the event loop gets can be
  copies without callbacks and local variables (DESIGN.md, Finalization).

<!-- --8<-- [end:status] -->

## Building and testing

    git clone https://github.com/i2y/orochi
    cd orochi
    go build ./cmd/orochi

The Go version is 1.27 (see `go.mod`). The build needs nothing outside the
repository. `cmd/orochi/default.pgo` is the CPU profile from which Go's
profile-guided optimization builds the command (`go build` and `go install`
use it). With it, the command took 2.5% less time over the 92 pyperformance
benchmarks (measured on 2026-12-17), none of which the profile comes from.
`tools/gen-pgo.sh` makes the profile again, from CPython's tests of common
modules and the programs of `bench/`. A Go program that embeds orochi gets the
same optimization by putting such a profile in its own main package. The tests
and the code generators also read CPython's sources, which
`tools/fetch-cpython.sh` downloads (CPython 3.15.3, checked against a SHA-256)
into `third_party/cpython-src`, and the tests of `internal/bzip2` and
`internal/lzma` read the sample files of bzip2 1.0.8 and xz 5.8.5, which
`tools/fetch-bzip2-xz.sh` downloads the same way into `third_party`.
Differential tests compare orochi with a CPython 3.15 binary:
`$OROCHI_CPYTHON`, else `/opt/homebrew/bin/python3`, else `python3` on `PATH`.
They skip when none is found. They expect the results of CPython 3.15.3, which
`tools/build-cpython.sh <prefix>` builds from the fetched sources (on macOS,
linked as Homebrew's python@3.15 is, with its OpenSSL, SQLite, xz, zstd and
mpdecimal); results that depend on the version of OpenSSL, SQLite, liblzma or
zstd are compared only where the reference's version gives orochi's.

    tools/fetch-cpython.sh
    tools/fetch-bzip2-xz.sh
    tools/build-cpython.sh ~/cpython-3.15.3    # optional
    OROCHI_CPYTHON=~/cpython-3.15.3/bin/python3 go test ./...

The `Makefile` has these steps and the other common tasks of development as
targets, and `make` lists them. For example:
- `make fetch` and `make test` fetch the sources and run the full suite.
- `make test-run RUN=TestSandbox PKGS=.` runs focused tests.
- `make check` runs the checks of continuous integration.
- `make linux-image` and `make test-linux` run the tests on Linux, in Docker
  ([`tools/linux`](tools/linux)).
- `make bench` and `make pyperformance` take the measurements.

On an Apple M4 Max, `internal/vm` takes about eight minutes, the root package
about three, and the other packages about a minute or less each. GitHub Actions
([`.github/workflows/ci.yml`](.github/workflows/ci.yml)) runs the same tests
for every push to `main` and every pull request, on Ubuntu 24.04 (x86-64) and
on macOS 26 (arm64), against a CPython that `tools/build-cpython.sh` builds
there. It also checks the formatting with `gofmt`,
runs `go vet` for Linux, macOS and Windows, and builds the command for
linux/arm64, darwin/amd64 and windows/amd64. `tools/fetch-pyperformance.sh` and
`tools/fetch-pyperformance-deps.sh` fetch what the pyperformance harness
needs (see [docs/benchmarks.md](docs/benchmarks.md)). The generated files (the
parser, the frozen modules and the embedded standard library) are checked in;
the generators are under `tools/`.

## Roadmap

<!-- --8<-- [start:roadmap] -->
orochi follows the two latest versions of CPython, with a release line for
each. The main line follows the latest, 3.15. The line of the version before
it, 3.14, gets releases that fix crashes, wrong results and security problems
until CPython 3.16 comes out (planned for October 2027). The version of orochi
in a `go.mod` picks the version of Python.

The work ahead, in no fixed order:

- **Speed.** Special methods, properties and class methods, which are still
  slower than in CPython, as are small tuples and some methods of `str`; the
  Go translations of C modules that pyperformance shows behind; start-up time
  and memory use.
- **Compiled programs.** Generators, `async` functions and `with` statements,
  which run in the interpreter today, and values whose types the compiler does
  not find.
- **Extension modules in Go.** Extension modules in subinterpreters.
- **NumPy.** A Go translation of NumPy 2.5.5's C code that gives the results
  of NumPy built without SIMD and BLAS, bit for bit. Its first pieces are in
  `internal/numpy`; `import numpy` does not work yet.
- **Compatibility.** The differences of `ssl` that `crypto/tls` lets close,
  the missing modules and `os` functions where Go allows them, and the
  remaining failures in CPython's tests.
- **Limits.** A limit of the stack's depth that the host sets, and the sandbox on
  Windows and for the files of an `fs.FS`.
- **Parallel execution.** Interpreters that are cheap to create: each takes
  milliseconds to start today.
- **Platforms.** Windows, whose modules for files, sockets, signals and
  processes are missing, and linux/arm64 in continuous integration.

<!-- --8<-- [end:roadmap] -->

## License

orochi is released under the MIT License (see [LICENSE](LICENSE)).

Much of orochi is translated from CPython's C sources, and the binary embeds
CPython's standard library; those parts remain under the Python Software
Foundation License Version 2.
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) lists them and the other
third-party code orochi contains or links, with their licenses.

The gopher in the hat is based on the [Go gopher](https://go.dev/blog/gopher),
designed by [Renée French](https://reneefrench.blogspot.com/) and licensed under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). The hat, the colors,
the proportions and the poses are changed. The pictures
(`docs/images/gopher-*.svg`) are under CC BY 4.0 too, not under the MIT License.
