# Install and run

## Install

You need [Go](https://go.dev/dl/) 1.27 or later. That is all: orochi brings its own copy of Python's standard library.

```console
$ go install github.com/i2y/orochi/cmd/orochi@v0.10
```

This puts the `orochi` command in Go's `bin` directory, `$(go env GOPATH)/bin`, which is usually `~/go/bin`. Make sure that directory is on your `PATH`, then check:

```console
$ orochi -V
Python 3.14.6
```

`-V` prints the version of Python, as `python3 -V` does. `-VV` prints orochi's version too:

```console
$ orochi -VV
Python 3.14.6 (orochi v0.10.11) [Go go1.27.5]
```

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

The interactive prompt is the same one that CPython 3.14 has, with colors, multi-line editing, completion and history. [The interactive prompt](../guide/command.md#the-interactive-prompt) lists its keys.

You can check which Python you are talking to:

```pycon
>>> import sys
>>> sys.version
'3.14.6 (orochi v0.10.11) [Go go1.27.5]'
>>> sys.implementation.name
'orochi'
```

## What is different from `python3`

Most Python code runs unchanged. The main differences:

- **No C extensions.** Packages that ship compiled C code, such as NumPy, pandas or lxml, cannot be imported. Pure-Python packages work. See [Packages and tools](../guide/packages.md).
- **The standard library is built in.** The standard library is inside the binary, so there is no `Lib/` directory on disk. Compiled bytecode is cached in your user cache directory.
- **Memory use.** An empty process takes about 35 MB, against CPython's 15 MB. The command trades memory for speed by running Go's garbage collector less often (`GOGC=500`). Set the `GOGC` environment variable to change that.

[Compatibility](../reference/compatibility.md) has the details.

## Platforms

| Platform | State |
|---|---|
| macOS on Apple silicon | Main development platform; fully tested |
| Linux, arm64 and x86-64 | Tested |
| macOS on Intel, Windows | Builds, but not tested yet |

## Make the binary smaller

The binary of v0.10.0 is about 60 MB on darwin/arm64. The standard library takes about 17 MB of it, SQLite about 6 MB and TLS about 4 MB. Leave out what you do not need:

```console
$ go build -ldflags='-s -w' ./cmd/orochi                     # no symbol table: about 47 MB
$ go build -tags orochi_nosqlite,orochi_nossl ./cmd/orochi   # without sqlite3 and ssl: about 49 MB
```

For the size of a Go program that embeds orochi, and for embedding only the standard-library modules it uses, see [The standard library](../guide/stdlib.md#how-much-it-adds-to-your-binary).

## Next steps

- [Embed orochi in a Go program](embed.md)
- [Use venv, pip and pytest](../guide/packages.md)
- [Learn all the command's options](../guide/command.md)
