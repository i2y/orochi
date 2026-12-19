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
| `Class` | A Python type whose objects are your Go values, which Python code reaches only through the attributes and methods you declare. |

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

Conversion copies. A struct becomes a new `dict`, so a change that Python code makes to the dict does not change your struct until you convert it back. To give Python code the Go value itself, use a [`Class`](#go-values-as-python-objects).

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

## Go values as Python objects

A `Class` is a Python type whose objects refer to your Go values, without copying them. Python code reaches a value only through the attributes and methods that the class declares, and every change it makes goes straight to your Go value. Use it when Python code works on Go data, such as a metric that a plugin transforms.

Declare the class once, in a package variable:

```go
type point struct{ X, Y float64 }

var pointClass = orochi.NewClass(orochi.ClassDef[*point]{
	Name: "Point",
	Attrs: map[string]orochi.Attr[*point]{
		"x": {
			Get: func(t *orochi.Thread, p *point) (orochi.Object, error) { return t.FromGo(p.X) },
			Set: func(t *orochi.Thread, p *point, v orochi.Object) error {
				x, err := t.Float(v)
				if err != nil {
					return err
				}
				p.X = x
				return nil
			},
		},
		// No Set: read-only.
		"y": {Get: func(t *orochi.Thread, p *point) (orochi.Object, error) { return t.FromGo(p.Y) }},
	},
	Methods: map[string]orochi.Method[*point]{
		"norm": func(t *orochi.Thread, p *point, args orochi.Args) (orochi.Object, error) {
			return t.FromGo(math.Hypot(p.X, p.Y))
		},
	},
})
```

Then give Python code a value with `Bind`, inside a `Run`:

```go
pt := &point{X: 3, Y: 4}
err := interp.Run(ctx, func(t *orochi.Thread) error {
	move, err := t.Eval("move") // a Python function
	if err != nil {
		return err
	}
	obj, err := pointClass.Bind(t, pt)
	if err != nil {
		return err
	}
	_, err = t.Call(move, obj)
	return err
})
// pt.X is now 4.
```

```python
def move(p):
    p.x += 1          # sets pt.X through Set
    print(p.norm())   # 5.656854249492381
```

`p.y = 0` would raise `AttributeError`, because `y` has no `Set`. To let Python code name the type, for `isinstance` for example, put the class in a host module: `orochi.NewModule("geo", orochi.Members{"Point": pointClass})`.

### When a binding ends

A binding ends when the `Run` that made it returns, or earlier, at `pointClass.Release(t, obj)`.

After that, Python code that kept the object, in a global, a closure or a thread, gets `ReferenceError` when it uses it, as with a dead `weakref.proxy`. So Python code cannot reach your Go value after you are done with it. While the binding lasts, `pointClass.Value(t, obj)` gives the Go value back.

Some bindings end at other times:

- **Views:** a value bound inside a function of the class belongs to the object whose function bound it. An example is a `tags` attribute whose `Get` binds a view of the same metric. The view ends when that object's binding ends.
- **Python threads:** a value bound in a host function that a Python thread calls ends when that thread ends.
- **Executor:** a value bound during an `Execute` of an `Executor` ends at the end of the `Execute`.

### Mappings

With `ClassDef.Mapping`, objects behave like a `dict`: `m[key]`, `key in m`, `len(m)`, iteration, and the methods of `collections.abc.Mapping` (`get`, `keys`, `items`, `values`). When you give both `Set` and `Delete`, they also have the methods of `MutableMapping` (`pop`, `update`, `setdefault` and the rest).

### What Python code can do with it

Python code can do only what you declare, and that holds for sandboxed code too:
- the objects have no `__dict__`;
- the type cannot be subclassed;
- copy and pickle refuse the objects;
- Python code cannot make objects unless the class has `New`.

Your functions run with the interpreter's lock held, sometimes on the goroutine of a Python thread. So do not change a bound value from another goroutine. Change it in a `Run`, in a host function, or after the binding ends.

### Speed

Binding costs much less than copying. Take a metric whose `tags` and `fields` attributes are views that `Get` binds, and a Python function that computes one field from two others and lowercases one tag:

- In one `Run`, binding the metric, calling the function and releasing the metric takes 0.40 µs and 15 allocations.
- Converting the metric to a `dict` with `FromGo`, the same call, and converting the result back with `ToGo` take 2.39 µs and 84 allocations.
- With a `Run` of its own for each metric, binding and calling take 2.20 µs, most of it the cost of the `Run`. So bind the values of a batch in one `Run`.

These are `BenchmarkClassBind`, `BenchmarkClassConvert` and `BenchmarkClassBindRun` in `class_test.go`, on an Apple M4 Max with Go 1.27.0.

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
