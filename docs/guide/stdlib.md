# The standard library

orochi carries CPython 3.15.3's pure-Python standard library inside its binary. The C parts of CPython's library, such as `_json`, `_pickle`, `_sre` (regular expressions), `_decimal`, `_sqlite3`, `_ssl`, `_lzma`, `_bz2` and `_zstd`, are translated to Go and built in. Ordinary imports just work:

```python
import json, re, sqlite3, decimal, asyncio, http.client, zipfile, ssl
```

## In the `orochi` command

The command always has the whole library. The first time a module is imported, its compiled bytecode is cached in your user cache directory, under `orochi`. Release builds already contain the compiled bytecode of the standard library.

Left out: the test suites, `idlelib`, `tkinter` and `turtledemo`. So are the HTML, CSS and JavaScript files of `profiling.sampling`, the sampling profiler, which cannot look into another process in orochi. A few modules that need C libraries orochi does not have are missing, such as `ctypes`, `readline` and `curses`. See [Compatibility](../reference/compatibility.md).

## In your Go program

`Options.Stdlib` takes the library as an `fs.FS`. The package `github.com/i2y/orochi/stdlib` has all of it:

```go
interp, err := orochi.New(orochi.Options{Stdlib: stdlib.FS})
```

Your program embeds the library only if it imports that package. An interpreter needs some of its modules to start, such as the `encodings` package: when neither `Stdlib` nor a directory of `Path` has them, `orochi.New` returns an error. [A smaller library](#only-the-modules-a-program-needs) is enough.

To keep compiled bytecode between runs of your program, give the interpreter a cache directory:

```go
interp, err := orochi.New(orochi.Options{
	Stdlib:         stdlib.FS,
	StdlibCacheDir: filepath.Join(userCacheDir, "myapp", "orochi"),
})
```

## How much it adds to your binary

orochi is a large package, and the library is large as well. A Go program that makes one interpreter is this large, built with Go 1.27.0 as `CGO_ENABLED=0 go build -trimpath -ldflags '-s -w'`:

| `Options.Stdlib` | darwin/arm64 | linux/amd64 |
|---|---|---|
| none (the library is on disk, in `Path`) | 33.4 MB | 36.3 MB |
| `stdlib.FS` | 51.7 MB | 54.5 MB |
| a package from `orochi-stdlib`, for a program that imports nothing (below) | 40.2 MB | 43.1 MB |
| the same with `-pyc=false`, and without SQLite and TLS (below): the smallest | 27.4 MB | 30.2 MB |

An empty `main` is 1.2 MB. A program that already uses `net/http` shares Go's network and TLS code with orochi: `net/http` alone is 5.6 MB on darwin/arm64, and with orochi and `stdlib.FS` it is 53.1 MB (55.5 MB on linux/amd64).

!!! info "A release, or another commit"
    `stdlib.FS` holds the library's sources, 4.9 MB deflated. A release (a tag such as `v0.24.0`, which `go get github.com/i2y/orochi@latest` gives you) also holds their compiled bytecode, in `stdlib/bytecode/lib-pyc.zip`: 13.1 MB, stored uncompressed so that an import reads it directly. Other commits of `main` do not have that file. A program built from one is as if it had been built with [`orochi_nobytecode`](#leave-out-the-bytecode).

## Only the modules a program needs

If your program runs known Python code, embed only the modules that code can import:

```console
$ go run github.com/i2y/orochi/cmd/orochi-stdlib -o pystdlib main.py
```

This writes a Go package `pystdlib` next to your code. Use it instead of `stdlib.FS`:

```go
interp, err := orochi.New(orochi.Options{Stdlib: pystdlib.FS})
```

How it chooses the modules:

- It reads the imports of the files you name, and of each module it chooses, with Python's `ast` module. That includes imports inside functions and `try` blocks, and `importlib.import_module("name")` with a constant name.
- It adds the modules that every interpreter needs to start.
- It lists every chosen module, its size and why it was chosen in `pystdlib/modules.txt`.

It compiles the bytecode of the modules it chooses, unless you pass `-pyc=false`. Even a program that imports nothing gets 169 of the 599 modules (6.6 MB with bytecode, 1.2 MB without), because the start-up modules import others inside their functions. That program is still 11.5 MB smaller than with `stdlib.FS` from a release: 40.2 MB instead of 51.7 MB on darwin/arm64 (the table above).

!!! warning "Imports it cannot see"
    The analysis cannot see an import whose name is computed at run time, such as `importlib.import_module(name)`. Codecs are found that way too: `open(path, encoding="latin-1")` imports `encodings.latin_1`, and UTF-8 is the only codec among the start-up modules. Importing a module that is not in the package raises `ModuleNotFoundError`. Add such modules with `-include encodings.latin_1,csv` (`pkg.*` adds a whole package, `encodings.*` all the codecs). Or let `-run "main.py args"` run the program once and record what it imports; it sees only the paths that run takes. `-h` lists the other flags.

!!! warning "Only for code you know when you build"
    Do not trim the library for code that you do not know in advance: the code that an AI agent writes, which `Executor`, `RunCode` and the `mcpserver` package run (their library is `ExecOptions.Stdlib`, and in a child process the argument of `ChildMain`), or scripts that your users write. Such code may import any module, and an import of a module you left out fails with `ModuleNotFoundError`. Give it `stdlib.FS`.

## Leave out the bytecode

The build tag `orochi_nobytecode` leaves the compiled bytecode out of `stdlib.FS`, and out of the `orochi` command. All modules are still there:

```console
$ go build -tags orochi_nobytecode ./...
```

The program of the table above is then 13.2 MB smaller, 38.6 MB on darwin/arm64, and its interpreters compile a module when it is first imported. This is how long it takes to start an interpreter and run one line (darwin/arm64, the median of 15 runs):

| | `pass` | `import asyncio` |
|---|---|---|
| with the bytecode | 4 ms | 26 ms |
| `orochi_nobytecode` | 7 ms | 364 ms |
| `orochi_nobytecode`, with a `StdlibCacheDir` that has the modules | 4 ms | 60 ms |

So set `StdlibCacheDir` for such a program: it then compiles each module only once on a machine. The `orochi` command has a cache directory of its own. The tag changes nothing for a package from `orochi-stdlib`, which has `-pyc=false` for this.

## Leave out SQLite or TLS

Two built-in modules are large: `_sqlite3`, with the SQLite engine, and `_ssl`, with Go's TLS code. Leave them out with build tags when your program does not need them:

```console
$ go build -tags orochi_nosqlite,orochi_nossl ./...
```

`import sqlite3` and `import ssl` then fail with `ModuleNotFoundError`. What they save, measured as in the table above:

| Tags | darwin/arm64 | linux/amd64 |
|---|---|---|
| `orochi_nosqlite` | 4.2 MB | 4.2 MB |
| `orochi_nossl` | 3.1 MB | 3.3 MB |
| both | 7.4 MB | 7.5 MB |

A program that already uses Go's TLS, as `net/http`'s HTTPS client does, keeps that code: there `orochi_nossl` saves 1.4 MB, and both tags 5.6 MB.
