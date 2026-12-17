# Go and Python together

This guide covers what you need once the [tutorial](../start/embed.md) works: the pieces of the API, values in both directions, calls in both directions, output, and threads.

## The pieces

```mermaid
flowchart LR
    G[Your Go code] -->|New| I[Interpreter]
    I -->|Run| T[Thread]
    T -->|Eval, Call, Attr, ...| O[(Python objects)]
    O -->|ToGo| G
    P[Python code] -->|import host| M[Host module<br/>your Go functions]
```

| Piece | What it is |
|---|---|
| `Interpreter` | A complete Python interpreter, with its own modules, globals and lock. Make one with `orochi.New`, and `Close` it when done. |
| `Thread` | Your handle while you hold the interpreter's lock, inside `Interpreter.Run`. All operations on objects are methods of `Thread`. |
| `Object` | A Python object. Go's garbage collector frees it; there is nothing to release. |
| `Module` | A module of Go functions and values that Python code imports. |

`Interpreter.Exec`, `Eval`, `Import`, `RunFile` and `RunModule` are shortcuts for one operation each. Use `Run` when you need several steps or want to work with the objects:

```go
err := interp.Run(ctx, func(t *orochi.Thread) error {
	// Everything here runs with the interpreter's lock held.
	// Python threads of this interpreter wait until the function returns.
	return t.Exec("x = 42")
})
```

## Values

`Thread.FromGo` makes Python objects from Go values, and `Thread.ToGo` fills Go values from Python objects:

| Go | Python |
|---|---|
| `bool` | `bool` |
| `int`, `int64`, `uint8`, ... | `int` |
| `*big.Int` | `int` (any size) |
| `float64`, `float32` | `float` |
| `string` | `str` |
| `[]byte` | `bytes` |
| slices and arrays | `list` (`ToGo` also takes tuples) |
| `map[string]T` | `dict` |
| structs | `dict` (fields are matched by a `python:"..."` tag or by name) |
| `nil` | `None` |

For single values there are direct methods, such as `t.Int(obj)`, `t.Float(obj)`, `t.String(obj)` and `t.NewStr("...")`. `t.Repr(obj)` and `t.Str(obj)` give the text that `repr()` and `str()` would.

## Calling Python from Go

Get the function as an attribute, then call it:

```go
err := interp.Run(ctx, func(t *orochi.Thread) error {
	t.Exec("def area(w, h):\n    return w * h\n")

	area, err := t.Attr(t.Main(), "area") // (1)!
	if err != nil {
		return err
	}
	res, err := t.Call(area, t.NewInt(3), t.NewInt(4))
	if err != nil {
		return err
	}
	n, _ := t.Int(res) // 12
	fmt.Println(n)
	return nil
})
```

1. `t.Main()` is the `__main__` module, where `Exec` and `Eval` run.

For keyword arguments, use `CallKw`. For methods, use `CallMethod`. To use a module, call `t.Import("json")`:

```go
json, _ := t.Import("json")
dumps, _ := t.Attr(json, "dumps")
data, _ := t.FromGo(map[string]any{"area": 12})
text, _ := t.CallKw(dumps, []orochi.Object{data}, map[string]orochi.Object{"indent": t.NewInt(2)})
```

## Calling Go from Python

### The easy way: `FuncOf`

`FuncOf` wraps an ordinary Go function. Arguments and results are converted for you. A non-nil `error` result becomes a Python `RuntimeError`:

```go
check := orochi.FuncOf("check", func(n int) (int, error) {
	if n < 0 {
		return 0, errors.New("negative")
	}
	return n * 2, nil
})
host := orochi.NewModule("host", orochi.Members{
	"check":   check,
	"version": "1.0", // plain values work too
})
```

```python
import host
host.check(21)   # 42
host.check(-1)   # RuntimeError: negative
host.version     # '1.0'
```

### Full control: `Func`

`Func` gives your function the `Thread` and the raw arguments. Use it to raise a specific exception, or to read keyword arguments with `args.Keyword`:

```go
divide := orochi.Func("divide", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
	var a, b float64
	if err := args.Unpack("divide", &a, &b); err != nil {
		return orochi.None, err // a TypeError for bad arguments
	}
	if b == 0 {
		zde, err := t.Eval("ZeroDivisionError")
		if err != nil {
			return orochi.None, err
		}
		return orochi.None, t.Raise(zde, "cannot divide by zero")
	}
	return t.FromGo(a / b)
})
```

### Go code that blocks

While a host function runs, it holds the interpreter's lock, and the other Python threads of that interpreter wait. When your function waits for something slow, such as the network, a disk or a channel, release the lock around the wait with `Detach`:

```go
fetch := orochi.Func("fetch", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
	var body string
	t.Detach(func() {
		body = slowHTTPGet() // other Python threads run meanwhile
	})
	return t.FromGo(body)
})
```

Do not touch Python objects inside the function given to `Detach`.

## Output and input

By default, Python's `print` writes to your process's standard output. To capture it, give the interpreter an `io.Writer`:

```go
var out bytes.Buffer
interp, err := orochi.New(orochi.Options{
	Stdlib: stdlib.FS,
	Stdout: &out,
	Stderr: &out,
})
```

!!! warning "Output is buffered, as in CPython"
    When standard output is not a terminal, Python buffers it, so the text may not be in `out` right after `Exec` returns. It arrives when the buffer fills, when the code calls `sys.stdout.flush()`, or when you `Close` the interpreter. Call `sys.stdout.flush()` at the end of your code when you need the output at once.

`Options.Stdin` gives the code a reader for `input()` and `sys.stdin`.

## Arguments, environment and import path

A new interpreter is isolated. Give it what it needs:

```go
interp, err := orochi.New(orochi.Options{
	Stdlib: stdlib.FS,
	Args:   []string{"tool.py", "--verbose"},  // sys.argv
	Env:    []string{"LANG=C.UTF-8"},          // os.environ
	Path:   []string{"./plugins"},             // sys.path, before the standard library
	Site:   true,                              // import site, as python3 does
})
```

## Many interpreters

You can open as many interpreters as you like. Each has its own modules, globals and lock, so they run in parallel on different goroutines. See [Interpreters in parallel](parallel.md).

A few things belong to the whole process, so interpreters share them: the working directory, environment variables at the OS level, signals, resource limits and Go's heap. The [Go API reference](../go-api.md#process-wide-state) lists them.
