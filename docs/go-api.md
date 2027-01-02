# The Go API for embedding orochi

The package `github.com/i2y/orochi` lets a Go program create a Python interpreter, run Python
code, call Python objects and expose Go functions and modules to Python. This document specifies
it. It also records what is not implemented yet.

Implemented: the package (`Interpreter`, `Thread`, `Object`, conversions, exceptions, host
functions and modules, `Detach`, the options), Go functions that async Python code awaits
(`AsyncFunc`), the cancellation of running code by the `ctx` of
`Run`, time limits for the start and the end of an interpreter (`NewWithContext`,
`CloseContext`), the step budget of a Run (`Options.MaxSteps`), the memory limit of the process
(`SetMemoryLimit`), the audit hook of the embedder
(`Options.Audit`), the precompiled frozen modules, the
embedded standard library (package `stdlib`), the single-binary `orochi` command, the
interpreters that Python code makes (`concurrent.interpreters`, PEP 734, and
`concurrent.futures.InterpreterPoolExecutor`; see "Limitations"), the executor of the code of AI
agents (`Executor`, `RunCode`), in process or in a child process (`ChildProcess`), with its MCP
server (`orochi --mcp`, package `mcpserver`), Go values as Python objects (`Class`), Python web
applications as `http.Handler`s (packages `asgi`, `wsgi` and `serve`), and `pydantic_core` in Go
(package `pydantic`).

Not implemented yet (see "Cancellation and budgets" and "Limitations"):

- The budget of stack depth, `MaxDepth`: `Options` has no such field. Memory has a limit for the
  whole process (`SetMemoryLimit`), not one for each interpreter.
- A generic form of `FuncOf`, and an asyncio event loop that a Go program can drive.

## Constraints

- **The interpreter is CPython-shaped.** The code is under `internal/`. `cmd/orochi` calls
  `vm.Py_BytesMain`, and the functions inside keep CPython's C API names and shapes:
  `Py_InitializeFromConfig`, `PyRun_SimpleStringFlags`, `PyObject_Call`, with a `*ThreadState`
  as their first argument. The public package is a layer over them.
- **Interpreters share a process.** Interpreters may be open at once, each with its own GIL, and
  their code runs in parallel. Some state is the process's (see "Process-wide state").
- **Interpreters are not cheap.** `orochi -I -S -c pass` takes 10.9 ms, and
  CPython's 8.1 ms (medians of 60 interleaved runs, 2026-12-26). In a Go program that has one
  interpreter, a further one takes about 1.2 ms to make and close, and 0.7 MB while it
  waits. DESIGN.md's goal of microseconds and tens of KiB per interpreter is not met.
- **Interpreters share the code of the library.** Once a module of `stdlib.FS` has been read
  twice in a process, by two interpreters as a rule, the later ones make its code from what is
  there instead of reading its bytecode: one that imports `asyncio`, `unittest`, `logging`, `decimal`,
  `http.client`, `urllib.request`, `email.message`, `statistics`, `json`, `re`, `datetime`,
  `collections`, `dataclasses` and `typing` takes about 23 ms, and 7.4 MB. The process keeps
  what they share, about 6 MB for these modules. There is a limit for all modules together;
  past it, each interpreter reads the bytecode itself.
- **Execution is bounded in time, steps and memory.** The `ctx` of `Run` cancels running code,
  `Options.MaxSteps` bounds the steps of each Run, and `SetMemoryLimit` limits the memory of the
  process. DESIGN.md's budget for stack depth is not implemented, and memory has no budget for
  each interpreter (see "Cancellation and budgets").

## Design influences

- **Starlark-go** is the Go embedding of a Python-like language that Go programmers know.
  - Every operation that can run code takes an explicit `*starlark.Thread`.
  - A thread carries cancellation (`Cancel`) and a step budget (`SetMaxExecutionSteps`).
  - Host functions are `NewBuiltin(name, func(thread, fn, args, kwargs) (Value, error))`.
- **Ramune**, a JavaScript runtime for Go, is built around one object instead: `New`,
  `Eval`/`Exec`, `RegisterFunc`, `Register[F]`, `Bind`, and `Value` methods that lock
  internally.
  - It routes every call to one engine thread because JSC demands it.
  - orochi does not need that: any goroutine may run Python while it holds the interpreter's GIL.
- **What Python adds.** Almost every Python operation can run arbitrary code: attribute access
  through descriptors and `__getattr__`, comparison, `len`, iteration. So every operation needs
  the GIL, a thread state and a cancellation point, not only calls.

## The API

One package at the module root, `github.com/i2y/orochi`, named `orochi`. Three types:

| type | role | CPython counterpart |
|---|---|---|
| `Interpreter` | modules, `sys`, builtins, import state | `PyInterpreterState` |
| `Thread` | one goroutine's use of an interpreter; holds the GIL while Python runs | `PyThreadState` |
| `Object` | an opaque handle to a Python object | `PyObject *` |

```go
interp, err := orochi.New(orochi.Options{
    Stdout: os.Stdout,
    Stdlib: stdlib.FS, // package github.com/i2y/orochi/stdlib, opt-in
    Path:   []string{"./py"},
    Modules: []*orochi.Module{hostModule},
})
defer interp.Close()

err = interp.Run(ctx, func(t *orochi.Thread) error {
    json, err := t.Import("json")
    if err != nil {
        return err
    }
    dumps, err := t.Attr(json, "dumps")
    if err != nil {
        return err
    }
    data, err := t.FromGo(map[string]any{"a": []int{1, 2}})
    if err != nil {
        return err
    }
    s, err := t.Call(dumps, data)
    if err != nil {
        return err
    }
    text, err := t.String(s) // `{"a": [1, 2]}`
    ...
})
```

### Interpreter

- `New(Options) (*Interpreter, error)` and `Close() error`.
  - `Close` runs `atexit` handlers and finalizes the interpreter, as `Py_FinalizeEx` does. It
    repeats the wait for the threads and the `atexit` handlers when these start or register new
    ones, as CPython 3.15 does, but at most 100 times. The waits themselves have no bounds: it
    waits for the non-daemon threads and for the code of the handlers, whatever they do.
    `CloseContext` gives them a time limit.
  - The daemon threads end without running any more code. `Close` wakes those that wait, for a
    lock, a queue, a sleep, a socket, a pipe or `select`, and does not wait for their goroutines
    to end. A thread in a host function, in a wait for a child process, which `Close` leaves
    alone, or in a system call that nothing interrupts ends when that returns, and keeps the
    interpreter in memory until then. On Windows a waiting thread ends when its wait does.
  - Files, sockets and the databases of `sqlite3` that the threads still used are closed once they
    have ended, without a flush or a commit: another interpreter finds a database unlocked. When a
    thread ends in a function that SQLite called, such as an authorizer, the connection runs no
    more statements or backups: a finalizer that uses it gets `sqlite3.OperationalError`.
  - Close every interpreter: one that is not closed stays in memory, also when the program no
    longer refers to it.
- `NewWithContext(ctx, Options)` and `CloseContext(ctx)` are `New` and `Close` with a time limit.
  See "Time limits for the start and the end".
- `Run(ctx, func(*Thread) error) error` takes the GIL on the calling goroutine, runs the
  function, and releases the GIL.
  - Several goroutines may call `Run` at once. They take turns on the GIL, as Python threads do,
    and the eval breaker switches between them.
- Shortcuts for one-off calls, each a `Run` around one operation: `Exec(ctx, src)`,
  `Eval(ctx, expr)`, `RunFile(ctx, path)` (as `python path`), `RunModule(ctx, name, args...)`
  (as `python -m`) and `Import(ctx, name)`.
- `Options`:
  - `Stdin`, `Stdout`, `Stderr`;
  - `Args` (`sys.argv`), `Env` (`os.environ`), `Path` (`sys.path` entries);
  - `Stdlib` (an `fs.FS` of the standard library), `Modules` (host modules) and `Site`;
  - `CancelGrace` and `MaxSteps` (see "Cancellation and budgets"), `Audit` (see "Audit events")
    and `Sandbox` (see "Sandbox").
  - Isolated by default, as `python -I`: no PYTHON* variables, no user site directory, an
    empty environment unless `Env` gives one, and no host paths unless `Path` names them. The
    `._pth` and `pyvenv.cfg` files that a Python installation keeps next to its executable are
    not read next to the Go program's. `Site` is the exception: the `site` module looks for a
    `pyvenv.cfg` near the program and runs the `.pth` files of the `site-packages` directory
    under `sys.prefix`, if there is one, as `python` does without `-S`.
- `Version()` returns the version of orochi that the program was built with, from the
  program's build information: a release such as `v0.24.0`, a pseudo-version for a commit
  between releases, or `(devel)`. `sys.version` names it too, as
  `3.15.3 (orochi v0.24.0) [Go go1.27.5]`.

### Thread

- Valid only inside the `Run` or host-function call that passed it. Use after that Run or
  call has returned, after Close, or while it does not hold the GIL panics. Use from another
  goroutine while its owner runs is a data race that is not detected, as with a CPython
  `PyThreadState` used from another C thread.
- Code: `Exec(src)`, `Eval(expr)`, `Compile(src, filename, mode)`, `Import(name)`, `Main()`.
- Operations, each returning an error for a Python exception:
  - attributes: `Attr`, `SetAttr`, `DelAttr`, `HasAttr`;
  - calls: `Call(fn, args...)`, `CallKw(fn, args, kwargs)`, `CallMethod(obj, name, args...)`;
  - items: `Item`, `SetItem`, `DelItem`, `Len`, `Contains`;
  - iteration: `Iter(obj, func(Object) error)`;
  - text and tests: `Repr`, `Str`, `Truth`, `Compare(a, op, b)` (`op` is a `CompareOp`: `LT`,
    `LE`, `EQ`, `NE`, `GT` or `GE`), `IsInstance`, `Type`.
- Conversions:
  - from Python: `Int` (int64), `BigInt`, `Float`, `String`, `Bytes`, `Bool`, and a
    reflection-based `ToGo(obj, &dst)` (dict to map or struct, list and tuple to slice);
  - to Python: `NewInt`, `NewBigInt`, `NewFloat`, `NewBool`, `NewStr`, `NewBytes`, `NewList`,
    `NewDict`, `NewTuple`, and `FromGo(any)`.
  - `None`, `True` and `False` are package-level `Object`s.
