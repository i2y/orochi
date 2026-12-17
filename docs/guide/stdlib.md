# The standard library

orochi carries CPython 3.14.6's pure-Python standard library inside its binary. The C parts of CPython's library, such as `_json`, `_pickle`, `_sre` (regular expressions), `_decimal`, `_sqlite3`, `_ssl`, `_lzma` and `_bz2`, are translated to Go and built in. Ordinary imports just work:

```python
import json, re, sqlite3, decimal, asyncio, http.client, zipfile, ssl
```

## In the `orochi` command

The command always has the whole library. The first time a module is imported, its compiled bytecode is cached in your user cache directory, under `orochi`. Release builds already contain the compiled bytecode of the standard library.

Left out: the test suites, `idlelib`, `tkinter` and `turtledemo`. A few modules that need C libraries orochi does not have are missing, such as `ctypes`, `readline` and `curses`. See [Compatibility](../reference/compatibility.md#missing).

## In your Go program

`Options.Stdlib` takes the library as an `fs.FS`. The package `github.com/i2y/orochi/stdlib` has all of it:

```go
interp, err := orochi.New(orochi.Options{Stdlib: stdlib.FS})
```

Your program embeds the library only if it imports that package. Without `Stdlib`, only built-in modules can be imported.

To keep compiled bytecode between runs of your program, give the interpreter a cache directory:

```go
interp, err := orochi.New(orochi.Options{
	Stdlib:         stdlib.FS,
	StdlibCacheDir: filepath.Join(userCacheDir, "myapp", "orochi"),
})
```

## Only the modules a program needs

The whole library adds about 14 MB to your binary. If your program runs known Python code, embed only the modules that code can import:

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

Even a program that imports nothing gets 163 of the 561 modules (6.1 MB with bytecode). That is because the start-up modules import others inside their functions.

!!! warning "Imports it cannot see"
    An import whose name is computed at run time (`importlib.import_module(name)`) is invisible to the analysis. Importing a module that is not in the package raises `ModuleNotFoundError`. Add such modules with `-include json,csv` (`pkg.*` adds a whole package), or let `-run "main.py args"` run the program once and record what it imports. `-h` lists the other flags.

## Leave out SQLite or TLS

Two built-in modules are large, `_sqlite3` (about 6 MB) and `_ssl` (about 4 MB). Leave them out with build tags when your program does not need them:

```console
$ go build -tags orochi_nosqlite,orochi_nossl ./...
```

`import sqlite3` and `import ssl` then fail with `ModuleNotFoundError`.
