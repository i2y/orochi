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

### Keyword arguments and default values

Go does not tell the names of a function's parameters, so `host.check(n=21)` is a `TypeError`. `Signature` declares them, as the parentheses of a `def` do:

```go
"scale": orochi.FuncOf("scale", scale).
	Signature("value, /, factor=2.0, *, unit=None").
	Doc("Return value times factor, as a text with its unit."),
```

```go
func scale(value, factor float64, unit *string) string {
	text := fmt.Sprint(value * factor)
	if unit != nil {
		text += " " + *unit
	}
	return text
}
```

```python
host.scale(4)                      # '8'
host.scale(4, unit="km")           # '8 km'
host.scale(4, factor=0.5)          # '2'
host.scale()                       # TypeError: scale() missing 1 required positional argument: 'value'
help(host.scale)                   # scale(value, /, factor=2.0, *, unit=None) ...
```

Your Go function gets a value for each parameter, in the order of the declaration, whichever way the call gave it. The default values are literals: numbers, texts, `bytes`, `None`, `True`, `False` and tuples of these. For `None`, use a pointer as the parameter: it is `nil` then. `*args` and `**kwargs` cannot be declared. `Signature` and `Doc` work with `Func`, `AsyncFunc` and `AsyncFuncOf` too.

### Raise the right exception

An ordinary Go `error` becomes a `RuntimeError`. To raise another exception, make the error with its type:

```go
func check(n int) (int, error) {
	if n < 0 {
		return 0, orochi.ValueError.Errorf("n must not be negative: %d", n)
	}
	return n * 2, nil
}
```

`orochi.KeyError`, `orochi.TypeError`, `orochi.OSError` and other common ones are there. `Errorf` formats as `fmt.Errorf` does, `%w` included. For an exception of your own, make a type, and put it in the module so that Python code can catch it:

```go
var NotFound = orochi.NewErrorType("host.NotFound", orochi.LookupError)
```

```python
try:
    host.find("x")
except host.NotFound:
    ...
```

The errors stay ordinary Go errors: `errors.Is(err, NotFound)` works in Go code and in its tests, without an interpreter.

### Full control: `Func`

`Func` gives your function the `Thread` and the raw arguments. Use it when the function works with Python objects, or takes any number of arguments:

```go
divide := orochi.Func("divide", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
	var a, b float64
	if err := args.Unpack("divide", &a, &b); err != nil {
		return orochi.None, err // a TypeError for bad arguments
	}
	if b == 0 {
		return orochi.None, orochi.ZeroDivisionError.Errorf("cannot divide by zero")
	}
	return t.NewFloat(a / b), nil
})
```

Without a `Signature`, `args.Keyword` reads the keyword arguments. With one, `args` has a value for each declared parameter, and no keywords.

### Large data without a copy

A list of a million floats becomes a Go slice one item at a time. For large data, take the memory of the object itself with `Buffer`: that of `bytes`, a `bytearray`, an `array.array`, a `memoryview` or an `mmap`.

```go
normalize := orochi.Func("normalize", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
	buf, err := t.Buffer(args.Arg(0), true) // true: the function changes it
	if err != nil {
		return orochi.None, err
	}
	defer buf.Release()
	values, err := orochi.BufferOf[float64](buf) // a TypeError unless the items are float64s
	if err != nil {
		return orochi.None, err
	}
	t.Detach(func() {
		top := slices.Max(values)
		for i := range values {
			values[i] /= top
		}
	})
	return orochi.None, nil
}).Signature("values, /")
```

```python
data = array.array("d", [1.0, 2.0, 4.0])
host.normalize(data)      # data is now array('d', [0.25, 0.5, 1.0])
```

`buf.Bytes()` is the memory as bytes, and `buf.Format()` and `buf.Shape()` describe the items. Do not use the slices after `Release`. A buffer that you do not release ends when the function returns.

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

### Go functions that `async` code awaits