- Errors:
  - A Python exception comes back as `*orochi.Exception`. It holds the exception `Object`, its
    type's qualified name and its message, and works with `errors.As`.
  - Its traceback is formatted lazily: an exception handled inside the `Run` does not import or
    use the traceback module. Before `Run` returns an error chain, it formats every exception in
    the chain while the GIL is still held, under the bounds of the Run (see "Cancellation and
    budgets"); inside a `Run`, `Thread.Traceback(e)` formats and caches one on demand.
  - `Raise(excType, msg)` builds one for a host function to return. An `ErrorType` makes one without
    a `Thread` (see "Host functions and modules").
- Memory: `Buffer(obj, writable)` gives the memory of an object with the buffer protocol without a
  copy (see "Buffers").
- Blocking: `Detach(fn func())` runs `fn` without the GIL, so that other Python threads run while
  Go code blocks (see "Blocking in Go code: Detach").
- Budget: `SetMaxSteps(n)` and `Steps()`, the step budget of the Run and the steps it has taken
  (see "Cancellation and budgets").
- Sandbox: `Permissions()`, what the code of the interpreter may reach, for Go code that opens files
  and connections for it (see "Permissions: the sandbox for Go code").

### Object

- A plain value: `Object{}` is invalid, and `obj.IsNone()` and `obj.Is(other)` need no thread.
- Objects belong to one interpreter. Passing one to another interpreter returns an error.
- Go's collector owns Python objects in orochi, so there is no `Close` or reference counting.
  - An Object held by Go keeps its Python object alive, as a strong reference does in CPython.
  - Objects may be kept between `Run`s.

### Host functions and modules

```go
add := orochi.Func("add", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
    var a, b int64
    if err := args.Unpack("add", &a, &b); err != nil { // PyArg_ParseTupleAndKeywords
        return orochi.Object{}, err
    }
    return t.NewInt(a + b), nil
})
mod := orochi.NewModule("host", orochi.Members{"add": add, "VERSION": "1.0"})
```

- `Func` makes a `builtin_function_or_method` (its Go type is `*HostFunction`). `Args` holds the
  positional and keyword arguments as vectorcall passes them, so a call allocates nothing:
  `Len()` and `Arg(i)` give the positional ones, `KeywordCount()`, `Keywords()` and
  `Keyword(name)` the others, and `Unpack` converts. A host function must use the Thread it
  is given and must not call `Run` while it holds the GIL (inside `Thread.Detach` it may: see
  "Blocking in Go code: Detach"). A host function that blocks should detach the thread.
- `FuncOf(name, goFunc)` converts by reflection, as Ramune's `Register[F]` does: `func(a, b int)
  int` becomes `add(a, b)`. A first parameter of type `context.Context` is not an argument of the
  Python function: it gets `Thread.Context()`.
- `AsyncFunc` and `AsyncFuncOf` make functions that async Python code awaits: see "Go functions
  that Python code awaits".
- `f.Signature(params)` returns a function like `f` with declared parameters, and `f.Doc(text)` one
  with a `__doc__`. `params` is what stands in the parentheses of a `def`:
  `"a, /, b=2, *, c=None"`.
  - A call binds its arguments as a call of that `def` does, and fails with the same `TypeError`.
    The Go function gets one value for each parameter, in the order of the declaration, as
    positional arguments: `Unpack` takes them all, and `KeywordCount()` is 0.
  - A default value is a literal: a number, a `str`, `bytes`, `None`, `True`, `False`, or a tuple of
    literals. `*args`, `**kwargs` and annotations are refused. A mistake panics, as does a number of
    parameters that is not that of the function of a `FuncOf`.
  - `__text_signature__` has the parameters, for `help` and `inspect.signature`. A coroutine
    function has them as an `async def` does, and refuses wrong arguments at the call, not at the
    `await`.
  - A call with positional arguments for all the parameters costs what it costs without a
    declaration. Another call makes one more allocation.
- A Go `error` returned from a host function is raised as a Python exception:
  - an `*orochi.Exception` as itself;
  - an error that is or wraps one of an `ErrorType` as an exception of that type:
    `orochi.ValueError.Errorf("not %d", n)`, or `orochi.KeyError` itself, which has no message then.
    The common built-in types are variables of the package, and `NewErrorType("mod.Name", base)`
    makes a new one, which each interpreter gets as a type of its own. It can be a member of a host
    module. `errors.Is(err, orochi.LookupError)` looks at the base types too;
  - an error of `Permissions` as the `OSError` that Python's own `open` raises, with `errno`,
    `strerror` and `filename` (see "Permissions: the sandbox for Go code");
  - every other error as `RuntimeError`.

  Once the `ctx` of the Run is done, the interrupt of the Run is raised instead of the last three, so
  a function that waits can return `ctx.Err()`: see "Cancellation and budgets".
- Host modules import like built-in modules (`PyImport_AppendInittab`).
- `Module.WithFiles(files, dir)` returns a module like it that comes with Python files, for a
  package with a part in Go (`fastgeo` with `fastgeo._native`). `files` is an `fs.FS`, such as an
  `embed.FS`, whose directory `dir` holds what `site-packages` would. Every interpreter with the
  module can import them, a sandboxed one without a `Read` too. A package found on `sys.path` comes
  first, but not a namespace package. It panics when `dir` has no package, for a package without an
  `__init__.py` (a pattern of `go:embed` needs `all:` to have it), and for one with the name of the
  module. `New` fails when two modules have one package, and for a package with the name of a
  module of the standard library. `Module.Packages()` returns the names of the packages. See
  [Extension modules in Go](guide/extensions.md#a-module-with-python-files).
- `NewPerInterpreter(create)` makes a `*PerInterpreter[T]`, a Go value of which every interpreter has
  its own: the state of a module, such as its open connections. `Get(t)` returns the value of the
  interpreter of `t`.
  - The first `Get` calls `create`. Other threads that ask meanwhile wait without the GIL, until the
    value is there or the `ctx` of their Run is done. After an error of `create`, which `Get`
    returns, the next `Get` calls it again. `create` cannot call `Get` of its own value.
  - The value may hold `Object`s. It is freed with the interpreter. Nothing is called then: what must
    be closed is for a function that the module registers with `atexit`.
  - There is no way from a `Thread` to its `*Interpreter`. An interpreter of the orochi command, or
    one that Python code made, has none that a program could `Run` or `Close`.
- The orochi command can have such modules too: `command.Main(modules...)` (package `command`) is
  the command with modules added, and `orochi-build` builds a program that calls it. See
  [Extension modules in Go](guide/extensions.md).
- `Class` gives Python code Go values without converting them, as Ramune's `Bind` does: see
  "Go values as Python objects: Class".

### Go functions that Python code awaits

```go
fetch := orochi.AsyncFuncOf("fetch", func(ctx context.Context, url string) (string, error) {
    return get(ctx, url)
})

query := orochi.AsyncFunc("query", func(t *orochi.Thread, args orochi.Args) (orochi.AsyncWork, error) {
    var sql string
    if err := args.Unpack("query", &sql); err != nil {
        return nil, err
    }
    return func(ctx context.Context) (any, error) {
        rows, err := load(ctx, sql)
        if err != nil {
            return nil, err
        }
        return orochi.AsyncResult(func(t *orochi.Thread) (orochi.Object, error) {
            return rowsClass.Bind(t, rows)
        }), nil
    }, nil
})
```

```python
async def main():
    page, rows = await asyncio.gather(host.fetch(url), host.query("select 1"))
```

`AsyncFunc(name, start)` and `AsyncFuncOf(name, goFunc)` return a `*HostFunction`, a member of a
host module as those of `Func` are. Python code sees a coroutine function, as `async def` makes
one, and may do with it what it does with any other: `asyncio.create_task`, `TaskGroup`, `gather`,
`wait_for`, `asyncio.run(host.fetch(url))`.

- **The steps of a call.**
  1. `host.query(...)` makes a coroutine. Nothing has run yet, as with every coroutine function:
     arguments that do not fit raise where the coroutine is awaited.
  2. When the coroutine begins, `start` runs in the thread of the event loop, with the GIL. It takes
     what the work needs out of the arguments and returns the work, an `AsyncWork`. An error that it
     returns is raised by the `await`, as a host function's is. Without a running event loop, the
     `await` raises `RuntimeError` (`no running event loop`).
  3. The work runs on a goroutine of its own, without the GIL. The task waits, and the event loop
     runs the other tasks.
  4. When the work returns, the task goes on. The result is converted as by `Thread.FromGo`, or, when
     it is an `AsyncResult`, this function makes it, in the thread of the event loop and with the GIL.
     An error is raised as a host function's is: `RuntimeError`, the type of an `ErrorType`, or the exception of an
     `*orochi.Exception`.
- **`AsyncFuncOf`** converts the arguments and the results as `FuncOf` does. A first parameter of
  type `context.Context` gets the context of the call.
- **What the work may do.** What the function of `Thread.Detach` may do: run Go code on Go values,
  also `Interpreter.Run`, on its own goroutine. It may not use the `Thread` or the `Args` of `start`,
  nor read an `Object`. So `AsyncFuncOf` panics for a function with a parameter of type `Object`, and
  an argument that has no Go value raises `TypeError` for a parameter of type `any`.
- **How many at once.** Each call is a goroutine, and their number has no limit of its own: an
  `asyncio.Semaphore` sets one.
- **The context of the work** is done when the `await` is cancelled (`Task.cancel()`,
  `asyncio.timeout`, a `TaskGroup` in which another task failed), when the coroutine is closed or
  dropped, when the `ctx` of the Run that began the call is done, and when the interpreter closes.
  An event loop that was closed ends its calls a little later: at the latest when another loop
  awaits such a function. It has the values and the deadline of the Run's `ctx`. The return of a Run
  whose `ctx` is not done does not end it: an event loop that a later Run goes on with keeps its
  calls. When the call has its result, the context is done too, unless an `AsyncResult` made it:
  what it made may still need the context, as the rows of a `database/sql` query do.
- **Cancellation.** The `await` raises `CancelledError` at once, and does not wait for the work, which
  is Go code that nothing interrupts. What the work returns then is dropped. A work that looks at its
  context ends early.
- **`Close`** cancels the contexts of the calls that still run, after the threads that are not
  daemons have ended and the `atexit` functions have run, and does not wait for their goroutines.
  Nothing of the interpreter is used when they return later.
- **Panics.** A panic of the work goes on in the goroutine of the event loop, where the call is
  awaited, as a host function's does: it leaves `Run`, where the host may recover it, and Python code
  does not see it. Its value wraps that of the work and has the stack of the work's goroutine in its
  text. When the call is no longer awaited, the panic goes on in the work's own goroutine and ends the
  program. A work that ends with `runtime.Goexit` raises `RuntimeError`.
- **Event loops.** Every event loop of asyncio works that has `add_reader`, in every thread, also the
  loop that package `asgi` runs a web application with.

### Go values as Python objects: Class

```go
var metricClass = orochi.NewClass(orochi.ClassDef[*Metric]{
    Name: "Metric", Module: "telegraf",
    Attrs: map[string]orochi.Attr[*Metric]{
        "name": {Get: getName, Set: setName},
        "tags": {Get: func(t *orochi.Thread, m *Metric) (orochi.Object, error) {
            return tagsClass.Bind(t, m) // a view, chained to the metric
        }},
    },
})

obj, err := metricClass.Bind(t, m) // bound until the Run of t returns, or Release
```

A `Class[T]` is a Python type whose instances refer to Go values of type `T` without converting
them. Python code reaches the value only through what the `ClassDef` declares:
- `Attrs`, as getset descriptors (without `Set` an attribute is read-only, and `del` raises
  `AttributeError` either way);
- `Methods`, as method descriptors that take their arguments as a host function's;
- `AsyncMethods`, coroutine functions that async Python code awaits, written as an `AsyncFunc` is.
  The work uses the value without the GIL, at the same time as other calls and as Python code, so
  the value must be safe for that: with a lock of its own, say, which the other functions of the
  class take too;
- `Mapping`, which makes the instances mappings, or `Sequence`, which makes them sequences;
- `Iter` and `Next`, `Equal`, `Compare` and `Hash`, `Call`, `Enter` and `Exit`, and `Operators`: see
  "Other protocols" below;
- `New`, which lets Python code make instances;
- `Repr`;
- `Signatures`, the declared parameters of the methods, the async methods and `New` (as `"__new__"`),
  by name, without `self`, as `HostFunction.Signature` takes them; and `Docs`, their texts.

`NewClass` panics on an invalid `ClassDef`, as `NewModule` and `Func` do:
- a `Name` that is not a Python identifier;
- an attribute or method name that is not one, or that is a special name (`__x__`);
- a name that is declared twice, as an attribute, a method or an async method;
- an attribute without `Get`, or a nil method;
- a `Mapping` without `Get`, `Len` or `Keys`, or a `Sequence` without `Len` or `Item`;
- protocols that do not go together (`Mapping` with `Sequence`, `Iter` or `Next`; `Enter` without
  `Exit`; `Equal` with an operator `==`), or an operator that does not exist;
- a signature that is not valid, or one or a text of a method that the class does not have.

Make a class once, in a package variable for example: each one takes a slot in every interpreter
that uses classes.

**Bindings.** `Bind(t, v)` returns a new instance bound to `v`.
- **When it ends:**
  - The binding ends when the `Run` of `t` returns.
  - Made in a Python thread (by a host function that a thread started by Python code calls), it
    ends when that thread ends.
  - The instances of a class with `Owned` are the exception to all of these: only `Release` ends
    their binding. It is for the classes of [extension modules](guide/extensions.md), whose
    instances belong to the Python program.
  - Made in an `Execute` of an `Executor`, it ends at the end of the `Execute`, after the cell's
    result and exception are described.
  - Made in a function of a class (an attribute's `Get` or `Set`, a method, a function of the
    mapping, `Repr`), it is chained instead to the instance whose function it is, in any thread:
    it ends when that instance's binding ends. `New` and host functions do not chain. The check of a
    chain takes amortized constant time, however long it grows (`n = n.next` over a Go list,
    say).
  - Made in an async method, in its start or in its `AsyncResult`, it is chained in the same way. The
    binding of the instance is checked at the first step of the `await`, which raises
    `ReferenceError` when it has ended. Its end while the work runs neither cancels the work nor
    changes the result, so what the work uses must stay usable until the work has returned. What the
    `AsyncResult` binds has then ended too.
  - `Release(t, obj)` ends a binding at once, ends the bindings chained to it, and drops the
    instance's reference to the value. Releasing a chained instance does not end its parent.
- **After it ends:** every use of the instance by Python code that would reach the value raises
  `ReferenceError`, as a dead weak proxy does. `Value` reports false, and `Release` does nothing.
- **Other functions:** `Value(t, obj)` returns the value of a bound instance. `Type(t)` returns
  the class's type in the interpreter of `t`. A `*Class` may also be a member of a host module:
  the module then has the type.

**The type.** Each interpreter that uses a class, subinterpreters included, gets a type of its
own at the first use: `Bind`, `Type`, or the import of a host module that has the class.
- **Its dict:** the attributes, the methods and the async methods, each in name order, `__module__`
  and `__doc__`.
  `__new__` is there only with `New`, and `__repr__` only with `Repr`.
- **What Python code can do:**
  - The instances have no `__dict__` and no weak references.
  - The type cannot be subclassed. It is immutable, so `__class__` assignment is refused.
  - Without `New`, Python code cannot make instances.
  - `gc.get_referents` of an instance gives its type alone.
  - `copy` and `pickle` refuse the instances with `TypeError`, as CPython refuses objects of
    C types that do not support pickling. As for those (`re.Match`, say), pickle protocols 0 and
    1 write an instance of a class without `New` as a reference to its class, which loading
    refuses.
  - The async methods are Python functions. Python code can change what one does for the Python code
    of its interpreter, by its closure or its code, and does not get at the Go value that way.

**Mappings.**
- **Missing keys and changes:** a missing key (`found` false) raises `KeyError(key)`.
  Assignment without `Set`, and `del` without `Delete`, raise `TypeError`, as for a
  `mappingproxy`. `in` calls `Get`.
- **Iteration:** an iterator goes over a snapshot of `Keys` that `iter()` takes. It raises
  `RuntimeError` when `Len` changes from the snapshot's length, as a dict's iterator does when the
  dict changes size.
- **Mapping behavior:** `__hash__` is `None`, and the type has `Py_TPFLAGS_MAPPING`, so mapping
  patterns of `match` apply.
- **Mixins:** the dict gets the mixin methods of `collections.abc.Mapping`, or of
  `MutableMapping` when `Set` and `Delete` are both set, as they are when the interpreter makes
  the type. The type is a virtual subclass of that ABC.

**Sequences.**
- **Indexes:** the functions of a `Sequence` get an index `i` with `0 <= i < Len`. A negative index of
  the program counts from the end, and one out of range raises `IndexError` before they are called.
- **Slices:** `v[a:b:c]` is a `list` of the items. An assignment to a slice needs as many items as the
  slice has, and calls `Set` for each. `del v[a:b:c]` calls `Delete` for each index, from the highest
  on. An error of one call leaves what the calls before it did.
- **Read-only:** assignment without `Set`, and `del` without `Delete`, raise `TypeError`.
- **Iteration:** an iterator calls `Len` and `Item` at each step. `Iter` can give a faster one.
- **The type** has `Py_TPFLAGS_SEQUENCE`, so sequence patterns of `match` apply, and the methods
  `index` and `count` of `collections.abc.Sequence`, of which it is a virtual subclass.

**Other protocols.**
- **Iterators:** `Next` returns the next item, or false at the end, and the instance is its own
  iterator. `Iter` returns an iterator for the instance. A loop of Go code over an iterator, such as
  `sum`, looks at the `ctx` of the Run once in 1,024 items.
- **Comparisons:** `Equal(v, other)` and `Compare(v, other)` are for two instances of the class. For
  every other object they answer `NotImplemented`, so `==` is false and `<` raises `TypeError`. The
  operators `==`, `!=`, `<`, `<=`, `>` and `>=` of `Operators` get any object. A type with a comparison
  and without `Hash` has the `__hash__` `None`, as a class of Python has.
- **Operators:** an `Operator` gets the value of the instance, the other operand, and `reflected`, which
  is true when the instance is the right operand. `orochi.NotImplemented` as the result lets Python ask
  the other operand. `**` does not take the three arguments of `pow`. An operator such as `+=` changes
  the instance and returns `Thread.Self()`; without one, Python uses `+`.
- **Calls:** `Call` is `__call__`, with the arguments of a method. Its name in `Signatures` is
  `"__call__"`.
- **`with`:** `Enter` returns the target of `as`, which is the instance itself without `Enter`. `Exit` gets
  the exception that ended the block, or `None`, and returns whether it is handled.
- **Buffers:** `Buffer` returns `NewBuffer(slice, writable, shape...)`, the memory that `memoryview(v)`
  shows: see "Buffers". The class must have `Owned`.
- **`ClassOf[T](t)` and `Thread.Self()`** return the class and the instance whose function `t` is for. A
  function of a class cannot name the package variable that holds the class: Go refuses that as an
  initialization cycle.

**Threads.** The functions of a class run with the GIL held, on the goroutine of the Python
thread that uses the instance. That may not be the goroutine of the `Run` that bound it. The Go
code of the host must not change a bound value without the GIL: it changes it with a `Thread` of
the interpreter (in a `Run` or a host function), or after the binding's end.

### Buffers

`Thread.Buffer(obj, writable)` returns a `*Buffer`, the memory of a `bytes`, a `bytearray`, a
`memoryview`, an `array.array`, an `mmap` or an instance of a class with `ClassDef.Buffer`.

- **What it has:** `Bytes()`, `Format()` (as the `struct` module writes it), `ItemSize()` and `Shape()`.
  `BufferOf[float64](b)` returns the items as a slice. It is a `TypeError` when the format is another
  one, or in the byte order of another machine, and a `BufferError` when the memory is not aligned.
- **What is refused:** an object without the buffer protocol, with `TypeError`; one that cannot be changed,
  when `writable` is true, and memory with gaps, such as `memoryview(b)[::2]`, with `BufferError`.
- **How long it lasts:** until `Release`, or until the host function or the `Run` of the `Thread`
  returns. Meanwhile a `bytearray` or an `array` cannot change its size (`BufferError`). The slices must
  not be used later: that is a mistake which Go does not notice, and with an `mmap` that is closed
  it ends the process. The work of an `AsyncFunc` runs after its start has returned, so it needs a copy.
- **Other threads:** the function of `Detach` may use the slices. Other Python threads can change the
  memory at the same time, as with a function of a C extension.

`NewBuffer(data, writable, shape...)` is the other direction, for `ClassDef.Buffer`. A `memoryview` keeps
the Go slice alive, after the end of the binding too. When Go code appends to the slice and Go moves
it, the views that exist have the old items.

### Blocking in Go code: Detach

A host function, or Go code in a `Run` callback, that blocks (a read from a socket, a wait on a
channel, a call into a library) must not do it while holding the GIL: no other Python thread and
no other `Run` can proceed meanwhile. C extensions release the GIL around such calls with
`Py_BEGIN_ALLOW_THREADS` and `Py_END_ALLOW_THREADS` (`PyEval_SaveThread` and
`PyEval_RestoreThread`). The Go counterpart is a method of `Thread`:

```go
func (t *Thread) Detach(fn func())
```

```go
receive := orochi.Func("receive", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
    var n int64
    t.Detach(func() { n = <-results }) // other Python threads run while this waits
    return t.NewInt(n), nil
})
```

- **Name and shape.**
  - It detaches the thread state, as `PyEval_SaveThread` does in every CPython build (PyO3 renamed
    `allow_threads` to `detach` for the same reason). With a GIL, detaching releases it. The
    contract is written as detaching: a detached thread runs no Python code and touches none of the
    interpreter's state. That stays true, and stays what the function means, if orochi later runs
    threads without a GIL (the free-threaded build keeps the same functions; a detached thread is
    one that stop-the-world operations do not wait for).
  - A callback, like `Run` and `Iter`: the thread is attached again when `fn` returns or leaves by
    panic, and the caller cannot forget it. The package has no explicit save and restore pair: a
    forgotten restore would leave the thread detached for good, and Go has no destructor to catch it.
  - It is the interpreter's own mechanism, not a second one: `time.sleep`, lock acquisition and the
    `posix` calls use the `PyEval_SaveThread` and `PyEval_RestoreThread` that `Detach` calls.
- **What `fn` may do.**
  - Run Go code on Go values: channels, locks, sockets, files, sleeping, computing, calling
    libraries.
  - Call `Interpreter.Run` on its own goroutine. The goroutine holds no GIL there, so the new `Run`
    takes it with a thread state and `Thread` of its own, as a library callback that calls
    `PyGILState_Ensure` does. A `Run` inside an attached `Run` is still refused ("nested Run").
  - Use `Object.IsNone` and `Object.Is`, which read no interpreter state, and pass `Object`s around
    as opaque values.
- **What `fn` may not do.**
  - Use `t`, or any other `Thread` of the interpreter, or the `Args` of the host function: no
    Python call, attribute access, conversion or constructor.
  - Read the contents of an `Object` or change it. Another Python thread may be changing it, and
    reading it would be a data race: copy what `fn` needs into Go values before `Detach` (`Bytes`,
    `String`, `Int`, `ToGo`) and make the Python objects of its results after it returns.
  - Call `t.Detach` again: `t` is already detached.
- **What happens when `fn` does.** Every operation of `Thread` and `Args` begins with the check that
  the thread state is attached, so on the goroutine of `fn` the misuse is a panic that names
  `Detach`, such as `orochi: Thread used inside the function of Thread.Detach, which runs without
  the GIL; use it after Detach returns`. It is a Go panic raised before the operation touches
  anything, never memory corruption. A `Thread` that is not the one being detached (the `Thread`
  of the enclosing `Run`, when the host function runs under it) panics with `Thread used while it
  does not hold the GIL`. Using a `Thread` from another goroutine is, as before, a data race
  that the package does not detect. `Detach(nil)` panics, and so does `Detach` on a `Thread` after its
  `Run` has returned.
- **Panics and `runtime.Goexit` in `fn`.** A deferred call attaches the thread, taking the GIL
  again, before the panic leaves `Detach`. A `recover` in the `Run` callback or the host function
  finds the thread usable. A panic that is not recovered unwinds through the interpreter's frames
  with the GIL held and leaves `Run`, which releases it as it does when its function returns an
  error. It is a Go panic, not a Python exception: the Python code on the stack, its `except` and
  `finally` clauses included, does not see it, and unless something recovers it, it ends the process
  as any Go panic does (see "Faults" for what it leaves when something does).
- **After the GIL is back.** `Detach` does not look at what happened meanwhile, as
  `PyEval_RestoreThread` does not.
  - Asynchronous exceptions (`PyThreadState_SetAsyncExc`) and pending calls that arrived set bits in
    the thread state, and so do signals for the main thread. They are acted on at the thread's next
    eval breaker check: when the host function returns to the Python code that called it (the check
    after a call), or when the `Run` callback next runs Python code. The exception surfaces from that
    call or statement, not from `Detach`, and the code that follows the call in the same block
    does not run. This is the order CPython gives a thread that is interrupted while it is inside
    `time.sleep`.
  - Signal handlers run only in the main thread of the interpreter, which no `Run` thread is, so
    they never run on one (`signal.signal` from a `Run` thread raises `ValueError`, as it does from a
    non-main thread in CPython). On the main thread, a signal that arrives while it is detached runs
    its Python handler after the thread attaches again, at the same check (a handler that raises
    makes the call that was detached raise).
  - GIL switching works as for Python code: while `fn` runs, other threads may hold the GIL for as
    long as they like (the switch interval applies to them), so the thread takes it again when it
    gets a turn, not at once.
- **Other points.**
  - `Run`'s `ctx` does not interrupt `fn`, which is Go code: `fn` can watch the Run's `ctx`, which
    `t.Context()` gives before `Detach`, or its own channel or deadline. The interrupt is raised when
    the thread attaches again.
  - `Close` waits for non-daemon Python threads, so a host function blocked in `Detach` in one of
    them keeps `Close` waiting until `fn` returns. A daemon thread that is still detached when
    `Close` finalizes the interpreter stops when it tries to take the GIL, as in CPython.
  - `Detach` costs a GIL release and acquisition, what `time.sleep` pays. It suits a call that
    blocks or computes for long, not one that returns in microseconds.

### Cancellation and budgets

The `ctx` given to `Run` cancels the Python code that the Run's function runs. When `ctx` is done:

- The Run's thread raises `KeyboardInterrupt`, the exception of a request to stop from outside the
  program, as a `SIGINT` handler raises it. It is raised at the thread's next check: see [Where the
  interrupt is raised](#where-the-interrupt-is-raised).
- Ctrl+C belongs to the Go program: an interpreter installs no handler for `SIGINT`, and
  `signal.getsignal(signal.SIGINT)` is `None`. To stop the Python code with Ctrl+C, give `Run` the
  `ctx` of `signal.NotifyContext(ctx, os.Interrupt)`.
- For a call that waits in the kernel, the interpreter sends the thread of the call a signal that
  the program does not see (`SIGEMT` on macOS, `SIGSTKFLT` on Linux) and that no other code uses.
- The lookup of a host name cannot be stopped where it waits, in the resolver. The Run gives it
  up, and it goes on in a goroutine until it ends. There are at most 64 of them for an interpreter
  and 4,096 in the process: past that, a lookup first waits until one ends, for as long as its own
  Run lasts.
- The interrupt cannot be swallowed. Its handlers run: `except` clauses, `finally` blocks and
  `__exit__` methods, with the calls, loops and waits they make. A handler that ends without
  raising raises it again where it ends, and so does an exception raised while it was handled.
- When a host function, an attribute or method of a `Class`, or a tool of the Executor returns a Go
  error and `ctx` is done, the interrupt is raised at the call, and not the `RuntimeError` or the
  `ToolError` of the error: Go code that waits can watch `Thread.Context()` and return its error,
  and the Run still ends as an interrupted one. In the handlers of the interrupt the error is raised
  as always.
- While the code holds the import lock (`_imp.acquire_lock()`, which the import system takes for a
  moment to find the lock of a module), the interrupt waits until the code releases it. Raised
  before the `try` statement that releases the lock, it would leave the lock held, and every later
  import in the interpreter would wait for good.
- The interrupt also waits while asyncio does its own work, such as a step of the event loop or
  `TaskGroup.create_task`. It is raised in the next function of the program, between two turns of
  the loop, or where the loop waits for events. Raised in the middle of that work, it could lose a
  task: `asyncio.run`, which cancels the tasks that are left and runs the loop until their
  `finally` blocks have ended, would wait for it until the end of the grace.
- The handlers run for `Options.CancelGrace` at most (`DefaultCancelGrace`, one second, when it is
  zero: `subprocess` waits a quarter of a second for a child before it kills it). Then the
  interrupt is raised at every check and in every wait, handlers and holders of the import lock
  included, and every handler that ends raises it again, so the thread unwinds, running only the
  code of its handlers that makes no call and no loop.
- Finalizers that wait to run when the interrupt is raised are dropped and do not run later: the
  `__del__` methods of objects that a collection has found dropped, their generators and the Python
  callbacks of weak references to them. This also holds for objects of other Runs of the same
  interpreter. Files, sockets and other handles are still closed, with what was written to them,
  except a connection of a subclass of `sqlite3.Connection` that has a `__del__`: that stays open,
  with its locks, until the interpreter is closed.
  The callback of a `weakref.finalize` object stays registered and runs when the interpreter ends.
  A `WeakValueDictionary`, `WeakKeyDictionary` or `WeakSet` removes its dead entries with such
  callbacks, so after a cancelled Run it can keep some of them for as long as it lives.
- With hundreds of thousands of objects with finalizers waiting, `Run` can return a second or two
  later than `CancelGrace` says.
- `Run` returns an error that wraps `ctx.Err()` and the Python exception, whose traceback shows
  where the code was: `errors.Is(err, context.DeadlineExceeded)` and `errors.As(err, &exc)` both
  hold. It returns this error even when the Run's function returned nil, and it returns what the
  function returned when `ctx` was done but the interrupt was never raised.
- The formatting of the tracebacks at the end of a Run is Python code, which a program can replace
  or make slow (`traceback.format_exception`, the `__str__` of its exceptions), so it is part of
  the Run. When `ctx` is done, before the formatting or during it, the formatting may take one
  second and 1,000,000 steps more. Then it is interrupted, and the traceback is one that orochi
  makes without running Python code: the same lines without the `~~~^^^` marks, the hints such as
  `Did you mean`, the notes and the `str()` of the program's own classes. An error that the code
  raised before it was interrupted is returned as it is: the end of `ctx` during the formatting
  adds nothing to it. Once `ctx` is done, an exception whose text would be very long has the message
  `<exception str() failed>`: that of a list of more than a million items for one, or of a list of
  strings with more than some 50 million characters in all.
- So `Run` returns within `CancelGrace` and one second of the end of `ctx`, whatever the Python
  code does, apart from what [What it does not interrupt](#what-it-does-not-interrupt) lists.
- The interpreter stays usable: a later Run with another context runs normally. What untrusted code
  left in it stays too: its finalizers, its threads and the functions that it replaced run in the
  later Runs, so give those a `ctx` that ends as well.

```go
ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
defer cancel()
err := interp.Exec(ctx, src)
var exc *orochi.Exception
switch {
case errors.Is(err, context.DeadlineExceeded):
    // The code ran out of time; errors.As(err, &exc) gives the KeyboardInterrupt and its traceback.
case errors.As(err, &exc):
    // The code raised exc.
}
```

#### Where the interrupt is raised

Python code checks at each backward jump of a loop, at each call and at each return from a builtin.
The builtins, which are Go code, check too where they can run for long or without end. In CPython a
`SIGINT` does not stop most of these, `sum(itertools.count())` for example. The checks are in:

- Iterators that can run without end, or for very long: `itertools.count`, `repeat`, `cycle`,
  `product` and the other combinatoric iterators, `iter(callable, sentinel)`, and the iterators of
  `range`, of an `OrderedDict`, of objects with a `__getitem__`, of classes whose `__next__` is a
  builtin, and of the lines of an `io.IOBase`. So `sum(itertools.count())` stops.
- Methods that make a list, a `bytearray` or an `array` of more than 2,048 items longer, and
  methods that set an iterator back (`__setstate__()` of an iterator, `seek()` of a file). A
  builtin can call them for each item that it runs over, as `any(map(l.append, l))` does.
- Loops that read a file to its end, to the end of a line or to that of a pickle: a check at each
  read.
- Nested containers: comparisons, `repr()`, `hash()`, `isinstance()` and `issubclass()` with
  tuples, `json`, `pickle`, `marshal`, `ExceptionGroup.split` and the compilation of an `ast` tree
  check at each container. A list that holds the same list twice, and so on for sixty levels, takes
  a few kilobytes and has more items than a computer visits in a year.
- Builtins that call a function for each item, or add the items, check between two items, also when
  the function is a builtin, as in `sum(map(numbers.count, numbers))`: `map`, `filter`, `sum`,
  `min` and `max` with a key, `sort` and `sorted` with a key, `functools.reduce`, and the iterators
  of `itertools` that call a function. `itertools.chain` checks between two iterables.
- Lookups in a `dict` or a `set` that start again because an `__eq__` changed it.
- Long input that runs no Python code: a parse of `pyexpat` or `xml.etree.ElementTree` checks once
  in 64 KiB of the document and of what its entities stand for, and the load of a pickle once in
  1,024 bytes of its opcodes. A `deque` times a number and `itertools.tee(iterable, n)` check once
  in 1,024 items.
- Conversions: that of a value for another interpreter (`_interpqueues.put`) checks at each item,
  and that of containers to Go values (`Thread.ToGo`, the parameters of a `FuncOf`) once in 1,024
  items.
- Long computations: regular expressions, `hashlib.pbkdf2_hmac` and `hashlib.scrypt`, the
  arithmetic of large ints (products, quotients, powers, greatest common divisors, the conversions
  from and to decimal digits and `Decimal`), and that of `decimal` with many digits, with the
  conversions from and to text. An operation of `decimal` that is interrupted leaves its context and
  its operands as they were. `math.factorial`, `comb` and `perm` check between two products.
- The parser of `compile`, `exec`, `eval` and `ast.parse`, once in 256 tokens. The compiler that
  runs after it does not check.
- Waits, which the cancellation wakes as a signal does:
    - `time.sleep`, locks, conditions, events, queues and joins of threads;
    - `select`, `poll`, `kqueue` and `epoll`, so asyncio's event loop;
    - reads and writes of pipes, terminals and sockets (those of `ssl` too), connects, and the
      lookup of a host name;
    - `os.waitpid`, so `subprocess`, and `os.system`, whose shell is killed;
    - the open of a FIFO, also by the functions that read a file themselves, such as those of `ssl`
      that read certificates;
    - the locks of files (`fcntl.flock`, `fcntl.lockf`, `os.lockf`), `fcntl.ioctl`, `signal.pause`
      and `signal.sigwait`;
    - the statements of `sqlite3`, its backups and Blobs, with their waits for a locked database and
      for a connection that another thread is using.

While a handler of the interrupt runs, within its grace, these builtins run to their end, as calls
do. The checks in nested containers, between two items and in the parser take no steps of
`Options.MaxSteps`: only a `ctx` that ends stops them.

#### What it does not interrupt

- Go code: a host function, the function of `Thread.Detach`, a read from the `io.Reader` given as
  `Stdin` or a write to an `io.Writer` given as `Stdout` or `Stderr`, and one operation of a
  builtin on a very large input. These can take seconds or minutes:
    - the compression or the hash of one large buffer (30 MB took `lzma` ten seconds, 900 MB took
      SHA3-512 three);
    - `set()` and `dict.fromkeys()` of tens of thousands of ints that have the same hash (40,000 took
      `set()` 15 seconds);
    - the sort of a list of many millions of items without a `key`;
    - `time.strftime` with a format of many megabytes.

    The interrupt is raised when they return. A host function can watch `Thread.Context()`, which
    is the Run's `ctx`. Where that is not enough for untrusted code, the `ChildProcess` backend of
    the Executor kills the process.
- A call of `sqlite3` that waits for another connection to the same shared cache (`cache=shared`,
  which a sandbox refuses), for as long as that one is in a call.
- Other threads: threads that the Python code started keep running, as `KeyboardInterrupt` reaches
  only the main thread in CPython. One that keeps the GIL in a builtin, as in
  `sum(itertools.count())`, gives it up to a Run whose `ctx` is done, and to `Close`, at the places
  where the interrupt would stop the builtin. In Go code without such a place, such as the sort of a
  long list or the compression of a large buffer, it gives the GIL up when that returns, and the Run
  ends after that. A Run whose `ctx` is not done waits for the GIL as a thread does in CPython.
- `Interpreter.Close`, which has no `ctx`: an `atexit` function, a non-daemon thread or a `__del__`
  that does not end keeps it from returning. `CloseContext` interrupts them, as the `Close` of an
  `Executor` does.
- On Windows, the blocking waits: the interrupt is raised when they return.

#### Time limits for the start and the end

`New` and `Close` run Python code too: the start imports the first modules (and with `Site` runs the
`.pth` files), and the end waits for the threads that are not daemons, runs the `atexit` functions
and the finalizers, and flushes the standard streams. Both have a form that takes a `ctx`:

```go
func NewWithContext(ctx context.Context, opts Options) (*Interpreter, error)
func (i *Interpreter) CloseContext(ctx context.Context) error
```

- When `ctx` is done, the Python code that runs is interrupted as that of a Run is, in its waits too,
  with `Options.CancelGrace` for its handlers.
- `NewWithContext` then returns an error that wraps `ctx.Err()`. When it has returned an interpreter,
  the `ctx` has no more effect on it.
- A start that fails, for this or another reason, leaves nothing behind. It runs no more Python code:
  the threads that the start began stop, files are closed without a flush, and the `atexit`
  functions do not run.
- `CloseContext` closes the interpreter in any case. The code that has not run by then does not run,
  and the threads that still run end as daemon threads do. When the end of `ctx` interrupted code or
  left some out, the error wraps `ctx.Err()`; otherwise it is what `Close` returns. With a `ctx` that
  is done already it closes as fast as it can.
- While a Run is active, `CloseContext` returns an error at once and closes nothing, as `Close` does.
  While another goroutine closes the interpreter, both wait for that, and the end of the `ctx` of a
  `CloseContext` interrupts the code of that close too.
- Go code of the host is not interrupted: a host function that holds the GIL, a `Reader`, a `Writer`
  or an `fs.FS` of the options. A thread in a host function that has released the GIL, or in a system
  call that nothing interrupts, is not waited for, and ends when that returns.
- A daemon thread can be in a long call that computes without the GIL. The end interrupts a statement
  of SQLite and the derivation of a key (`hashlib.pbkdf2_hmac`, `hashlib.scrypt`), at the latest a
  tenth of a second after it has stopped the threads. Another such call, the compression of a large
  text for one, goes on until it returns. With one processor (`GOMAXPROCS=1`) the end takes longer
  then: Go's collections, which it waits for, share the processor with that call.
- `RunCode` gives its `ctx` to the start and the end of its interpreter, or of its child process.
  When the `ctx` is done before the interpreter is ready, the code does not run: the `Result` has
  the `Stop` of the `ctx`, and `Hint` says so. An `Execute` that starts a new session does the same,
  and `Modules` returns an error then.

#### Step budgets

`Options.MaxSteps` is a budget of steps for each Run, as Starlark-go's `SetMaxExecutionSteps` is
for a thread. A step is one of the checks that the interpreter makes as the code runs:

- a loop's backward jump: each iteration of a `for` or `while` loop or of a comprehension;
- the entry of a Python frame: the call of a Python function, and the resumption of a generator
  or coroutine, except at the `yield` of a `yield from` or an `await`, where the code it delegates
  to takes the steps;
- an item of the iterators of builtins that can run without end, listed above: a step for each
  item, which the iterators of `range`, of an `OrderedDict`, of objects with a `__getitem__` and, for
  the most part, of `itertools.count` and `itertools.repeat` take 1,024 at a time, once in 1,024
  items (a `for` loop over a `range` takes its items itself, without these steps);
- a lookup in a `dict` or a `set` that starts again;
- a call of `__setstate__()` of an iterator or of `seek()` of a file, and each read of a loop that
  reads a file to its end, to the end of a line or to that of a pickle;
- an item of a value that is converted for another interpreter, and a few more where that fails;
- an item of a container that is converted to a Go value (`Thread.ToGo`, the parameters of a
  `FuncOf`), an item that a `deque` times a number adds, an iterator that `itertools.tee` makes and
  a byte of the opcodes of a pickle: 1,024 steps once in 1,024 of them;
- 64 KiB of an XML document and of what its entities stand for: 4,096 steps;
- a check of the signals by Go code that runs long: the regular expression matcher makes one in
  4,096 of its operations, and the arithmetic of ints of more than some 40,000 digits, and that of
  `decimal` with many digits, one in about a millisecond of its work.

A method that makes a list, a `bytearray` or an `array` longer takes no step: a builtin that makes
the list longer that it runs over, as `any(map(l.append, l))` does, stops with the `ctx` or at the
memory limit.

So `for i in range(n): f(i)` takes 2n steps, n backward jumps and n calls of `f`, and every loop
and every recursion takes steps. When the code takes more steps than the budget, the Run is
cancelled as when its `ctx` is done: `KeyboardInterrupt` is raised at the check that goes past the
budget, its handlers run for the grace, and `Run` returns an error that wraps `orochi.ErrMaxSteps`
and the Python exception. With a budget and a `ctx` that ends, the first to come stops the Run,
and `Run`'s error wraps its cause, not the other's. The formatting of the tracebacks takes steps of
the budget too, and has the allowance described above when it runs out. A budget does not bound
waits, which take no steps (`time.sleep(1e9)`): only a `ctx` that ends does.

- The count depends only on what the Run's thread runs: its code, its input (with what the
  reads and writes of files, pipes and sockets return: one that a signal interrupts or that the
  system cuts short checks the signals again) and the state of the interpreter, such as the
  modules that are imported and the patterns in the cache of `re`. It does not depend on the
  machine, its load, the other threads or how the interpreter specializes the instructions: the
  same program with the same budget stops at the same place in every run.
- Finalizers (`__del__`) and the callbacks of weak references run when Go's collector finds their
  objects, not where the program drops them as in CPython. Their steps are counted apart, against
  a budget of the same size: it bounds them, and they do not move the place where the program
  stops. When they take more steps than it, the Run is cancelled too, at a place that depends on
  when Go collected.
- Not counted: Go code that makes none of these checks, such as the compression of a large
  buffer, host functions and the function of `Thread.Detach` (the deadline of `ctx` and the memory
  limit bound them), and the threads that the Python code starts, which the cancellation does not
  interrupt either.
- `Thread.SetMaxSteps(n)` gives the Run n steps more than it has taken, from the Run's function or
  from a host function; 0 removes the budget, and a budget that ran out cannot be renewed.
  `Thread.Steps()` returns the steps taken, without those of finalizers and callbacks.
- The steps are counted only while the Run has a budget: a Run without one counts nothing. With a
  budget, loops, calls of Python functions and generators keep the fast paths of the interpreter:
  the 21 programs of bench/ take 1.5% more instructions than without one (geometric mean), and a
  recursive function that does little else 3% more (2026-12-24).

```go
interp, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, MaxSteps: 10_000_000})
if err != nil {
    return err
}
defer interp.Close()
err = interp.Exec(ctx, src)
var exc *orochi.Exception
switch {
case errors.Is(err, orochi.ErrMaxSteps):
    // The code took more than 10,000,000 steps; errors.As(err, &exc) gives the KeyboardInterrupt.
case errors.Is(err, context.DeadlineExceeded):
    // The code ran out of time.
case errors.As(err, &exc):
    // The code raised exc.
}
```

A Run can set its own budget, and read the steps it took:

```go
err := interp.Run(ctx, func(t *orochi.Thread) error {
    t.SetMaxSteps(1_000_000)
    err := t.Exec(src)
    log.Printf("%d steps", t.Steps())
    return err
})
```

The memory of the process has a limit, `SetMemoryLimit(limit)`, past which Python code raises
`MemoryError`, as CPython does when an allocation fails, where a Go process would grow until the
operating system or the Go runtime ended it. It returns the previous limit; `math.MaxInt64`, the
value at the start, is no limit, and `SetMemoryLimit(-1)` returns the limit and changes nothing.

- The limit is on the memory that stays in use after a collection: the live objects and the memory
  that the Go runtime uses beside them (stacks, metadata), as Go's memory limit
  (`runtime/debug.SetMemoryLimit`) counts it, without the garbage. It is the process's: the
  allocations of the host and of every interpreter count against it.
- An allocation of 32 KiB or more that would not fit raises `MemoryError` at once, after a
  collection that frees what it can: the repetition of a `str`, `bytes` or a list, a huge `int`,
  the growth of a list, `dict`, `set` or `bytearray`, the output of an encoder or of
  `marshal.dumps`, the reading of a whole file. The tables and
  windows of zstd are checked too (700 MB for a compressor of level 22): there the error is a
  `ZstdError` ("Allocation error : not enough memory"), as in CPython.
- A structure that grows by small objects is found by the collections. When one leaves the memory
  over the limit, the threads that run Python code then raise `MemoryError` at their next check (a
  loop's backward jump, a call, the iterators that can run without end, the code that checks the
  signals, the visit of a nested container, the parser of a source), if a collection at the check
  still finds the memory over the limit. Threads that wait (for a lock, I/O or the GIL) are left
  alone, as in CPython it is the threads that allocate that fail. The memory passes the limit by
  what the program allocates while a collection runs: a few MiB when a list of 1,000-byte objects
  grows past a limit of 300 MiB, up to a third of the limit for a long chain of small lists, whose
  marking cannot be done in parallel. With one processor (`GOMAXPROCS=1`) it is more: some 50 MiB
  for that list, and nearly half of the limit for the chain.
- `SetMemoryLimit` sets Go's memory limit to the same value, so that the collector runs as the
  memory nears it. A host that wants another Go memory limit sets it after this call.
- Without a limit, scripts that drop many objects with finalizers (classes with `__del__`, files,
  sockets) can take several times the memory that the host uses itself. orochi starts collections of
  its own when the live heap has doubled, and Go lets the heap double once more before the next one:
  a process whose host kept 700 MB of its own reached 2.4 to 3.5 GB. A smaller `GOGC` makes Go
  collect earlier, for more CPU time.
- Python code can catch `MemoryError` and go on. The collections raise no second one at the next 256
  checks of the thread, so that the handler can let memory go. Code that holds on to its memory
  raises it again after that, and then after each collection. A Run whose `ctx` is done is
  interrupted as usual.
- While asyncio does its own work, the `MemoryError` waits as the interrupt of a Run does (see
  [Cancellation and budgets](#cancellation-and-budgets)), but not longer than until the next
  collection that finds the memory over the limit.
- A large object with a finalizer that the program dropped just before the next large allocation
  can still count, and that allocation then raises `MemoryError`.
- The parser checks the limit, and the steps of `compile()` after it do not: a source of hundreds
  of thousands of lines whose parse stays below the limit can pass it there.
- A program that raises the recursion limit (`sys.setrecursionlimit`) and recurses without end gets
  `MemoryError` late, at about three times the limit.
- Memory that the Go runtime does not allocate is not counted: the maps of `mmap` and the memory of
  SQLite.

```go
orochi.SetMemoryLimit(512 << 20) // MemoryError past 512 MiB
```

The budget of stack depth is not implemented: `Options` has no `MaxDepth`. The intended design
is the Python recursion limit, fixed by the host. Memory has no budget for each interpreter: Go
has no per-interpreter accounting of its heap.

### Faults

A mistake in orochi's own code, or memory of a mapped file that is gone, ends the interpreter in
which it happens. It does not end the program. There are two kinds:

- **A mistake in orochi's own code**: a panic of Go, such as an index out of range, that comes
  neither from the Python code nor from your Go code. The error is an `*InternalError`, with the
  value (`Value`) and the stack (`Stack`) of the panic. It is a bug: please report it at
  https://github.com/i2y/orochi/issues.
- **A mapped file that gets shorter.** When a file that the code has mapped (`mmap`) is cut short,
  by the code or by any other program, or a file with holes is on a disk that is full, part of the
  mapped memory is gone. When the code then uses that part, `python` ends with the signal `SIGBUS`.

The `Run` returns an error that wraps `ErrInterpreterEnded`:

```go
err := interp.Exec(ctx, src)
if errors.Is(err, orochi.ErrInterpreterEnded) {
	var internal *orochi.InternalError
	if errors.As(err, &internal) {
		log.Printf("%v\n%s", internal, internal.Stack)
	}
	interp.Close()
	interp, err = orochi.New(opts) // the old one runs no more code
}
```

- **The code** does not see an exception, as it stopped in the middle of an operation: no `except`,
  `finally` or `__exit__` runs.
- **The interpreter** has ended, with its subinterpreters. Its other Runs and its threads stop when
  they next need the interpreter, and later Runs return the same error. A Run that waits for a
  socket or a pipe stops at once only when its `ctx` can be done.
- **`Close`** closes the interpreter's files, sockets and databases, without running Python code:
  `atexit` functions and finalizers do not run, and what files had buffered is lost. When the fault
  came in a thread after the last Run, or in the end itself, no Run has returned the error, and
  `Close` does; that of `CloseContext` wraps the error of its `ctx` too when that has ended.
  Descriptors that the code held as plain numbers (`os.open`, `os.pipe`) stay open, and child
  processes that it had not waited for stay children of your program, as after any `Close`. So do
  the descriptors that an object closes in its `__del__`, as the pipes of `multiprocessing` do.
- **Databases.** A database of `sqlite3` stays open, with its locks, until each thread of the
  interpreter that has used `sqlite3` has ended. A thread in a wait that does not stop, as a
  `time.sleep` without a `ctx`, or a host function in `Thread.Detach`, can keep it open after
  `Close`. Another interpreter then gets "database is locked", and with `cache=shared` it can wait
  until the thread has ended.
- **The others go on**: the other interpreters and the rest of the program. An `Executor` opens a
  new session (`Result.SessionLost`, with the error in `Result.Crash`), and an application of `asgi`
  or `wsgi` gets a new interpreter. An error of `New` that wraps `ErrInterpreterEnded` is a fault
  while the interpreter started.
- **Work of no interpreter.** A mistake in work that belongs to no interpreter, or to one that has
  ended, ends nothing. The first one in a process is written to standard error with its stack.
- **The `orochi` command** ends, with Go's report of the fault and the status 2.

A panic of your own code is not such a fault. In a Run, a host function, an `fs.FS`, a `Reader` or a
`Writer` it goes on, as any panic does, through the Python code, whose `except` and `finally` do not
see it, and leaves the Run. When you recover it, in the caller of `Run` or in a host function further
out, the interpreter can be used as before: the Python functions that the panic passed have ended
where they were, and each `threading.Lock` and `RLock` that they held in a `with` statement is free
again, as are the locks of files and of imports. What they had done to objects stays done, so a
`Condition` or a `Semaphore` stays as they left it. When SQLite called your function,
the panic goes on once SQLite has returned. The deferred functions of your host functions run with a
panic of orochi's own code too. One of them can recover it, but the interpreter has ended all the
same: the host function runs to its end, and a method of its `Thread` that it calls then does not
return.

Some faults end the program all the same, as Go lets no program go on after them, or as the memory
of the whole process is in doubt: two goroutines that write to one map, no memory left, a fault at
a wild address, and a panic inside the code of SQLite. To keep such a fault away from your program
too, run the code in a process of its own (see "The ChildProcess backend"). A program that recurses
without end is not among them: whatever the recursion limit is, and whether Python functions or
built-in ones call one another, orochi raises `RecursionError` when the stack of a goroutine reaches
256 MB. Go itself ends a program at the limit of `debug.SetMaxStack`, which is 1 GB unless your
program sets it: leave it at 600 MB or more, as a stack doubles when it grows. If you find a
recursion that reaches that limit, please report it as a bug.

On arm64, build your program with Go 1.27.4 or later if your own functions copy from the memory of a
mapping: an older Go can end the program there.

### Audit events

`Options.Audit` is a Go function that sees every audit event (PEP 578) of the interpreter, as the
hooks of `PySys_AddAuditHook` see the events of every interpreter in CPython: `open` (the opening
of a file, by `open`, `os.open`, the imports and the others), `import`, `exec`, `compile`,
`os.listdir`, `os.remove`, `os.mkdir`, `socket.connect`, `socket.bind`, `socket.getaddrinfo`,
`subprocess.Popen`, `os.system`, `os.kill`, `os.putenv` and the other events of CPython's table,
and those that Python code raises with `sys.audit`.

- `compile` comes with the source as `bytes` and the file name; the source is `None` when it is read
  from a file or a terminal, and for `compile` of a syntax tree the two are the tree and `None`. It
  is raised by `compile`, `eval` and
  `exec` of a source, by the import of a module that is compiled, and by the `Exec`, `Eval` and
  `RunFile` of Go code, before the source is parsed.
- It is called with the `Thread` that raises the event, holding its GIL, the event's name and its
  arguments, from the end of `New` until `Close` clears the interpreter (the last event it sees is
  `cpython.PyInterpreterState_Clear`).
- It runs before the hooks that Python code adds with `sys.addaudithook`, which cannot remove it.
  Adding one raises the event `sys.addaudithook`, which it sees too.
- An error it returns aborts the operation that raised the event, which raises it as a host
  function's error is raised: the Python exception of an `*Exception`, made with `Thread.Raise`,
  for one, or a `RuntimeError` with the message of another error. The hooks of
  `sys.addaudithook` are not called then.
- It may run Python code through its `Thread`; the events of that code call it again.

```go
opts.Audit = func(t *orochi.Thread, event string, args []orochi.Object) error {
    switch event {
    case "socket.connect", "subprocess.Popen", "os.system":
        permissionError, err := t.Eval("PermissionError")
        if err != nil {
            return err
        }
        return t.Raise(permissionError, event+" is not allowed")
    }
    return nil
}
```

It lets a host log what the code it runs does, and deny it: writing files, reaching the network,
starting processes. It is not a sandbox by itself: CPython raises no event for some operations,
such as `os.stat`, `os.access` and the reading of `os.environ`, so they cannot be denied. For that,
see "Sandbox".

### Sandbox

`Options.Sandbox` is an allow-list of the files, network hosts and subprocesses that the Python
code of an interpreter may reach, as Deno's `--allow-read`, `--allow-write`, `--allow-net` and
`--allow-run` are. It is checked in orochi's own Go code where the interpreter reaches the
operating system (`posix`, `_io`, `socket`, `ssl`, `sqlite3`, `_posixsubprocess` and the modules
that change the whole process), from the interpreter's first line (`encodings`, `site`) on.
orochi loads no native code (no `ctypes`, no C extensions), so Python code has no other way to
the system.

```go
type Sandbox struct {
    Read  []string // files and directories the code may read
    Write []string // files and directories it may change (and read)
    Net   []string // "host", "host:port", "*.example.com", "ip", "ip:port", "[ipv6]:port", "cidr", "cidr:port"
    Exec  bool     // subprocesses and exec
    FDs   []int    // descriptors of the host that the code may use, besides its own
}
```

```go
work, err := os.MkdirTemp("", "task")
...
interp, err := orochi.New(orochi.Options{
    Stdlib: stdlib.FS,
    Env:    []string{"TMPDIR=" + work}, // tempfile writes where the code may write
    Sandbox: &orochi.Sandbox{
        Read:  []string{"./data"},
        Write: []string{work},
        Net:   []string{"api.example.com:443"},
    },
})
```

- `New` resolves each `Read` and `Write` entry once (an absolute path, its symbolic links
  evaluated) and fails for one that does not exist, for a `Net` entry it cannot parse, and on
  Windows, where the sandbox is not implemented: it never runs code under a sandbox it does not
  enforce. A path under several entries has the rights of the longest: `Write: ["/data"]` with
  `Read: ["/data/ro"]` makes `/data/ro` read-only.
- A refusal raises `PermissionError`: errno `EACCES` for what the entries do not grant, `EPERM`
  for what a sandbox never allows; the path, if there is one, as `filename`, and a `strerror`
  that says the sandbox refused ("Permission denied by the sandbox"). Nothing else changes: with
  `Sandbox` nil, each check is one nil test.

Files:

- A path is resolved component by component from the entry that holds it, each component
  opened relative to its directory without following links, as Go's `os.Root` does. A symbolic
  link is followed inside the sandbox, and `..` too; one that leads out of the entries is refused
  wherever it is, so a link swapped in during the call cannot redirect it. Paths outside the
  entries that lead into one (`/tmp` to `/private/tmp`) are resolved too. A `..` in a path goes
  back from a directory in an entry or above one, and from the working directory and those above
  it; after any other directory, there or not, it is refused.
- Read: `open` without the flags that write or create, `os.stat`, `os.lstat`, `os.access` (which
  returns False), `os.listdir`, `os.scandir`, `os.readlink`, `os.statvfs`, `os.pathconf`,
  `os.getxattr`, `os.listxattr`, `io.open_code` and the imports.
  `os.listdir` and `os.scandir` of a descriptor need a Read entry for the directory it names,
  and so does `DirEntry.stat` of their entries.
  Write: `open` for writing or creating, `os.mkdir`, `os.rmdir`, `os.unlink`, `os.remove`,
  `os.truncate`, `os.chmod`, `os.chown`, `os.utime`, `os.chflags`, `os.lchflags`,
  `os.setxattr`, `os.removexattr`, and for both paths `os.rename`,
  `os.replace` and `os.link` (whose source needs a Write entry too, so that no read-only file is
  linked into a writable directory). Never: `os.symlink`, `os.mkfifo`, `os.mknod`, `os.chdir`,
  `os.fchdir`, `os.chroot`.
- `os.mkdir` of a directory above an entry raises `FileExistsError`, as without a sandbox, so that
  `os.makedirs(path, exist_ok=True)` works for the path of an entry. The code can do nothing else
  with these directories: `os.stat` and `os.listdir` of them are refused.
- A file cannot get the bits `S_ISUID` and `S_ISGID`: `os.chmod`, `os.fchmod`, `os.lchmod` and
  `os.open` raise `EPERM` for them, and so does a copy of the metadata of a file that has one
  (`shutil.copy2`, `shutil.copymode`, `shutil.copytree`). `shutil.copyfile` and
  `shutil.copyfileobj` copy the data alone. A directory can get `S_ISGID`, but not `S_ISUID`.
- `dir_fd` is not available: it raises `NotImplementedError`, the `*at` functions are not in
  `os._have_functions`, and so `shutil.rmtree` uses paths. (`os.supports_dir_fd` still holds
  `os.lstat`, which `os.py` adds for `HAVE_LSTAT`.)
- A change through a descriptor (`os.fchmod`, `os.fchown`, `os.ftruncate`, `FileIO.truncate`,
  `os.posix_fallocate`, `os.utime`, `os.setxattr` and `os.removexattr` of a descriptor, the changes
  of `termios`) needs a Write entry for the file that the descriptor names when it is made
  (`F_GETPATH` on darwin, `/proc/self/fd` on Linux), and is refused when that path is not known.
- `fcntl.fcntl` and `fcntl.ioctl` have a list of commands: the flags and copies of a descriptor
  (`F_GETFL`, `F_SETFL`, `F_DUPFD_CLOEXEC`, ...), locks, a few queries (`FIONREAD`, `TIOCGWINSZ`,
  `F_GETPATH`, ...), and with a Write entry for the file the changes that `termios` makes too,
  `F_PREALLOCATE` and `FICLONE`. An argument must be of the kind and size that the command takes.
  Every other command raises `PermissionError`.
- `os.devnull` may be read and written without an entry. `/dev/fd/N` and `/proc/self/...` are
  paths like the others.
- Imports read the directories and zip files of `sys.path` that Read entries cover; the others
  are as empty ones. The standard library of `Options.Stdlib` is read by the host; a sandboxed
  interpreter never writes its cache of compiled modules.
- `sqlite3.connect` needs a Write entry for the database and its directory, where SQLite makes
  its journals, or a Read entry with a `mode=ro` URI; `":memory:"` and `""` need nothing. A URI
  with a `vfs` parameter or `cache=shared`, which reach the databases of other connections of the
  process, is never allowed. `ATTACH` and `VACUUM INTO` follow the same rules, checked by an
  authorizer that `set_authorizer` cannot remove (it adds its callback after it), and `ATTACH`
  of a name SQLite knows only when it runs (`ATTACH ? AS x`) is refused. Every file that SQLite
  opens, makes, looks at or removes, journals and write-ahead logs too, goes through the same
  resolution: orochi replaces the system calls of SQLite's unix VFS. The pragmas that change the
  process (`temp_store_directory`, `soft_heap_limit`, `hard_heap_limit`) are refused, and so is
  `lock_proxy_file`. An authorizer and a progress handler get `sqlite3.ProgrammingError` when
  they use the connection that calls them, which SQLite's documentation tells them not to do;
  `interrupt()` and other connections are fine.
- `ssl`: `load_verify_locations` (its `cafile`, and its `capath` directories with the files
  later read from them), `load_cert_chain` and `load_dh_params` need Read entries, and
  `keylog_filename` a Write entry. `set_default_verify_paths` and `create_default_context` read
  the system's certificates, which need none.

Network:

- Sockets are `AF_INET` and `AF_INET6` with TCP (`SOCK_STREAM`) or UDP (`SOCK_DGRAM`), and
  `AF_UNIX` with the types `SOCK_STREAM`, `SOCK_DGRAM` and `SOCK_SEQPACKET`. All others raise
  `EPERM`: raw sockets, ICMP sockets, and other protocols. The same holds for a socket made from
  a descriptor (`socket.socket(fileno=...)`, `socket.fromfd`). `socketpair` makes `AF_UNIX`
  sockets only.
- Without a Net entry the code cannot make an `AF_INET` or `AF_INET6` socket: `socket.socket()`
  raises `EACCES`. Such a socket that the host grants (`FDs`) works.
- `connect`, `connect_ex`, `sendto` and `sendmsg` to an internet address need a Net entry that
  holds the address and, if the entry has a port, the port. So does `bind`, where port 0 needs
  an entry without a port. `accept`, and `send` and `recv` on a connected socket, need nothing.
- `listen` on a socket that `bind` gave no address listens on every interface, at a free port. It
  needs an entry without a port that holds `0.0.0.0` (`::` for `AF_INET6`), as `bind` to that
  address does. A socket that is bound to `0.0.0.0` needs the entry of its port, also when the
  host made it, unless it listens already.
- `setsockopt` and `getsockopt` take a fixed list of options: the common ones of `SOL_SOCKET`,
  those of TCP for delays, keep-alive and buffers, and those of IP for the type of service, the
  hop limit, the path MTU, `IPV6_V6ONLY` and multicast. All others raise `EPERM`, and so does a
  value whose length is not the option's.
- Joining a multicast group needs a Net entry that holds the address of the group.
- `send` and `recv` take the common flags, without `MSG_ZEROCOPY`. The only ancillary data that
  `sendmsg` sends are descriptors on an `AF_UNIX` socket (`SCM_RIGHTS`).
- A name resolution reaches the network: `getaddrinfo`, `gethostbyname`, `gethostbyname_ex` and
  the methods given a host name need a Net entry for the name (the same name in any case, or
  `*.example.com` for the names under `example.com`). The global addresses the name resolves to
  become allowed, for the ports of its entry: those whose `ipaddress` object has `is_global`
  true and `is_multicast` false. An address of the loopback interface, or of a private,
  link-local or other special network, needs an entry of its own (`"127.0.0.1:8080"`,
  `"10.0.0.0/8"`), so that a name cannot lead the code to a local service, by DNS rebinding for
  example, or to the metadata service of a cloud at 169.254.169.254. A numeric host needs no
  resolution. `gethostbyaddr`, and `getnameinfo` without `NI_NUMERICHOST`, need an entry for the
  address.
- An `AF_UNIX` path needs a Write entry, as a file does: `bind` makes it, and `connect`,
  `sendto` and `sendmsg` reach the socket there, following links in the sandbox. Linux's
  abstract names are never allowed. `bind` checks the path again and binds while no sandboxed
  code of the process renames, links or removes a name, so the socket is made where the check
  found the directory, and its address stays the path the code gave (`getsockname`).

Descriptors:

- The code may use its own descriptors only: those that the interpreter opened for it (`open`,
  `os.open`, `os.pipe`, `os.dup`, `os.openpty`, `fcntl`'s `F_DUPFD`, `socket`, `accept`,
  `socketpair`, `socket.dup`, `select.kqueue`, `select.epoll`, `os.memfd_create`, `os.eventfd`,
  `os.timerfd_create`, and the descriptors that
  `recvmsg` receives in `SCM_RIGHTS`), the standard streams when they are descriptors
  (`Options.Stdin`, `Stdout` and `Stderr` nil or an `*os.File`), and those that the host grants
  in `FDs`. Other descriptors of the process, such as the files, sockets and pipes that Go code
  opened, are not the code's.
- Every function that takes a descriptor checks it: `os.read`, `os.write`, `os.fstat`,
  `os.close`, `os.dup2` (both ends) and the other functions of `os`, the files that `open` and
  `FileIO` make from a descriptor or an `opener`, `socket.socket(fileno=...)`, `socket.dup`,
  `select`, `poll`, `kqueue` and `epoll`, `mmap`, `fcntl`, `termios`, the dumps of
  `faulthandler`, `signal.set_wakeup_fd`, the descriptors that `sendmsg` sends, and the
  `pass_fds` and standard streams of a subprocess. For the code, any other number is a descriptor
  that is not open: `OSError` with errno `EBADF` and the `strerror` "Bad file descriptor: not a
  descriptor of the sandbox". So `os.isatty` returns False and `os.device_encoding` None for it,
  `poll` reports `POLLNVAL`, `os.closerange` closes the code's descriptors only, and a dump of
  `faulthandler` into it writes nothing: code that probes descriptors, as `subprocess` does,
  sees numbers that are not open.
  `kqueue.control` registers the code's descriptors, timers, user events and signals;
  `KQ_FILTER_PROC` and the other filters, which watch other processes and the system, raise
  `EPERM`.
- The host's descriptors stay the host's: `os.close` of a standard stream or of one of `FDs`
  only stops the code from using it, and `os.dup2` over one raises `EPERM` (the standard streams
  are the whole process's). `os.dup` of one is the code's own. `os.dup2` to a number that is not
  open raises `EBADF`, as the host could open that number in the meantime.
- A close takes the number from the code before it closes the descriptor, and a descriptor that
  another thread is reading, writing or waiting on is closed when that call returns: a number
  that the kernel gives back to the host is never the code's. The closes of finalizers go the
  same way. What the code left open is closed when the interpreter ends (`Close`).
- A subprocess gets the descriptors of `pass_fds` and its standard streams, which must be the
  code's; with `close_fds=False`, the code's inheritable descriptors, not the host's.

Mapped memory (`mmap`):

- The memory of a mapping is always readable, whatever `prot` says.
- `mmap.mmap`, `madvise` and `flush` have a list of flags. `MAP_FIXED`, which would replace memory
  of the program, the flags and the advice that take memory of the whole machine, such as
  `MAP_HUGETLB`, `MAP_LOCKED` and `MADV_HWPOISON`, and every value that is not in the list raise
  `PermissionError`.
- SQLite does not map database files: `PRAGMA mmap_size` has no effect.
- Code that cuts a file short while it is mapped, and then uses the memory that is gone, ends its
  interpreter and not your program (see "Behavior of the package").
- Do not let a `Write` folder hold programs or libraries that your program or its users run: on
  macOS, a change to one that is in use can end the processes that use it.

Flags and modes:

- A sandbox gives the system only the flags, modes and numbers that it knows, which are those that
  the modules have names for. An unknown one raises `EPERM`: in `os.open`, `os.pipe2`,
  `os.lseek`, `seek` of a raw file, `os.preadv`, `os.pwritev`, `os.sendfile`, `os.splice`,
  `os.statx`, `os.posix_fadvise`, `os.getrandom`, `os.memfd_create`, `os.eventfd`,
  `os.timerfd_create`, `os.chflags`, `posix._fcopyfile`, `fcntl.flock`, `fcntl.lockf`,
  `socket.shutdown`, `epoll.register`, `kqueue.control`, `resource.getrusage` and the clocks of
  `time`. `os.access` returns False for an unknown mode. `os.sysconf`, `os.pathconf` and
  `os.confstr` raise `EINVAL` for an unknown name.
- Also refused: `O_ASYNC`, huge pages (`MFD_HUGETLB`), and what keeps the machine awake
  (`CLOCK_REALTIME_ALARM`, `EPOLLWAKEUP`).
- On Linux `os.setxattr` and `os.removexattr` change the attributes `user.*` and the access
  control lists only.
- `os.open` never makes a terminal the controlling terminal of the process.

Processes:

- Without `Exec`, `subprocess`, `os.system`, `os.execv`, `os.execve`, `os.posix_spawn`,
  `os.posix_spawnp`, the `os.spawn*` functions and `os.pidfd_open` are refused, and so are
  `os.wait`, `os.waitpid` and the other waits, which reap the children of the whole process, and
  `multiprocessing`'s semaphores. A child process is not sandboxed.
- Without `Exec`, code may ask only about its own process: `os.getpgid`, `os.getsid`,
  `os.getpriority`, `os.sched_getscheduler`, `os.sched_getparam`, `os.sched_rr_get_interval`,
  `os.sched_getaffinity` and `resource.prlimit` raise `EPERM` for the pid of another one, whether
  it exists or not, and `os.getpriority` for another process group and for a user.
- Never allowed, as they change the whole process: `os.kill`, `os.killpg`, `os.abort`,
  `signal.pthread_kill`, `signal.raise_signal`, `signal.pidfd_send_signal`, `signal.signal`,
  `signal.siginterrupt`, `signal.alarm`, `signal.setitimer`, `faulthandler.enable`,
  `faulthandler.register`, `faulthandler.dump_traceback_later(exit=True)`, `os._exit`, `os.setuid`,
  `os.setgroups`, `os.initgroups` and the other functions that set ids, `os.setpgid`, `os.setpgrp`,
  `os.setsid`, `os.tcsetpgrp`, `os.login_tty`, `os.nice`, `os.setpriority`, `os.sched_setscheduler`,
  `os.sched_setparam`, `os.sched_setaffinity`, `os.setns`, `os.unshare`, `os.umask`, `os.sync`,
  `resource.setrlimit`, `resource.prlimit`, `time.clock_settime`, `socket.sethostname`,
  `_posixshmem.shm_open` and `shm_unlink`.
- Allowed: the environment, which is the interpreter's own (`os.environ`, `os.putenv`);
  `time.tzset`, whose zone is the interpreter's; `signal.pthread_sigmask`, `signal.sigwait` and
  `signal.set_wakeup_fd` (of a descriptor of the code), which are the interpreter's; and
  information about the system: `os.uname`,
  `os.cpu_count`, `os.getpid`, `os.getuid` and the other ids, `os.getcwd`, `os.getloadavg`,
  `os.sysconf`, `os.confstr` (but not macOS's directories of the user; the version of glibc on
  Linux is read from the system's `libc.so.6`, whatever the entries say), `os.urandom`,
  `os.getrandom`, `socket.gethostname`, the network interfaces (`socket.if_nameindex`,
  `if_nametoindex`, `if_indextoname`), `pwd`, `grp`, the resolver's files (`/etc/services`,
  `/etc/protocols`), the proxy settings of macOS (`_scproxy`, which `urllib.request` reads), and the
  time zone files of the system.

`TestSandboxClasses` lists the functions and methods of the built-in modules (4,146 on darwin):
each has a class (pure, information, descriptor object, descriptor, path read, path write,
descriptor change, network, subprocess, process), and the test calls each one of a checked class
in a sandbox and expects the refusal, and calls the 25 functions of other classes that also take
a descriptor with a descriptor of the host, which must give `EBADF`.

What the sandbox does not cover:

- Go code: host functions and modules, `Options.Audit`, the files of `Options.Stdlib`, the file
  that `RunFile` runs (the host opens it), and `Thread.Detach`. A host function can keep to the
  sandbox by itself: see the next section.
- The descriptors that a child process, outside the sandbox anyway, inherits: a child of
  `subprocess` inherits the standard streams of the process (0, 1 and 2) when the code gives it
  none, and a child of `os.system`, `os.execv` and the others every inheritable descriptor of the
  process.
- SQLite's temporary files, which it makes in the temporary directory of the process (its
  `TMPDIR`, which the host sets).
- What another process does: a hard link from an entry to a file outside that already exists, a
  bind mount, a directory that another process moves out of an entry while a call runs, or a
  link that it renames into the path of an `AF_UNIX` `bind` between the check and the bind.
- `connect`, `sendto` and `sendmsg` to an `AF_UNIX` path on darwin check the path and then give
  it to the kernel, so a link that the code renames into place between the two is followed (a
  link it cannot make: it needs one that already exists in a Write entry, pointing out, which
  `os.link` can copy). On Linux the kernel is given the socket that the check found.
- Resources: time, memory, disk space, threads, descriptors (see "Cancellation and budgets").
  The files of `os.memfd_create` on Linux are memory of the kernel, which `SetMemoryLimit` does
  not count.
- Information about the system, as listed above, and whether a link outside the entries leads
  into one, or to a directory above one.

An interpreter can only be sandboxed when it is made; a sandbox cannot be lifted, and the
subinterpreters of a sandboxed interpreter share its sandbox and its descriptors. Code that the
host does not trust should still run in a process of its own under the operating system's
isolation (containers, seccomp and Landlock on Linux, `sandbox-exec` on macOS) and its resource
limits: they cover Go code and every descriptor, and do not depend on orochi being right. The
`ChildProcess` backend of `Executor` does this itself: it confines its child to the sandbox with
Landlock and seccomp, or Seatbelt (see "The ChildProcess backend"). The
sandbox gives an embedding a narrower interpreter in its own process, whose refusals are Python
exceptions the code can handle.

### Permissions: the sandbox for Go code

`Thread.Permissions()` returns a `*Permissions`: what the code of the interpreter may reach, for a
host function that opens a file or a connection which the code has named. It is taken with the
Thread, and needs none afterwards: any number of goroutines may use it at once, without the GIL.
Without a sandbox it allows everything. After the end of an interpreter with a sandbox it refuses
everything.

- `Open(path)` and `OpenFile(path, flag, perm)` open the file as the sandbox does for `os.open`: a
  link cannot lead out of the entries, whoever puts it there and when. They open directories too, to
  list them. The code cannot use the descriptor.
- `DialContext(ctx, network, address)` connects by TCP or UDP. A name needs an entry before it is
  looked up, and the address that it leads to is checked right before the connection, as that of
  `socket.connect` is: an address that is not global needs an entry of its own.
- `MayRead(path)`, `MayWrite(path)` and `MayConnect(address)` return nil or the error and open
  nothing. They are for code that cannot open through the sandbox, and for errors before the work
  begins.
  - The code can change what a path leads to between the check and the use, if an entry that it may
    write holds a link that leads out.
  - For a file or directories that are not there yet, they answer for the directory that is to hold
    them. A path that goes on with `..` after a directory that is not there is an error, as for
    `open`, and so is a link into one.
  - They follow a link at the end of the path. To remove or rename a name, ask for its directory.
  - `MayConnect` takes `"host:port"` and looks up no name. For a name, nil means that the code may
    look it up and that an entry allows the port.

A refusal is `PermissionError` for Python code, with the `errno`, `strerror` and `filename` that
`open` gives it; for a connection, `filename` is the address. The other errors of files are raised as
`open` raises them too, such as `FileNotFoundError`. In Go, `errors.Is(err, orochi.PermissionError)`
and `errors.Is(err, fs.ErrPermission)` hold. An error that wraps one is raised with its type and the
message of the whole error.

These methods raise no audit event (`Options.Audit`), as they are calls of the host.
`TestPermissionsFiles` opens each of its paths with `Permissions` and with `os.open` in a sandbox and
compares the results.

### Running code from AI agents: Executor and RunCode

`Executor` runs the code that an AI agent writes, as CodeAct and code mode have a model write
code instead of calling tools one at a time, without a container: in the process of the Go
program, or in a child process of its own (`ChildProcess`). `RunCode` runs one program in a fresh
interpreter; an `Executor` is a session, an interpreter whose names stay from one `Execute` to the
next, as a notebook's kernel keeps them. The code runs under a sandbox, with limits on each call,
and each call returns a `Result`, which encodes to JSON for the model.

```go
tools := []orochi.Tool{{
    Name:        "weather",
    Description: "weather(city) returns the forecast of a city as a dict.",
    Params:      []string{"city"},
    Call: func(ctx context.Context, args string) (string, error) {
        var in struct{ City string }
        if err := json.Unmarshal([]byte(args), &in); err != nil {
            return "", err
        }
        // JSON text, which the code gets as json.loads reads it, or any text, a str.
        return fmt.Sprintf(`{"city": %q, "summary": "sunny", "high": 21}`, in.City), nil
    },
}}
e, err := orochi.NewExecutor(orochi.ExecOptions{
    Stdlib: stdlib.FS,
    Tools:  tools, // import tools; tools.weather("Kyoto")
    Limits: orochi.Limits{Timeout: time.Second, MaxOutput: 64 << 10},
    // Sandbox nil: the code may open no file, host or process.
})
if err != nil {
    return err
}
defer e.Close()
res, err := e.Execute(ctx, "import tools\nw = tools.weather('Kyoto')\nprint(w['summary'])\nw['high']")
if err != nil {
    return err // the Executor cannot run code (it is closed)
}
// res.Stop is "finished", res.Stdout "sunny\n" and res.Value "21", repr() of w['high'].
// The next Execute sees w. An exception of the code is res.Exception (open('/etc/hosts')
// gives PermissionError), and a stop of a limit res.Stop ("time" for `while True: pass`).
reply, _ := json.Marshal(res) // for the model
```

`ExampleExecutor` in example_executor_test.go runs this example.

The options (`ExecOptions`):

- **The sandbox.** `Sandbox` is the interpreter's sandbox (see "Sandbox"). When it is nil, the
  code may reach no file, host or process: an empty `Sandbox`. Only `NoSandbox`, set explicitly,
  runs the code with the rights of the process, which Windows needs, as the sandbox is not
  implemented there. Every refusal is the code's `PermissionError`, which the `Result` shows.
- **The interpreter.** It runs without `site`, with the standard library of `Stdlib` and the
  entries of `Path`, `Env` as `os.environ` (empty when nil), `Args` as `sys.argv` and `Stdin`,
  the bytes that the session's code reads from its standard input (end of file at once when nil).
  `exit`, `quit` and `help` are in the builtins, as `site` puts them there.
- **The tools** (`Tools`, in the module `ToolModule`, `tools` by default): Go functions that the
  code calls with keyword arguments, or with the positional ones that `Params` names, or with one
  dict. The arguments go to `Call` as the JSON object that `json.dumps` makes of them (a value it
  cannot encode is the code's `TypeError`), and the result comes back as `json.loads` reads it, or
  as a `str` when it is not JSON. An error of `Call` is raised as the module's `ToolError`, with the
  error's text. `Call` runs without the GIL, with the `ctx` of the Execute, which the limits end: it
  should return then, as Go code cannot be interrupted, and the code gets the interrupt of the limit
  instead of a `ToolError`. A tool must not call `Close`, `Execute` or `Modules` of its own
  `Executor`, nor wait for a goroutine that does: they wait for the Execute that runs, and that one
  waits for the tool. To end the session from a tool, start a goroutine that calls `Close`, and
  return. A tool can be called only while an Execute runs; a thread that calls it between Executes
  gets `ToolError`. With `Async` the function is a coroutine function (see "Go functions that Python
  code awaits"), so that `await asyncio.gather(tools.a(1), tools.b(2))` makes both calls at once.
  The `ctx` of `Call` is then also done when the code cancels the `await`: a call that still waits
  for its turn is not made, and one that runs counts for the limits until it returns. The first
  panic of such calls leaves `Execute`, a further one is dropped, and that of a call that the code
  no longer waits for ends the program. A program that recovers the panic of a tool can go on with
  the session: the code that called the tool has ended there (see "Faults"). With `ChildProcess`
  the code is ended as by a cancellation first, so its `finally` blocks run, and then the panic
  leaves `Execute`. The program of the child must know asynchronous tools too: an older one is
  refused.
  `MaxConcurrent` limits the calls of a tool at once. `Mutating` and `Keys` keep conflicting calls
  apart: `Keys` names, from the call's JSON arguments, the state that the call touches, and a call
  of a mutating tool runs alone among the calls that share a key with it, while the calls of tools
  that are not mutating share keys, as reads do (a nil `Keys` is every key; an error of `Keys` is
  the code's `ToolError`, and the tool is not called). The calls wait in the order that the code
  made them, so that a stream of reads does not starve a write. A call that waits when the Execute
  ends is not made: the interrupt is raised there (in a thread of the code, `ToolError`), and the
  `Result` stops as the end of the Execute says. Both backends have the same limits, applied in the
  host.
- **The modules** (`Modules`): host modules that the code can import, as those of
  `Options.Modules`. They are for functions that compute. `Limits` does not count their calls, the
  sandbox does not check their Go code, and `Tool.Mutating`, `Tool.Keys` and `MaxConcurrent` have no
  counterpart for them, so what reaches outside belongs in `Tools`.
- **The limits of each Execute** (`Limits`; a zero field is its default, which has a name:
  `DefaultTimeout`, `DefaultMaxOutput` and so on): `Timeout` (30 seconds;
  negative for none, which leaves the deadline of the `ctx` of `Execute`), `MaxSteps` (the step
  budget of "Cancellation and budgets"; none by default), `MaxOutput` (the bytes of stdout and
  stderr together that the `Result` keeps, 1 MiB; the rest is dropped and counted, and the code
  goes on; it bounds `Value` too), `MaxToolCalls` (1,000), `MaxConcurrentToolCalls` (the tool
  calls that run at once, 16; the others wait without the GIL; negative for no limit) and
  `MaxResultSize` (the bytes of all the output and of the results of the tools, kept or not, 64
  MiB). A limit stops the code as the `ctx` of a Run does: `KeyboardInterrupt`, with `CancelGrace`
  for its handlers. `Timeout` bounds `Modules` too, whose import finders the code can replace. The
  call past `MaxToolCalls` is refused with `ToolError` as well. A session
  has no totals: the host adds up the `Result`s if it wants a budget for the whole session.
- **The backend.** `Backend` selects where the code runs: `InProcess`, the zero value, in an
  interpreter of the host's process, or `ChildProcess`, in a child process of its own, with the
  same API and the same `Result` (see "The ChildProcess backend" below).

The `Result` of an Execute:

- `Stop`, a `StopReason` (the constants `StopFinished`, `StopException` and so on): `finished`; `exception` (an exception that the code did not catch); `exit` (`SystemExit`:
  `sys.exit`, `exit()`, `raise SystemExit`, with `ExitCode` as the python command makes its exit
  status, and the text of a code that is not an int in `Stderr`); `memory` (`MemoryError`); `time`
  (the `Timeout` or the deadline of `ctx`); `cancelled` (`ctx` was cancelled); `steps`;
  `tool_calls`; `result_size`; `crash` (with `ChildProcess`: the child process ended during the
  Execute, by itself or after a fault in your program, whose error is in `Crash` then; in process:
  the interpreter ended by a fault, whose error is in `Crash`, see "Faults").
- `SessionLost`: the child process of the session, or in process its interpreter, ended during the
  Execute, and with it the names that the earlier code defined and, with `ChildProcess`, the output
  of this Execute. `Stop` is `time` or `cancelled` when the host killed the child after the grace,
  and `crash` otherwise. The next Execute runs in a new session with the same options.
- `Stdout` and `Stderr`, up to `MaxOutput`, cut at the start of a character, and
  `OutputDropped`. The output of the session's threads between two Executes comes at the start of
  the next `Result`. `sys.stdout` is buffered and `sys.stderr` is line-buffered, as with a pipe in
  CPython, so the two are not interleaved line by line.
- `Value`: `repr()` of the value of the last statement of the code when it is an expression, as
  the REPL shows it; empty when it is not one or the value is `None`. The code is parsed as a
  module (`compile` with `PyCF_ONLY_AST`); when its last statement is an expression, the module
  runs without it and the expression is evaluated after it, as IPython does. Each Execute is
  compiled as the module `<cell-N>`, whose source is in `linecache` for the tracebacks, and the
  `__future__` imports of one Execute hold for the next, as the REPL's do.
- `Exception`, an `ExceptionInfo`: the exception that ended the code. `Type` is its type as the last line of the
  traceback names it (`ValueError`, `json.decoder.JSONDecodeError`), `Message` is `str()` of it,
  and `Traceback` is what `traceback.format_exception` makes of it, from the frames of the code
  on: a syntax error has the line and the caret of CPython. For a stop of a limit it is the
  `KeyboardInterrupt`, whose traceback shows where the code was. `MissingModule` is the name of
  the module of a `ModuleNotFoundError`. For numpy, pandas, scipy, sklearn and matplotlib, `Hint`
  says that they are not available and to write the code with the standard library (`csv`,
  `statistics`, `math`, `datetime`, `collections`, `json`, `sqlite3`); the exception itself is
  CPython's. Of the standard library, only the modules whose C part orochi does not have are
  missing: `ctypes`, `curses`, `readline`, `tkinter` and `turtle`, and those of
  Windows (2026-12-18; `tracemalloc` can be imported, but its `start()` raises
  `NotImplementedError`). `Executor.Modules` lists the modules that
  the code can import, without importing them, for the host to describe to the model: those of
  the standard library that work, the built-in ones, those of `Path` that the sandbox lets the
  code list, and the module of the tools.
- `Hint` also helps with `await`: when the value is a coroutine that nothing awaited, or when asyncio
  raises because the code uses an event loop in the wrong place, it says where to write `await`.
- `Duration` (wall time), `Steps` (counted only under `MaxSteps`), `ToolCalls`, `ResultSize`, and
  `ProcessMemory`: the memory in use when the Execute ended, as `SetMemoryLimit` counts it (the
  live objects of Go's heap at its last collection and the memory of the runtime beside them). It
  is the whole process's: Go has no accounting of the memory of one interpreter. With
  `ChildProcess` it is the child's.

Code with `await` at its top level (`async for` and `async with` too):

- It runs in an event loop of asyncio that is made for the Execute and ends with it, as that of
  `asyncio.run` does: the tasks that still run are cancelled, and the asynchronous generators are
  closed. The loop has ended when `repr()` makes `Value`.
- So a task, a queue, a lock or a connection of asyncio belongs to the Execute that made it. The
  other names of the session stay, as always.
- Inside such code `asyncio.run` raises `RuntimeError`, as it does in every running event loop: the
  code writes `await main()`. Code without a top-level `await` runs without an event loop and may
  call `asyncio.run`.
- A limit interrupts the code where it waits: `KeyboardInterrupt` is raised at its `await`, and its
  handlers run, on the event loop, within the grace. A task whose code runs at that moment gets the
  interrupt too. Then the tasks that are left are cancelled. Code that waits at the end of an
  `asyncio.TaskGroup` gets the interrupt when the tasks of the group have ended. When a limit comes
  after the end of the code, while the tasks that are left end, it cancels them once more.
- The first top-level `await` of a session imports `asyncio`, which counts for the time limit and
  the step budget of that Execute.

The threads of the code:

- The code of the Executes runs in the interpreter's main thread, one Execute at a time, so
  `threading.main_thread()` is the thread of the Executes, and the threads that the code starts
  are not daemons unless it says so, as in a program.
- The threads that the code starts keep running between Executes, as a notebook's do; the limits
  of an Execute do not stop them.
- `Close` interrupts them, as a limit interrupts an Execute's code: `KeyboardInterrupt`, in their
  waits too, with the grace for their handlers. It then closes the interpreter, whose
  finalization waits for the threads that are not daemons and runs the `atexit` functions, within
  one more grace. A thread that runs still then ends when it next wants the interpreter, as a
  daemon thread does at the end of CPython, and one that waits is woken for it; their goroutines
  end with them. Their output then is dropped.
- `RunCode` closes its interpreter as the python command ends: it waits for the threads that are
  not daemons, and its time limit interrupts them; what they and the `atexit` functions write is
  in the `Result`.
- The interpreters that the code makes (`concurrent.interpreters`) share the sandbox, and their
  threads stop with those of the session.

The memory limit is the process's (`SetMemoryLimit`). An Executor does not set it: the host sets
it once, to what the process may use, host and sessions together, and the code that passes it
gets `MemoryError` (`Stop` is `memory`), and so does the code of every other interpreter that
allocates then. `ProcessMemory` shows how close the process is to it. With `ChildProcess`,
`ExecOptions.MemoryLimit` is the limit of the session's child process alone.

What the Executor does not cover, beside what "What the sandbox does not cover" lists:

- The sandbox covers the code, not the Go code of the tools, which runs with the rights of the
  process, nor amounts of resources: CPU time, memory, disk space, threads.
- There is no sandbox on Windows: an Executor there needs `NoSandbox`.
- In process, the memory limit is the process's, so code that takes the memory gives
  `MemoryError` to the code of the other sessions and to the host's interpreters. `ChildProcess`
  gives each session its own.
- There is no budget of stack depth that the host sets. The recursion limit stops the recursion of
  Python functions with `RecursionError`, and the calls of built-in functions, the passes of the
  compiler, `repr()`, `==`, `json`, `pickle`, `copy` and `re` stop at a stack of 256 MB. An error
  that Go lets no program survive, as when no memory is left, ends the process: with
  `ChildProcess`, the child, and the session is lost.
- Go code that runs long without checks, such as the compression of one large buffer
  (`lzma.compress(os.urandom(3 * 10**7))`), is interrupted only when it returns, as `SIGINT` waits
  for C code in CPython. With `ChildProcess` the host kills the child when the grace after the limit
  is over.
- The threads that the code leaves running between Executes take CPU time until `Close`.

#### The ChildProcess backend

`Backend: ChildProcess` runs the session in a child process. The child makes an in-process
`Executor` from the options that the host sends it. So the code, the sandbox, the limits and
every field of the `Result` are those of `InProcess`. A test runs the same programs in both
backends and compares the `Result`s byte for byte, except `Duration` and `ProcessMemory`.

- **The child's program.** `ExecOptions.Command` names it. When it is nil, `NewExecutor` looks for
  the `orochi` command in `PATH`, and its error says so when the command is missing. Otherwise the
  program must be the orochi command, or a program whose `main` calls `ChildMain` first, before it
  reads its flags or opens anything:

  ```go
  func main() {
      orochi.ChildMain(stdlib.FS) // serves the host and exits when an Executor started this process
      // ...
  }
  ```

  So a host can be its own child: `Command: []string{exe}`, with `exe` from `os.Executable`. The
  host and the child talk JSON Lines over the child's standard input and output. The protocol has
  a version, which `NewExecutor` checks. It is internal, so the host and the child should be the
  same version of orochi.
- **What the child gets.**
  - **Descriptors.** `ChildMain` moves the protocol to descriptors that the code cannot use under
    a sandbox and that subprocesses do not inherit. Descriptor 1 becomes a copy of descriptor 2,
    and descriptor 0 the null device, as `orochi --mcp` does.
  - **Environment.** It is minimal, so that the host's secrets do not reach the child: the
    variable that marks the child, and the host's `GOGC`, `GOMAXPROCS`, `GODEBUG` and `GOTRACEBACK`
    when they are set (and `SYSTEMROOT` on Windows). The code's `os.environ` is still `Env`.
  - **Options that the child does not take.** `Stdlib` is ignored: the child has the standard
    library of its program. `Sandbox.FDs` must be empty, as they are descriptors of the host.
  - **Tools.** They run in the host, and the child calls them over the protocol.
  - **Modules.** They run in the child. The host sends the names of `ExecOptions.Modules`, and the
    child takes the modules of these names from the arguments of its `ChildMain`, or of its
    `command.Main`. `NewExecutor` fails when the child has no module of a name.
- **The confinement.** With a sandbox, the operating system confines the child to it as well,
  before the child runs any code (`ExecOptions.Confine`, whose zero value is `ConfineSandbox`).
  So a bug in orochi's own checks is contained by the kernel, and the programs that the code starts
  with `Exec` are confined too.
  - **Linux.** The child applies Landlock and a seccomp filter to itself, with no_new_privs, on
    every thread. Landlock restricts only the thread that calls it (the flag of ABI 8 for all the
    threads is not used yet), so the child confines one thread and executes itself again from it:
    every thread of the new image inherits the confinement, and the child checks that it is in
    effect before it runs any code.
    Builds with and without cgo work the same way. Read entries are read-only trees, and Write
    entries read-write trees. The filter refuses `ptrace` and `process_vm_readv`/`writev`, mounts
    and namespaces (`unshare`, `setns`, `clone` with their flags; `clone3` gets `ENOSYS`), `bpf`,
    `perf_event_open`, `userfaultfd`, io_uring, the keyrings, kexec and modules,
    `open_by_handle_at`, `personality` beyond the default, `iopl`/`ioperm`, setting the clock, swap,
    reboot and `acct`, with `EPERM`. It kills a process that makes a system call of another
    architecture (i386, x32). Without `Exec` it refuses `execve` and signals to other processes.
    Without `Net` and `Exec`, TCP and UDP sockets can be made, as in process, but `connect`, `bind`,
    `listen`, `sendmsg`, `sendto` to an address and multicast joins are refused, and every other
    socket but `socketpair`; with `Exec` and without `Net`, no IP socket can be made at all.
    Landlock's later ABIs add TCP (ABI 4) and the scoping of abstract Unix sockets and signals (ABI
    6). A kernel with an older ABI gets what it has, and `Executor.Unconfined` names what is
    missing.
  - **macOS.** The host starts the child as `/usr/bin/sandbox-exec -p <profile> -- <command>`,
    with a profile made from the sandbox that starts from `(deny default)`.
  - **What the child needs besides the entries** is listed in the doc comment of `Confinement`: its
    executable (which it may execute on Linux, and then the dynamic loader and, read-only, the
    system's libraries for a cgo build), `/dev/null` and the random devices, the time zone
    files, the files of the information that the sandbox allows (`pwd`, `grp`, `/etc/services`),
    with `Net` the resolver's files and the CA certificates, with `Exec` the system's programs and
    libraries, and on macOS the system's libraries, dyld's cache, the metadata of the directories
    above the entries and the listing of the working directory (macOS's `getcwd` reads it). The
    child writes no cache on disk.
  - **What only orochi checks.** The hosts of `Net`: any `Net` entry opens IP sockets to every
    host for the kernel. A Read entry under a Write entry, on Linux: Landlock cannot make it
    read-only (Seatbelt can). Before Landlock ABI 9, the kernel cannot check the path of an
    `AF_UNIX` socket, so `socket(AF_UNIX)` is refused, which is narrower than orochi's rule.
  - **Failing closed.** Where the system cannot confine the child, `NewExecutor` fails: a Linux
    kernel without Landlock, a seccomp filter that the kernel refuses, a second stage that cannot
    run or finds its confinement missing, a macOS without `sandbox-exec`, or a profile that it
    rejects. A child whose program does not confine itself (an older build of orochi) is
    refused too. `ConfineNone` leaves only orochi's own checks, for a `Command` that confines the
    child otherwise, such as bubblewrap or a container. With `NoSandbox`, `Confine` has no effect.
- **The memory limit.** `MemoryLimit` is the child's `SetMemoryLimit`: code that passes it gets
  `MemoryError`, and the session goes on. With `InProcess`, a non-zero `MemoryLimit` is an error.
- **The losses.**
  - **The hard kill.** The host kills the child when its code has not stopped within a grace
    after its time limit, or after the cancellation of the `ctx`. The grace is `CancelGrace` for
    the handlers, `CancelGrace` again (at least a second) for the description of the exception,
    and one second more.
    - On Linux and macOS the kill takes the child's process group, so the subprocesses of the code
      end too, unless they started a session of their own.
    - The `Result` then has `SessionLost`, and `Stop` is `time` or `cancelled`.
  - **A crash.** When the child ends by itself during an Execute (a fatal error of Go, a signal,
    `os._exit`) or breaks the protocol, `Stop` is `crash`. `Stderr` has the end of what the child
    wrote to its standard error, and how it ended.
  - **What is lost.** The output of the lost Execute is gone with the child, and so are the names
    of the session. `Hint` tells the model. The next `Execute` or `Modules` starts a new child
    with the same options.
  - **A child that ended between two Executes,** for example through a thread of the code: the
    next `Execute` returns `crash` with `SessionLost` without running its code, and `Modules`
    returns an error.
- **Start, close and the end of the host.**
  - **Start:** `NewExecutor` waits for the child to be ready, for a minute at most.
  - **Close:** `Close` asks the child to close its `Executor` as `Close` does in process. It waits
    as long as the kill of an Execute does, and then kills the child.
  - **RunCode:** it starts a child, runs the code there with RunCode's wait for the threads, and
    ends the child, with one more grace before the kill.
  - **The end of the host:** the child sees the end of its input. It closes its `Executor` within
    the same time, and exits.
- **Sizes.** A message of the protocol is at most 64 MiB, or 8 times `MaxOutput` when that is
  more. Code larger than about three quarters of that is an error of `Execute`, and a tool call
  whose arguments or result are that large fails with `ToolError`.
- **Windows.** The kill ends the child but not its subprocesses. The sandbox is not implemented
  there either, as in process.

### Web applications: asgi, wsgi and serve

[Web applications](guide/web.md) is the guide. This section has the rules.

- **The handler.** `asgi.New(ctx, asgi.Config)` and `wsgi.New(ctx, wsgi.Config)` return an `*App`,
  which is an `http.Handler`. `New` opens the interpreters, imports the application in each, lets
  an ASGI application start (`lifespan.startup`), and returns when all of them can serve, or with
  the first error. The `ctx` of `New` ends only this wait.
- **The interpreters.** `Config.Interpreters` is their number; 0 is one. Each is made with
  `Config.Options` and has its own GIL and its own copy of the application. `App` gives a request
  to the interpreter that has the fewest. `Options.MaxSteps` must be 0, since the
  budget would be that of all requests together.
- **Requests in one interpreter.** ASGI requests are tasks of its asyncio event loop, whose
  selector is Go code: the loop waits on Go channels, and polls the operating system only for the
  descriptors that the application registers. `asgi.Config.MaxRequests` limits their number (0 is
  no limit). WSGI requests run in threads, `wsgi.Config.Threads` at once (0 is 1). Requests beyond
  the limit wait in Go, not in an interpreter.
- **The GIL.** Reading a request's body and writing its response happen on the goroutine of
  `net/http`, without the GIL. At most 64 KiB of a body or a response wait between it and the
  application: `receive()` and `send()` then wait, and so does the client.
- **Errors.** An exception that the application does not handle is a response with status 500, or
  an aborted connection when the response has begun. The traceback goes to `Config.Logf`, which is
  `log.Printf` by default.
- **An interpreter that ends.** `SystemExit` or `KeyboardInterrupt` in a task of the application's
  own, `MemoryError` in the event loop itself, or a fault (see "Faults") ends the interpreter.
  Its requests fail as for an exception, and a new interpreter takes its place, after a delay that
  grows from 100 ms to 10 s when it ends again soon. `Config.Logf` gets a fault with its stack.
- **Panics of your own code.** A panic of the `ResponseWriter`, the body or the context of a request
  goes on out of `ServeHTTP`, where `net/http` recovers it. With `wsgi`, so does the panic of a host
  function or a `Writer` that the application calls while it answers the request. With `asgi`,
  such a function runs in the event loop that all requests of the interpreter share: its panic ends
  the interpreter as a fault does. A panic while an interpreter starts, as that of an `fs.FS`, is
  an error of `New`. When `Config.Logf` panics, the text and the panic go to standard error.
- **Websockets** (`asgi` only) come over HTTP/1.1. `WebSocketMaxSize` limits a message (16 MiB by
  default; a larger one ends the websocket with code 1009), and `WebSocketPing` is the time after
  which a silent client gets a ping (20 seconds by default). There is no compression.
- **The end.** `App.Shutdown(ctx)` answers new requests with status 503, closes the websockets with
  code 1012, waits for the requests that run, runs `lifespan.shutdown`, and closes the
  interpreters. When its `ctx` ends first, it cancels the tasks of the requests, interrupts code
  that does not end then, and returns the error of `ctx`. Call it after `http.Server.Shutdown`,
  which finishes the requests but does not wait for websockets.
- **serve.** Importing `github.com/i2y/orochi/serve` for its effect adds the module `orochi.serve`
  to the interpreters of the program, for `orochi.serve.run("main:app")`. The `orochi` command has
  it, also as `orochi -m orochi.serve main:app`, unless it is built with the tag `orochi_noserve`.
  A Go program with a server of its own does not need it.
- **pydantic.** Importing `github.com/i2y/orochi/pydantic` for its effect adds `pydantic_core`
  2.50.5, translated to Go, to every interpreter that the program opens after that. Pydantic
  itself is Python code and comes from `Options.Path`. The `orochi` command has it, unless it is
  built with the tag `orochi_nopydantic`.
- **asyncpg.** Importing `github.com/i2y/orochi/asyncpg` for its effect adds asyncpg 0.32.0, the
  PostgreSQL driver for asyncio, to every interpreter that the program opens after that: its
  Python files as they are, and its compiled modules translated to Go. The `orochi` command has
  it, unless it is built with the tag `orochi_noasyncpg`.
- **greenlet.** Importing `github.com/i2y/orochi/greenlet` for its effect adds greenlet 3.5.6 in the
  same way (tag `orochi_nogreenlet`). A greenlet is a goroutine: a Go function that Python code calls
  in a greenlet other than the main one runs on another goroutine than the one that called `Run`,
  and so perhaps on another thread of the operating system. This matters only to functions that need
  `runtime.LockOSThread`.
- **cryptography.** Importing `github.com/i2y/orochi/cryptography` for its effect adds the hashes,
  HMAC, HKDF, AES-GCM and RSA of cryptography 46.0.3, over Go's crypto packages (tag
  `orochi_nocryptography`).
- **rpds.** Importing `github.com/i2y/orochi/rpds` for its effect adds rpds-py 2026.12.2, the
  persistent collections of jsonschema and referencing, written in Go (tag `orochi_norpds`).

### Standard library and start-up

- **The standard library.** A separate package, `github.com/i2y/orochi/stdlib`, embeds CPython's
  `Lib/` (the 599 pure-Python files, without the tests, idlelib, tkinter and turtledemo, and with
  ensurepip's pip wheel) with its license, deflated in a zip: `stdlib/lib.zip` is 4.9 MB for 13.3 MB of files. In
  release commits it also embeds orochi's compiled `.pyc` files, made by `go generate`, in a second
  zip, `stdlib/bytecode/lib-pyc.zip`, which stores their 13.1 MB uncompressed (see "The embedded
  standard library" and "Making a release"). The build tag `orochi_nobytecode` leaves that zip out.
  - Embedders who bring a library of their own, in `Path` or in another `fs.FS`, do not pay for
    it in binary size, and
    `cmd/orochi-stdlib` writes a package with only the modules that a program needs (see "A
    library of the modules a program needs").
  - The `orochi` command imports it, which makes the command a single binary; it does not need
    `PYTHONPATH`.
  - Of the data files of `Lib/`, only ensurepip's pip wheel is embedded, so that `orochi -m venv`
    installs pip. `venv/scripts/*` and `pydoc_data/_pydoc.css` are not: `venv` finds its scripts
    with `os.walk` over its own directory, which does not see the embedded library (as with
    CPython's zipped standard library), so the environments it makes have no activate scripts,
    and HTML `pydoc` cannot work from the embedded library alone.
- **Start-up.** The frozen modules are marshaled code generated at build time, as CPython's are,
  and a test fails when the generated code no longer matches the compiler (`go generate
  ./internal/frozen` regenerates it). This removes the per-start compilation: `-c pass` took 109.5 ms when the
  frozen modules were compiled from source at every start, and takes about 13 ms now
  (2026-12-17).

## Limitations

- Interpreters that Python code makes: `concurrent.interpreters` (PEP 734) and
  `concurrent.futures.InterpreterPoolExecutor` work, on the modules `_interpreters` and
  `_interpqueues` (and `_interpchannels`, which CPython's tests use). Each interpreter that
  `interpreters.create()` makes has its own GIL, as PEP 684's do, and shares the sandbox of the
  interpreter that makes it. The steps that the thread of a Run takes in them count against the
  Run's budget, and the Run's cancellation interrupts them. The host modules (`Options.Modules`)
  load only in the subinterpreters that share the main interpreter's GIL (the legacy config,
  `_interpreters.create('legacy')`), as CPython's single-phase modules do. An interpreter whose
  last `Interpreter` object the code drops ends when Go's collector finalizes that object, not at
  once as in CPython (see "Finalization" in DESIGN.md). As in CPython 3.15.3, `Interpreter.exec`
  does not report a `MemoryError` that the code leaves unhandled.
- No budget of stack depth and no memory budget for each interpreter, and Go code is neither
  interrupted by a cancellation nor counted by the step budget (see "Cancellation and budgets").
- No sandbox on Windows: `New` fails there when `Options.Sandbox` is set.
- No automatic binding of a Go struct (declare a `Class`), no generic `FuncOf`, and no asyncio event
  loop that a Go program can drive.

## Design choices

1. **Operations take an explicit thread** (`t.Attr(obj, "x")`), not methods on `Object` that take
   the GIL on each call as Ramune's do. Most Python operations run code, so the explicit thread
   makes the GIL, the cancellation scope and the goroutine rule visible, and lets a batch of
   operations share one GIL acquisition.
2. **The package is the module root**, `github.com/i2y/orochi`.
3. **The standard library is a separate opt-in package**, `github.com/i2y/orochi/stdlib`; the
   `orochi` command imports it and becomes a single binary.
4. **Cancellation is an interrupt that cannot be swallowed**: `KeyboardInterrupt`, raised where
   the thread next checks; `except` clauses, `finally` blocks and `__exit__` run within a grace
   period, and a handler that ends without raising raises it again.
5. **Interpreters are isolated by default**, as `python -I`: the host's environment, `PYTHON*`
   variables and paths only when the options give them.

## Behavior of the package

These details follow CPython or Go convention as shown:

1. **Host `Run` threads are embedding threads.** Python's `threading` module treats them as
   foreign ("dummy") threads, exactly as it treats non-Python threads in a CPython embedding.
   Consequently a `threading.Thread` created without an explicit `daemon` inherits `True` there;
   pass `daemon=False` when the thread is to keep the interpreter alive. Raw
   `_thread.start_new_thread` threads are non-daemon in the usual way.
2. **`RunFile` and `RunModule` restore process state.** They set `sys.argv` (and, for a file,
   put the script's absolute directory first in `sys.path`) for the duration of the run, as the `python`
   command does, then restore the embedding interpreter's previous values when the run returns. A file run also gives `__main__` the command's absolute `__file__` and `SourceFileLoader` while it runs; a module run uses `_run_module_as_main`, so it shares `__main__` as `python -m` does.
3. **`CallKw` orders keyword names.** Go maps have no call order, so keyword names are passed in
   sorted order. Order is observable only to functions that inspect `**kwargs` order.
4. **`Args.Unpack` is positional-only.** It cannot know the keyword names of a raw host function;
   keyword arguments make it fail, and the function reads them with `Args.Keyword`, or declares its
   parameters with `HostFunction.Signature`. Conversion
   failures use the same Python exception objects that the underlying conversions produce.
5. **Go conversion rules.** Nil pointers, interfaces, slices and maps convert to `None`;
   non-nil slices and arrays convert to lists, `[]byte` to bytes, maps to dicts and structs to
   dicts of exported fields. A `python:"name"` tag renames a struct field and `python:"-"` omits
   it. String-keyed maps are inserted in sorted-key order so conversion is deterministic.
   Conversion depth is limited (currently 100), so cyclic Go or Python values return a Go error
   instead of recursing forever.
6. **Strict scalar conversions.** `Thread.String` accepts only `str` and subclasses, and
   `Thread.Bytes` only `bytes` and subclasses. `Thread.Str` is the general Python `str(obj)`
   operation. `Thread.Float` follows `PyFloat_AsDouble`, not the more permissive `float(x)`
   constructor.
7. **`FuncOf` results and keywords.** Zero results become `None`, one result is returned as it
   is, and several non-error results become a tuple. A final `error` result is not exposed.
   Keywords are rejected unless `HostFunction.Signature` declares the parameters, because Go
   reflection has no parameter names.
8. **Exception details.** `Exception.Type` is the type's `__qualname__` without its module.
   The formatted text matches the command: ordinary exceptions include their traceback and
   chained causes; `SystemExit` has empty text for integer or `None` codes and `str(code)` plus
   a newline otherwise.
9. **On macOS, `sys.executable` is the Go program.** `subprocess.run([sys.executable, ...])` starts
   the Go program again, not a Python interpreter. `multiprocessing` starts its processes with
   `sys.executable` too, so the Go program would run the same Python code again and again:
   `multiprocessing` raises `RuntimeError` instead. To use it, give it the path of an interpreter,
   such as the `orochi` command, with `multiprocessing.set_executable`. On Linux, as in a C program
   that embeds CPython, `sys.executable` is the `python3` that `PATH` finds, or empty.
10. **Interpreters are independent.** Interpreters made with `New` may be open at once and run in
   parallel, each with its own GIL, modules and host modules. An `Object` belongs to the
   interpreter that made it. "Process-wide state" says what they share. Direct use of
   `internal/vm` is internal and is not part of the API.
11. **A fault ends the interpreter, not the program.** After a mistake in orochi's own code, or the
    use of a mapped file (`mmap`) that has been cut short, the `Run` returns an error that wraps
    `ErrInterpreterEnded`, and the interpreter runs no more code. The `orochi` command ends with
    Go's report of the fault and the status 2, and `python` with a signal. "Faults" has the details.

## Process-wide state

Each interpreter has its own modules, `sys`, builtins, threads, GIL, interned strings, type
attribute cache, signal handlers and pending calls. Each has its own dicts of the built-in
types too, as in CPython: an attribute set on an object of `str.__dict__` in one interpreter is
not seen by another. The following are the process's: what one interpreter does to them, it
does for all.

- **The operating system's state of the process.** `os.chdir`, `os.umask` and
  `resource.setrlimit` change the process (a sandboxed interpreter cannot call them; see
  "Sandbox"). So do `os.putenv` and `os.unsetenv` (which
  assignments to `os.environ` call) to its environment, though each interpreter's `os.environ`
  is a copy of its own, made when it starts. The working directory is one per process: an
  interpreter that changes it changes what relative paths mean in the others. File descriptors are the process's, standard input,
  output and error included. The soft `RLIMIT_NOFILE` of a Go program is the one Go's runtime
  raised it to at start-up, which `resource.getrlimit` reports; the children that `subprocess`
  and `os.system` start, and the program that `os.execv` runs, get the limit the process
  started with, as the children of Go's `os/exec` do, until the limit is set (by
  `resource.setrlimit` or by Go code). The `orochi` command gives itself the limit it started
  with, as `python3` keeps it.
- **The actions of signals.** The action of a signal (a handler, `SIG_IGN` or `SIG_DFL`) is the
  process's, as `sigaction` makes it in C: when interpreters set different actions for one
  signal, the last one set holds. A signal that comes from outside the process reaches every
  interpreter, and each runs its own Python handler for it. `signal.raise_signal` and
  `signal.pthread_kill` send a signal to the interpreter that calls them only.
- **Interval timers.** `signal.alarm` and `signal.setitimer` set the timers of the process, so an
  interpreter that sets one replaces what another one has set. A timer is turned off when the
  interpreter that set it last is closed.
- **faulthandler's signal handlers.** faulthandler's state is the interpreter's, but the actions
  that `faulthandler.enable` and `faulthandler.register` set for signals are the process's, as
  above.
- **The Go heap.** The objects of every interpreter are in one heap. `gc.collect()` in any
  interpreter runs a collection of the whole heap (`runtime.GC`), and `GOGC` and `GOMEMLIMIT`
  are one setting for all interpreters. So is the limit of `SetMemoryLimit`: the objects of every
  interpreter count against it. `Close` runs a collection too, once or twice, when the code
  leaves something behind whose end a program can see: an object with a `__del__` method, a weak
  reference with a callback, a generator suspended in a `try` or a `with`, an event loop of
  asyncio that is not closed, or a file with text to write. In a process with a large heap,
  `Close` is faster after code that leaves nothing of this kind.
- **The hash secret.** `PYTHONHASHSEED` is read from the process's environment once, when the
  first interpreter starts, and every interpreter hashes `str` and `bytes` with that secret.
- **The CA certificates.** `SSLContext.set_default_verify_paths()`, which
  `ssl.create_default_context()` calls, takes `SSL_CERT_FILE` and `SSL_CERT_DIR` from the
  process's environment, as Go's `crypto/x509` does, not from `Env` or `os.environ`.
- **The built-in types and the static strings.** They are made once per process and do not
  change once the first interpreter has started (each interpreter has its own dicts of the
  types, as said above). Their type version tags are the same in every interpreter.

## The embedded standard library

1. **The embedded library's virtual installation prefix is the build prefix.** When the embedded
   library supplies the landmarks that getpath.py looks for, it does so at the compiled-in
   `PREFIX` and `EXEC_PREFIX` (`/usr/local` in a normal build, settable with `-ldflags -X`), so
   `sys.path`, `sys._stdlib_dir` and sysconfig use `<prefix>/lib/python3.15` exactly as an
   installed CPython's do. On Windows, whose build has no such prefix, the executable's directory
   is the prefix, as it is for an installed `python.exe`. A real standard library found through
   `PYTHONHOME` or next to the executable is found before this fallback and keeps precedence in
   the `orochi` command; `Options.Stdlib` is explicit and uses the embedded library even when a
   real one exists at the same virtual path.
2. **The library is embedded as zips.** `stdlib/lib/` is the readable copy of CPython's `Lib/` and
   the input of the generators; it is not embedded. `go generate ./stdlib`
   (`tools/gen-stdlib-code`) writes `stdlib/lib.zip`, the sources and LICENSE, and
   `stdlib/bytecode/lib-pyc.zip`, their pyc files. `stdlib.FS` serves the pyc zip's files over the
   source zip's, with the directories of both merged, so it is rooted as Lib is and has the pyc
   files in `__pycache__` directories. The zips have an entry for every directory, the entries in
   a fixed order and fixed modification times, so that the same files make the same zip with the
   same Go version; `TestSources` compares lib.zip's names and decompressed files with lib/'s, not
   the zip's bytes, since compress/flate's output may change between Go versions. The sources are
   deflated at the best compression, except those of the modules that `orochi -c pass` imports
   (the encodings package, encodings.aliases, encodings.utf_8 and linecache), which are stored
   uncompressed so that start-up copies them instead of inflating them. The pyc files are all
   stored uncompressed: deflated, they took 6.9 MB less, but Go's compress/flate inflates them at
   about 240 MB/s, which made `import asyncio` about a third slower with an empty cache. The
   command's importer reads each pyc once, checks its header and unmarshals the rest, as
   CPython's `SourceLoader.get_code` does. The `orochi` command is 45.7 MB instead of 52.6 MB
   (darwin/arm64, built with the bytecode). `orochi -I -S -c pass` takes 18.4 ms instead of
   17.9 ms, and `orochi -c pass` 19.9 ms instead of 19.3 ms, which includes the 0.2 ms that
   package stdlib's initialization takes to read the zips' directories; `import asyncio` takes
   56.6 ms instead of 55.7 ms, and `import email.message, json, http.client` 36.4 ms instead of
   35.5 ms, with an empty cache (medians of 100 alternating runs, 2026-12-16).
3. **`stdlib.FS` carries bytecode for optimization level zero only in release commits.**
   `go generate ./stdlib` compiles every copied `.py` file to an unchecked hash-based PEP 552 pyc
   named as orochi's cache tag names it, such as `json/__pycache__/__init__.orochi-315.pyc`.
   The embedded source is immutable and travels with its pyc, so the unchecked form lets the
   importer avoid reading the source at all; `--check-hash-based-pycs=always` still validates it.
   A file system of yours that lays another version of a module over `stdlib.FS` has to hide that
   module's pyc file too.
   External cache entries are checked. The pyc files are 13.1 MB and change whenever the
   compiler's output does, so git ignores `stdlib/bytecode/lib-pyc.zip` and only a release
   commit holds it (see "Making a release"); other commits have a README in its
   place, which `//go:embed all:bytecode` needs. The importer does not need the bytecode:
   without a matching pyc it compiles the embedded source, and writes the result to the external
   cache when the embedder gives one. `-O` and `-OO`, and embedders whose `fs.FS` does not carry
   matching pyc files, take that path too. `TestGeneratedPycs` in `stdlib/stdlib_test.go` checks
   the pyc files when they exist, and skips with a message when they do not. The pyc files of
   `stdlib.FS` are part of the executable, as the frozen modules are, so the importer reads them
   without the marshal verifier, which halves the time of an import; the test checks that the
   verifier accepts every one of them. The pyc files of any other `fs.FS` that you give as
   `Options.Stdlib` are verified, also when it lays files of yours over `stdlib.FS`.
4. **The external cache is opt-in for embedders.** `Options.StdlibCacheDir` names it; the zero
   value disables it. The `orochi` command uses `os.UserCacheDir()/orochi`. Cache entries are
   checked-hash pyc files under `<cache>/<lowercase hex of the little-endian pyc magic>/opt-N/`,
   then the module's relative path. `-B` and `PYTHONDONTWRITEBYTECODE` suppress writes, as in
   CPython, but do not suppress reading valid embedded or cached bytecode.
5. **`Path` keeps precedence over `Options.Stdlib`.** In the public API the embedded library's
   virtual root is appended after the entries of `Options.Path` when it is not already there.
   In the command it is already in the calculated `sys.path` after `PYTHONPATH` entries.

## A library of the modules a program needs: cmd/orochi-stdlib

`Options.Stdlib` takes any `fs.FS`, and package stdlib is linked only into programs that import
it. `cmd/orochi-stdlib` writes a Go package that embeds only the modules of the standard library
that a program needs:

    go run github.com/i2y/orochi/cmd/orochi-stdlib -o pystdlib main.py

writes three files to `pystdlib/` (the flags come before the files and directories):

- `stdlib.zip`: the chosen modules' sources and CPython's LICENSE and, unless `-pyc=false`, their
  pyc files, with the names and in the form of `stdlib.FS`'s. They are copied from `stdlib.FS`
  when it has them, as a release has, and compiled as `tools/gen-stdlib-code` compiles them
  otherwise. The files of the start-up modules are stored uncompressed, as in `stdlib/lib.zip`.
- `stdlib.go`: package `pystdlib` (`-pkg` names another), whose `FS` is an `archive/zip` reader
  over the embedded `stdlib.zip`. Its comment gives the command line, the orochi version and the
  pyc magic number. An orochi whose pyc files have another magic number compiles the sources
  instead of reading the pyc files, so a package made for an earlier orochi still works, without
  the bytecode's speed until the command is run again.
- `modules.txt`: each chosen module, the sizes of its source and pyc files, and why it was chosen.

The embedder passes `pystdlib.FS` as `Options.Stdlib`. Importing a module that is not in it raises
`ModuleNotFoundError`. The chosen modules are the union of these:

1. **Start-up**: the modules that an interpreter imports from the library's files before it runs
   any code, with the site module when `-site` is given, as `Options.Site` does. The command reads
   them from `sys.modules` of an interpreter made with the whole library: the encodings package,
   encodings.aliases and encodings.utf_8, with site or without. The modules frozen into orochi
   (codecs, io, os, site and others) and the built-in modules come from no file.
2. **Static**: the imports of the files given, of the `.py` files under the directories given
   (outside hidden directories), and of every chosen module, transitively. Python's `ast` module
   finds them, in an orochi interpreter that the command makes:
   - import and from-import statements anywhere in a file, in functions, try/except and
     if-blocks too;
   - relative imports, resolved against the module's package (those of the program's files are
     the program's own);
   - `from pkg import name` adds `pkg.name` when that is a submodule;
   - calls of `importlib.import_module` and `__import__` whose first argument is a string
     constant;
   - but not in the body of an `if __name__ == "__main__":` block (or `"__main__" == __name__`)
     of a module that is imported, which never runs on import: heapq's imports doctest, which
     would bring pdb, unittest, asyncio and pydoc. The `else` branch of such a block is followed,
     and so are the blocks of the program's files and of the module that `-m` runs, which run as
     `__main__`.

   The packages of every chosen module are chosen. Names that are not modules of the standard
   library are not followed: built-in modules, the program's own modules and third-party ones.
3. **`-m mod`**: `mod`, and `mod.__main__` for a package, as `python -m mod` runs them.
4. **`-include list`**: comma-separated modules; `pkg.*` is a package with all its submodules.
5. **`-run 'file.py args'`**: the modules of the library that the program imported (`sys.modules`
   when its interpreter exits, after its atexit functions), run under orochi with the whole
   library. The value is split into words as a POSIX shell splits them, with its quotes and
   backslashes but none of its expansions, and as `stdlib.go`'s comment quotes the command line:
   `-run "'my app.py' -v"` runs `my app.py` with the argument `-v`. A program that raises
   `SystemExit` is recorded too; when its code is not 0 or None, the command warns that the
   program may have stopped before it imported all the modules it needs.

`-exclude list` leaves out the modules of the list with their submodules, and the imports that
only they make. Excluding a start-up module is an error. `-m`, `-include`, `-exclude` and `-run`
can be given more than once.

The analysis cannot see these imports:

- Names computed at run time: `importlib.import_module(name)`, `__import__` of a variable, the
  imports of code given to `exec` as a string, and those of pickles, which name the modules of
  their classes.
- Codecs, which are looked up by name: `"é".encode("latin-1")` imports `encodings.latin_1`, and
  `open(path, encoding="cp1252")` imports `encodings.cp1252`. UTF-8 is the only codec among the
  start-up modules, so a program that uses another encoding needs it with `-include`:
  `-include encodings.latin_1`, or `-include 'encodings.*'` for all of them (120 modules, 1.1 MB
  with bytecode).
- A `-run` sees the imports of the paths that the program took in that run only.

It also chooses more than a program uses. Following the imports inside functions, which run only
when the function is called, reaches much of the library from a few modules: `codecs.open` imports
warnings, whose `_py_warnings` imports inspect, traceback and tracemalloc in functions, and these
reach re, typing, subprocess, pathlib, email and urllib.request. For a program that imports nothing,
or only json, which is reached anyway, the command chooses 169 of the 599 modules: `stdlib.zip` is
6.6 MB with bytecode and 1.2 MB without, against 18.0 MB for `stdlib.FS`'s two zips in a release,
and a Go program that makes an interpreter is 40.2 MB instead of 51.7 MB with `stdlib.FS`
(darwin/arm64, `CGO_ENABLED=0 go build -trimpath -ldflags '-s -w'`; see [The standard
library](guide/stdlib.md#how-much-it-adds-to-your-binary) for more sizes). The command takes 1.4
seconds for it, and 2.4 seconds when it is built without the library's bytecode, which it then
compiles. `-exclude` trims further, at the cost of a `ModuleNotFoundError` in the paths that need
what it leaves out; `modules.txt` says what imports each module.

## Making a release

Embedders get the standard library, with or without bytecode, from the module's source: `go get`
does not run `go generate`. Development commits therefore hold the 599 sources and CPython's
license, in `stdlib/lib` and `stdlib/lib.zip`, but not the bytecode, `stdlib/bytecode/lib-pyc.zip`,
which git ignores. Imports from such a checkout compile from the embedded sources (about 8 times
slower for `import asyncio` than with the bytecode: 439 ms against 54 ms with an empty cache,
2026-12-16), and use the external cache when the embedder gives `StdlibCacheDir` (the `orochi`
command does).

The generated bytecode is committed only when a release tag is made:

1. Start from a clean `main`, with `third_party/cpython-src` fetched (`tools/fetch-cpython.sh`).
   The docs must already name the new release, as their other numbers do. That covers the
   examples of the prompt and of `sys.version`, which
   `git grep -n '(orochi v[0-9]' -- docs version.go` lists. It also covers the example versions
   in the doc comment of `Version` in `version.go` and in this page's description of it.
2. `go generate ./internal/frozen ./stdlib` regenerates the marshaled frozen modules, the
   bootstrap of the embedded importer, `stdlib/lib.zip` and `stdlib/bytecode/lib-pyc.zip` (the
   599 pyc files). The first three are always committed; `go test ./internal/vm ./stdlib` fails
   if they are stale.
3. `go test ./stdlib` must pass without skipping: that is the check of the pyc files against the
   compiler and the marshal verifier, which the `orochi` command does not run on them. Run the
   other tests as for any commit.
4. `git add -f stdlib/bytecode` adds the ignored `lib-pyc.zip`. Commit it and tag that commit.
   To keep `main` free of it, make the release commit on a branch (`git switch -c
   release/vX.Y.Z`) and tag it there; the tag is what `go get` resolves.
5. Push the tag alone (`git push origin vX.Y.Z`). It keeps the release commit on GitHub, and the
   Go proxy, `go install` and the GitHub release need nothing else, so the branch stays local.
6. Make the GitHub release with the Release workflow (`.github/workflows/release.yml`):
   `gh workflow run release.yml -f tag=vX.Y.Z -F notes=@notes.md`, with `-f latest=false`
   for a release of an older line.

Anyone who changes the compiler's output or `PYC_MAGIC_NUMBER` (`internal/vm/import.go`)
regenerates `frozen_code.go` and `embedded_stdlib_code.go` with `go generate ./internal/frozen`
in the same commit. Until then the frozen modules compile from their sources at every start
(the embedded code carries a fingerprint of the bytecode format, and is not used when it
differs), and `TestFrozenCodeGenerated` and `TestEmbeddedStdlibBootstrapGenerated` fail.
