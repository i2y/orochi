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
| none (the library is on disk, in `Path`) | 32.4 MB | 35.0 MB |
| `stdlib.FS` | 50.8 MB | 53.2 MB |
| a package from `orochi-stdlib`, for a program that imports nothing (below) | 39.3 MB | 41.8 MB |
| the same with `-pyc=false`, and without SQLite and TLS (below): the smallest | 26.4 MB | 28.8 MB |

An empty `main` is 1.2 MB. A program that already uses `net/http` shares Go's network and TLS code with orochi: `net/http` alone is 5.6 MB on darwin/arm64, and with orochi and `stdlib.FS` it is 52.2 MB (54.4 MB on linux/amd64).

!!! info "A release, or another commit"
    `stdlib.FS` holds the library's sources, 4.9 MB deflated. A release (a tag such as `v0.17.0`, which `go get github.com/i2y/orochi@latest` gives you) also holds their compiled bytecode, in `stdlib/bytecode/lib-pyc.zip`: 13.1 MB, stored uncompressed so that an import reads it directly. Other commits of `main` do not have that file. A program built from one is about 13 MB smaller (37.6 MB with `stdlib.FS` on darwin/arm64), and its interpreters compile each module the first time it is imported, keeping the result in `StdlibCacheDir` if you set one.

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

It compiles the bytecode of the modules it chooses, unless you pass `-pyc=false`. Even a program that imports nothing gets 169 of the 599 modules (6.6 MB with bytecode, 1.2 MB without), because the start-up modules import others inside their functions. That program is still 11.5 MB smaller than with `stdlib.FS` from a release: 39.3 MB instead of 50.8 MB on darwin/arm64 (the table above).

!!! warning "Imports it cannot see"
    The analysis cannot see an import whose name is computed at run time, such as `importlib.import_module(name)`. Codecs are found that way too: `open(path, encoding="latin-1")` imports `encodings.latin_1`, and UTF-8 is the only codec among the start-up modules. Importing a module that is not in the package raises `ModuleNotFoundError`. Add such modules with `-include encodings.latin_1,csv` (`pkg.*` adds a whole package, `encodings.*` all the codecs). Or let `-run "main.py args"` run the program once and record what it imports; it sees only the paths that run takes. `-h` lists the other flags.

!!! warning "Only for code you know when you build"
    Do not trim the library for code that you do not know in advance: the code that an AI agent writes, which `Executor`, `RunCode` and the `mcpserver` package run (their library is `ExecOptions.Stdlib`, and in a child process the argument of `ChildMain`), or scripts that your users write. Such code may import any module, and an import of a module you left out fails with `ModuleNotFoundError`. Give it `stdlib.FS`.

## Leave out SQLite or TLS

Two built-in modules are large: `_sqlite3`, with the SQLite engine, and `_ssl`, with Go's TLS code. Leave them out with build tags when your program does not need them:

```console
$ go build -tags orochi_nosqlite,orochi_nossl ./...
```

`import sqlite3` and `import ssl` then fail with `ModuleNotFoundError`. What they save, measured as in the table above:

| Tags | darwin/arm64 | linux/amd64 |
|---|---|---|
| `orochi_nosqlite` | 4.2 MB | 4.2 MB |
| `orochi_nossl` | 3.2 MB | 3.4 MB |
| both | 7.4 MB | 7.6 MB |

A program that already uses Go's TLS, as `net/http`'s HTTPS client does, keeps that code: there `orochi_nossl` saves 1.4 MB, and both tags 5.6 MB.