`AsyncFuncOf` makes a function for Python code that uses `asyncio`. Each call runs on a goroutine of its own, and the event loop goes on with the other tasks until it returns:

```go
fetch := orochi.AsyncFuncOf("fetch", func(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
})
host := orochi.NewModule("host", orochi.Members{"fetch": fetch})
```

```python
import asyncio, host

async def main():
    # Both at once.
    a, b = await asyncio.gather(host.fetch(url_a), host.fetch(url_b))

    # At most two seconds for this one.
    async with asyncio.timeout(2):
        c = await host.fetch(url_c)

asyncio.run(main())
```

To Python code, `host.fetch` is a coroutine function like any other: `create_task`, `TaskGroup`, `gather` and `wait_for` work with it. Arguments, results and errors are converted as for `FuncOf`.

**Cancellation.** The `context.Context` is not an argument of the Python function. It is done when the `await` is cancelled, as by the timeout above, when the `ctx` of the `Run` is done, and when the interpreter is closed. Pass it on to whatever your function waits for. A cancelled `await` does not wait for your function: the Python code goes on at once, and what the function returns later is dropped.

**No Python objects.** Your function runs without the interpreter's lock, while Python code runs. It gets Go values and returns Go values.

**Many at once.** Each call is a goroutine of its own. To let only so many run at the same time, use an `asyncio.Semaphore` in the Python code, or a semaphore in the Go function.

When you need the raw arguments, or want to return a Python object, write the function with `AsyncFunc`. It has a part with the lock before the work, and one after it:

```go
query := orochi.AsyncFunc("query", func(t *orochi.Thread, args orochi.Args) (orochi.AsyncWork, error) {
	var sql string // with the lock: take what the work needs out of the arguments
	if err := args.Unpack("query", &sql); err != nil {
		return nil, err
	}
	return func(ctx context.Context) (any, error) {
		rows, err := load(ctx, sql) // on a goroutine of its own, without the lock
		if err != nil {
			return nil, err
		}
		return orochi.AsyncResult(func(t *orochi.Thread) (orochi.Object, error) {
			return rowsClass.Bind(t, rows) // with the lock again: make the result
		}), nil
	}, nil
})
```

