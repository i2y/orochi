# Extension modules in Go

When a part of a Python program is too slow, or a Go library already does what it needs, write that part in Go. `orochi-build` makes an `orochi` command that has your Go package in it as a Python module, as a C extension is a module of CPython.

| You have | Use |
|---|---|
| A Python program, and Go code that it should call | An extension module, on this page |
| A Go program that runs Python code | [`Options.Modules`](go-python.md): the same kind of module, without a build step of its own |
| A Python program whose own functions are slow | [`orochi-compile`](compile.md), which compiles them as they are |

You need the `go` command, 1.27 or later.

```console
$ go install github.com/i2y/orochi/cmd/orochi-build@latest
```

## Write a module

An extension module is a Go package with a variable `Module`. Make a folder for it:

```console
$ mkdir fastgeo && cd fastgeo
$ go mod init example.com/fastgeo
$ go get github.com/i2y/orochi@latest
```

```go title="fastgeo/fastgeo.go"
package fastgeo

import (
	"math"

	"github.com/i2y/orochi"
)

// Module is the Python module fastgeo.
var Module = orochi.NewModule("fastgeo", orochi.Members{
	"distance": orochi.FuncOf("distance", distance).
		Signature("lat1, lon1, lat2, lon2, *, radius=6371000.0").
		Doc("Return the metres between two places, given in degrees."),
})

func distance(lat1, lon1, lat2, lon2, radius float64) float64 {
	const degree = math.Pi / 180
	a := math.Sin((lat2 - lat1) * degree / 2)
	b := math.Sin((lon2 - lon1) * degree / 2)
	h := a*a + math.Cos(lat1*degree)*math.Cos(lat2*degree)*b*b
	return 2 * radius * math.Asin(math.Sqrt(h))
}
```

Build an `orochi` with it, from the folder above, and run Python code:

```console
$ cd ..
$ orochi-build -with ./fastgeo -o orochi-geo
$ ./orochi-geo -c 'import fastgeo; print(round(fastgeo.distance(35.68, 139.77, 34.69, 135.50)))'
403326
```

`orochi-geo` is the whole `orochi` command: it runs scripts, the REPL, `-m pip` and the rest as `orochi` does, in one file that needs neither Go nor Python on the machine that runs it. After a change of the Go code, run `orochi-build` again. It takes a second or two, as only your package is compiled.

