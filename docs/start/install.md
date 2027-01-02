# Install and run

## Install

You need [Go](https://go.dev/dl/) 1.27 or later. That is all: orochi brings its own copy of Python's standard library.

```console
$ go install github.com/i2y/orochi/cmd/orochi@latest
```

This puts the `orochi` command in Go's `bin` directory, `$(go env GOPATH)/bin`, which is usually `~/go/bin`. Make sure that directory is on your `PATH`, then check:

```console
$ orochi -V
Python 3.15.3
```

`-V` prints the version of Python, as `python3 -V` does. `-VV` prints orochi's version too:

```console
$ orochi -VV
Python 3.15.3 (orochi v0.25.0) [Go go1.27.5]
```

Without Go, `pip` installs the same command, on macOS with Apple silicon and on Linux:

```console
$ pip install orochi-sandbox
```

With uv, `uvx --from orochi-sandbox orochi` runs it without an installation. The package is also [a sandbox for Python programs](../guide/python.md).

!!! tip "One file, no dependencies"
    The binary needs nothing else on the machine it runs on. You can copy it to another computer of the same kind, a Mac to a Mac or a Linux machine to a Linux machine, and run it there.

## Run Python

`orochi` works like `python3`, with the same options:

```console
$ orochi -c 'print("hello")'                      # run a line of code
hello
$ orochi script.py arg1 arg2                      # run a script
$ orochi -m http.server                           # run a module
$ orochi                                          # start the interactive prompt
```

The interactive prompt is the same one that CPython 3.15 has, with colors, multi-line editing, completion and history. [The interactive prompt](../guide/command.md#the-interactive-prompt) lists its keys.

You can check which Python you are talking to:

```pycon
>>> import sys
>>> sys.version
'3.15.3 (orochi v0.25.0) [Go go1.27.5]'
>>> sys.implementation.name
'orochi'
```

## Make one executable

`orochi.bundle` puts a program and its packages into one file, in about a quarter of a second:

```console
$ orochi -m orochi.bundle -o app app.py
$ ./app
```

The machine that runs `app` needs neither Python nor orochi. Making it needs no Go: the command from `pip` [does it too](../guide/bundle.md#with-pip-without-go). [One executable of a program](../guide/bundle.md) has more.

## Compile a program

`orochi-compile` turns a Python program into one executable, and translates its functions and loops to Go:

```console
$ go install github.com/i2y/orochi/cmd/orochi-compile@latest
$ orochi-compile -o app app.py
$ ./app
```

The program needs no type annotations. The machine that runs `app` needs neither Python nor orochi. [Compile a program](../guide/compile.md) has an example and says what compiles.

## What is different from `python3`

Most Python code runs unchanged. The main differences:

- **No C extensions.** Packages that ship compiled C code, such as NumPy, pandas or lxml, cannot be imported. Pure-Python packages work. See [Packages and tools](../guide/packages.md). For your own code, there are [extension modules in Go](../guide/extensions.md).
- **The standard library is built in.** The standard library is inside the binary, so there is no `Lib/` directory on disk. Compiled bytecode is cached in your user cache directory.
- **Memory use.** An empty process takes about 30 MB, against CPython's 13 MB. While a program runs, the command chooses how often Go's garbage collector runs, by the size of the program's data and by how fast it allocates. Set the `GOGC` environment variable to choose yourself: a lower value uses less memory and takes a little more time.

[Compatibility](../reference/compatibility.md) has the details.

## Platforms

| Platform | State |
|---|---|
| macOS on Apple silicon | Main development platform; fully tested |
| Linux, arm64 and x86-64 | Tested |
| macOS on Intel | Builds, but not tested yet |
| Windows | [Does not work yet](../project/faq.md#does-it-run-on-windows) |

## Make the binary smaller

The binary is about 78 MB on darwin/arm64. The standard library takes about 18 MB of it, SQLite about 6 MB, `pydantic_core` about 4 MB, the web server `orochi.serve` about 2.5 MB, the PostgreSQL driver asyncpg about 1 MB (`orochi_noasyncpg` leaves it out), cryptography about 0.8 MB (`orochi_nocryptography`), rpds-py about 0.2 MB (`orochi_norpds`), and TLS, which the web server uses too, about 4 MB. Leave out what you do not need:

```console
$ go build -ldflags='-s -w' ./cmd/orochi    # no symbol table: about 60 MB
$ go build -tags orochi_nopydantic,orochi_noserve ./cmd/orochi    # about 72 MB
$ go build -tags orochi_nosqlite,orochi_nossl,orochi_nopydantic,orochi_noserve ./cmd/orochi    # about 62 MB
```

For the size of a Go program that embeds orochi, and for embedding only the standard-library modules it uses, see [The standard library](../guide/stdlib.md#how-much-it-adds-to-your-binary).

## Next steps

- [Develop a project with uv, from the first file to an executable](project.md)
- [Embed orochi in a Go program](embed.md)
- [Compile a program to an executable](../guide/compile.md)
- [Use venv, pip and pytest](../guide/packages.md)
- [Learn all the command's options](../guide/command.md)