`rowsClass` is a [`Class`](#go-values-as-python-objects). The work may also return a plain Go value, which is converted as by `FromGo`.

A function made with `FuncOf` may have a `context.Context` as its first parameter too. It gets the `ctx` of the `Run`.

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

`Signatures` and `Docs` in the `ClassDef` declare the parameters and the texts of the methods, by name, as `Signature` and `Doc` do for a function: `Signatures: map[string]string{"move": "dx, dy=0.0"}`. The parameters of `New` have the name `"__new__"`.

`p.y = 0` would raise `AttributeError`, because `y` has no `Set`. To let Python code name the type, for `isinstance` for example, put the class in a host module: `orochi.NewModule("geo", orochi.Members{"Point": pointClass})`.

### Methods that `async` code awaits

`AsyncMethods` declares methods that Python code awaits. They are written as an [`AsyncFunc`](#go-functions-that-async-code-awaits) is, and get the Go value too:

```go
AsyncMethods: map[string]orochi.AsyncMethod[*client]{
	"get": func(t *orochi.Thread, c *client, args orochi.Args) (orochi.AsyncWork, error) {
		var key string
		if err := args.Unpack("get", &key); err != nil {
			return nil, err
		}
		return func(ctx context.Context) (any, error) { return c.Get(ctx, key) }, nil
	},
},
```

```python
value = await client.get("answer")
```

The work of such a method uses the Go value without the interpreter's lock, at the same time as other calls. So the value must be safe for that, as a database handle or an HTTP client is. A value of your own needs a lock, which the other functions of the class take as well.

The instance's [binding](#when-a-binding-ends) is checked when the call first runs, at the `await`. If the binding ends while the work runs, the work goes on and its result is delivered as usual, so keep what the work uses open until the work has returned.

### When a binding ends

A binding ends when the `Run` that made it returns, or earlier, at `pointClass.Release(t, obj)`.

After that, Python code that kept the object, in a global, a closure or a thread, gets `ReferenceError` when it uses it, as with a dead `weakref.proxy`. So Python code cannot reach your Go value after you are done with it. While the binding lasts, `pointClass.Value(t, obj)` gives the Go value back.

Some bindings end at other times:

- **Views:** a value bound inside a function of the class belongs to the object whose function bound it. An example is a `tags` attribute whose `Get` binds a view of the same metric. The view ends when that object's binding ends. The same is true for a value that an async method binds in its `AsyncResult`.
- **Python threads:** a value bound in a host function that a Python thread calls ends when that thread ends.
- **Executor:** a value bound during an `Execute` of an `Executor` ends at the end of the `Execute`.
- **Owned:** with `Owned: true` in the `ClassDef`, only `Release` ends a binding. It is for objects that belong to the Python program, as those of [extension modules](extensions.md) do.

### Mappings

With `ClassDef.Mapping`, objects behave like a `dict`: `m[key]`, `key in m`, `len(m)`, iteration, and the methods of `collections.abc.Mapping` (`get`, `keys`, `items`, `values`). When you give both `Set` and `Delete`, they also have the methods of `MutableMapping` (`pop`, `update`, `setdefault` and the rest).

### Sequences and iterators

With `ClassDef.Sequence`, objects behave like a `list`: `s[0]`, `s[-1]`, `s[2:5]`, `len(s)`, `x in s`, iteration, `reversed`, `index` and `count`. Your functions only ever see an index that is in range:

```go
Sequence: &orochi.Sequence[*samples]{
	Len:  func(t *orochi.Thread, s *samples) (int, error) { return len(s.values), nil },
	Item: func(t *orochi.Thread, s *samples, i int) (orochi.Object, error) { return t.NewFloat(s.values[i]), nil },
	// Set and Delete, if you give them, are s[i] = x and del s[i].
},
```

For an object that is only iterated, give the class `Next`. It returns the next item, or `false` at the end:

```go
Next: func(t *orochi.Thread, r *rows) (orochi.Object, bool, error) {
	if !r.Next() {
		return orochi.None, false, r.Err()
	}
	...
},
```

To make a collection iterable, give it `Iter`, which returns an iterator: an object of a class with `Next`, for example.

### Operators, comparisons, calls and `with`

```go
type vec struct{ x, y float64 }

var vecClass = orochi.NewClass(orochi.ClassDef[vec]{
	Name: "Vec",
	Equal: func(t *orochi.Thread, v, w vec) (bool, error) { return v == w, nil },
	Operators: map[string]orochi.Operator[vec]{
		"+": func(t *orochi.Thread, v vec, other orochi.Object, reflected bool) (orochi.Object, error) {
			class := orochi.ClassOf[vec](t)
			w, ok := class.Value(t, other)
			if !ok {
				return orochi.NotImplemented, nil // Python raises TypeError
			}
			return class.Bind(t, vec{v.x + w.x, v.y + w.y})
		},
		"neg": func(t *orochi.Thread, v vec, _ orochi.Object, _ bool) (orochi.Object, error) {
			return orochi.ClassOf[vec](t).Bind(t, vec{-v.x, -v.y})
		},
	},
})
```

- **`Operators`** has the operators by name: `+`, `-`, `*`, `@`, `/`, `//`, `%`, `**`, `divmod`, `<<`, `>>`, `&`, `|`, `^`, with `+=` and the like for those that change the object; `in`; and with one operand `neg`, `pos`, `abs`, `invert` (`~`), `bool`, `len`, `int`, `float` and `index`. `reflected` is true when your object is on the right, as in `2 * v`.
- **`Equal`, `Compare` and `Hash`** are for two objects of the class. `Compare` returns a number as `cmp.Compare` does, and gives `<`, `<=`, `>`, `>=`, and `==` when there is no `Equal`. An object with a comparison can be a key of a `dict` only with `Hash`. To compare with objects of other types, put `==`, `<` and so on into `Operators`.
- **`Call`** makes `obj(...)` work. It is written as a method is.
- **`Exit`**, with `Enter` if you like, makes `with obj as x:` work. Without `Enter`, `x` is the object itself.

### Memory for `memoryview`

A class with `Buffer` lends a Go slice to Python code, which reads and changes the items without a copy, through `memoryview` and everything else that takes a bytes-like object:

```go
Buffer: func(t *orochi.Thread, g *grid) (*orochi.Buffer, error) {
	return orochi.NewBuffer(g.cells, true, g.rows, g.columns), nil // true: writable
},
```

```python
m = memoryview(grid)     # m.shape == (rows, columns), m.format == 'd'
m[0, 1] = 2.5
```

The class must be `Owned`, because a `memoryview` can live longer than the object it came from.

### The class and the object inside a function

Inside a function of a class, `orochi.ClassOf[T](t)` is the class, and `t.Self()` is the object whose function was called. Go does not let the functions name `vecClass`, because the variable is not set yet.

### What Python code can do with it

Python code can do only what you declare, and that holds for sandboxed code too:
- the objects have no `__dict__`;
- the type cannot be subclassed;
- copy and pickle refuse the objects;
- Python code cannot make objects unless the class has `New`;
- an async method is a Python function, so Python code can change what it does for other Python code of the same interpreter. It does not get at the Go value that way.

Your functions run with the interpreter's lock held, sometimes on the goroutine of a Python thread. The work of an async method is the exception. So do not change a bound value from another goroutine, unless it has a lock of its own. Change it in a `Run`, in a host function, or after the binding ends.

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

## Start and close within a time limit

`New` and `Close` run Python code: `New` imports the first modules, and `Close` waits for the threads that are not daemons and runs the functions that the code registered with `atexit`. For code that you do not control, give both a deadline:

```go
ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
interp, err := orochi.NewWithContext(ctx, opts)
```

```go
ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
defer cancel()
if err := interp.CloseContext(ctx); err != nil {
	log.Print(err) // the time was up, for example; the interpreter is closed
}
```

When the time is up, the Python code is interrupted as it is in a `Run`, with `Options.CancelGrace` for its `finally` blocks. `NewWithContext` then returns an error and leaves nothing behind. `CloseContext` closes the interpreter in any case. Its error says that code was interrupted: `errors.Is(err, context.DeadlineExceeded)`.

The `ctx` of `NewWithContext` is for the start alone. What happens to it later has no effect on the interpreter.

## When orochi itself makes a mistake

An interpreter is a lot of Go code. If a bug in it makes Go panic, your program does not end: only the interpreter in which it happened does, and the `Run` returns an error.

```go
err := interp.Exec(ctx, src)
if errors.Is(err, orochi.ErrInterpreterEnded) {
	var internal *orochi.InternalError
	if errors.As(err, &internal) {
		log.Printf("%v\n%s", internal, internal.Stack) // please report it
	}
	interp.Close()
	interp, err = orochi.New(opts) // a new one: the old one runs no more code
}
```

The other interpreters go on. The Python code that ran has stopped in the middle, without its `finally` blocks, and `Close` closes the files and sockets that it had open. An [`Executor`](agents.md) starts a new session by itself, and a [web application](web.md) gets a new interpreter. The same happens when the code uses a mapped file (`mmap`) that another program has cut short.

A panic of your own Go function is yours: it goes on through the `Run`, as any panic does. [Faults](../go-api.md#faults) in the Go API reference has the details, and says which faults still end the program.

## Many interpreters

You can open as many interpreters as you like. Each has its own modules, globals and lock, so they run in parallel on different goroutines. See [Interpreters in parallel](parallel.md).

A few things belong to the whole process, so interpreters share them: the working directory, environment variables at the OS level, signals, resource limits and Go's heap. The [Go API reference](../go-api.md#process-wide-state) lists them.