`Signature` declares the parameters as a `def` of Python does, so `fastgeo.distance(..., radius=1737400.0)` works too, and `help(fastgeo.distance)` shows them. [Go and Python together](go-python.md#keyword-arguments-and-default-values) has the rules, and shows how to [raise exceptions](go-python.md#raise-the-right-exception), of your own types too.

`-with` can be given more than once. It takes a folder, which starts with `./`, `../` or `/`, or the import path of a published package:

```console
$ orochi-build -with ./fastgeo -with example.com/shapes@v1.2.0 -o orochi-geo
```

## Use it in a virtual environment

`-venv` puts the binary into a virtual environment, as its interpreter:

```console
$ orochi -m venv .venv
$ orochi-build -with ./fastgeo -venv .venv
$ .venv/bin/python -c 'import fastgeo'
```

The commands in `.venv/bin` then have the module too, and so do the processes that they start with `sys.executable`. `orochi-build` can be run again for the same environment. The environment must be one of Python 3.15, made by `orochi -m venv` or uv, say. `-venv` does not work on Windows. Use `-o` there.

## Objects that Python code keeps

[Go and Python together](go-python.md) shows how to write functions and classes. It is all the same for an extension module, with one difference: the objects of an extension belong to the Python program, not to your Go code. So give the classes `Owned`:

```go
type track struct{ points [][2]float64 }

var trackClass = orochi.NewClass(orochi.ClassDef[*track]{
	Name:  "Track",
	Owned: true,
	New: func(t *orochi.Thread, args orochi.Args) (*track, error) {
		return &track{}, nil
	},
	Signatures: map[string]string{"__new__": "", "add": "lat, lon"},
	Methods: map[string]orochi.Method[*track]{
		"add": func(t *orochi.Thread, tr *track, args orochi.Args) (orochi.Object, error) {
			var lat, lon float64
			if err := args.Unpack("add", &lat, &lon); err != nil {
				return orochi.Object{}, err
			}
			tr.points = append(tr.points, [2]float64{lat, lon})
			return orochi.None, nil
		},
	},
	Attrs: map[string]orochi.Attr[*track]{
		"length": {Get: func(t *orochi.Thread, tr *track) (orochi.Object, error) {
			sum := 0.0
			for i := 1; i < len(tr.points); i++ {
				a, b := tr.points[i-1], tr.points[i]
				sum += distance(a[0], a[1], b[0], b[1], 6371e3)
			}
			return t.NewFloat(sum), nil
		}},
	},
})
```

Add `"Track": trackClass` to the members of the module, and Python code makes and keeps tracks as it likes:

```python
import fastgeo

track = fastgeo.Track()
track.add(35.68, 139.77)
track.add(34.69, 135.50)
print(round(track.length))
```

Without `Owned`, an object is bound to your Go value only until the thread that made it ends. That is right for a Go program that lends its values to Python code, and wrong here: an object that a worker thread made would raise `ReferenceError` in the main thread.

## Work that takes long

A function holds the GIL while it runs, as a C function does, so no other Python thread runs. Release it around work that takes longer than about a millisecond, and around every wait, with [`Detach`](go-python.md): then Python threads call your function in parallel, on as many processors as there are. A function that asyncio code should `await` is an [`AsyncFunc`](go-python.md).

A call of a Go function takes between two and nine times as long as a call of a Python function: least for a method of a `Class`, a little more for `Func`, most for `FuncOf`, which converts the arguments by their Go types. So give each call a whole piece of work, a list and not one of its elements. Large numeric data goes back and forth fastest as an `array.array` or a `memoryview`, whose [memory your function uses without a copy](go-python.md#large-data-without-a-copy).

## A module with Python files

Many extensions are a Python package with a part in Go. Give the module a dotted name:

```go
var Module = orochi.NewModule("fastgeo._native", orochi.Members{
	"distance": orochi.FuncOf("distance", distance),
})
```

```python title="fastgeo/__init__.py"
from ._native import distance

def total(points):
    return sum(distance(*a, *b) for a, b in zip(points, points[1:]))
```

The Python files are on `sys.path`, as those of any package. To publish them, make a pure-Python wheel of them. `orochi-build` does not put them into the binary. [`orochi-compile`](#in-a-compiled-program) does, as files of the program.

## Publish one

A published extension is a Go package in a repository, with a version tag. Nothing has to be built or uploaded for each system: `orochi-build` fetches the source and builds it for the machine it runs on, or for another one with `GOOS` and `GOARCH`.

The `go.mod` of an extension requires a version of orochi. `orochi-build` builds with the version of orochi that it has itself, which `orochi-build -version` prints. An extension that requires a later one is an error that names it:

```text
orochi-build: example.com/shapes@v1.2.0 requires github.com/i2y/orochi v0.18.0, and this orochi-build builds with v0.17.1: use the orochi-build of v0.18.0, or a version of the extension for v0.17.1
```

So require the oldest version of orochi that has what your extension uses.

## In a compiled program

`orochi-compile` takes `-with` too, for a program that [becomes one binary](compile.md):

```console
$ orochi-compile -with ./fastgeo -o app app.py
```

## In code from AI agents

The code of an agent sees no extension module until you name it. For [MCP clients](mcp.md), that is a flag of an `orochi` that `orochi-build` made:

```console
$ claude mcp add orochi -- /path/to/orochi-geo --mcp --allow-module fastgeo
```

In a Go program, `ExecOptions.Modules` of an [`Executor`](agents.md) takes the modules. With the `ChildProcess` backend, the child is a program that has them, such as `orochi-geo`, and `Modules` names those that the session may use:

```go
e, err := orochi.NewExecutor(orochi.ExecOptions{
	Backend: orochi.ChildProcess,
	Command: []string{"/path/to/orochi-geo"},
	Modules: []*orochi.Module{fastgeo.Module},
})
```

!!! warning "The sandbox does not hold your Go code"
    orochi's sandbox checks what Python code does. A Go function of an extension can open any file that the process can. With `ChildProcess`, and so with `--allow-module`, the operating system confines the whole process to the sandbox, which holds Go code too, but the limits on tool calls do not count the calls of an extension. Give an agent functions that compute as extension modules, and functions that reach outside as [tools](agents.md).

## Good to know

- **A panic ends the process**, as a crash in a C extension does. Return an `error` instead: it becomes a [Python exception](go-python.md#raise-the-right-exception).
- **Other interpreters.** The interpreters of `concurrent.interpreters` cannot import extension modules. The processes of `multiprocessing` can.
- **Build tags.** `orochi-build` runs `go build` in your environment, so `GOFLAGS=-tags=orochi_nopydantic` leaves Pydantic's core out of the binary, as it does for [orochi itself](../start/install.md).
- **`replace` directives** in the `go.mod` of an extension do not apply to the build, which is how Go treats every module but the main one. `orochi-build` prints a note when there are some.
- **Your own `main`.** The program that `orochi-build` writes is short. Write it yourself when you want it in your repository, or with more in it:

    ```go
    package main

    import (
    	"example.com/fastgeo"
    	"github.com/i2y/orochi/command"
    )

    func main() { command.Main(fastgeo.Module) }
    ```

    Copy `cmd/orochi/default.pgo` of orochi beside it: the compiler takes it as the profile of the build, and without it the interpreter is slower.
