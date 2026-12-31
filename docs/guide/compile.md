# Compile a program

`orochi-compile` translates the functions of a Python program to Go ahead of time and builds one executable of the program. The compiled functions give the interpreter's results, exceptions and tracebacks. What does not compile runs in the interpreter, in the same program, so every program can be built, and none has to be changed for it.

Compiled code is fastest where a program computes. On [44 small programs](../benchmarks.md#compiled-programs) without annotations it runs five times as fast as CPython 3.15 on average: up to 64 times for loops of arithmetic, and about 2 to 12 times for programs that work with objects, lists, dicts and strings. A program that mostly calls the standard library, or waits, gains little. [`orochi.bundle`](bundle.md) makes one executable of such a program in a quarter of a second, without Go: [which of the two](bundle.md#orochibundle-or-orochi-compile).

## Build an executable

This program lets 100 balls bounce. It has no annotations:

```python title="balls.py"
class Ball:
    def __init__(self, height):
        self.height = height
        self.speed = 0.0

    def step(self, dt):
        self.speed -= 9.81 * dt
        self.height += self.speed * dt
        if self.height < 0:
            self.height = -self.height
            self.speed *= -0.999


def simulate(balls, steps, dt):
    for _ in range(steps):
        for ball in balls:
            ball.step(dt)


balls = [Ball(1 + i / 10) for i in range(100)]
simulate(balls, steps=300_000, dt=0.001)
for ball in balls[::25]:
    print(f"{ball.height:.3f} m")
```

```console
$ go install github.com/i2y/orochi/cmd/orochi-compile@latest
$ orochi-compile -o balls balls.py
$ ./balls
0.203 m
1.463 m
3.847 m
6.118 m
```

The executable takes 0.2 s on an Apple M4 Max. The same program takes 1.1 s with `orochi balls.py`, and 1.3 s with CPython 3.15.

`orochi-compile -version` prints its version, which is the version of orochi that `-o` builds the executable with.

Building needs the `go` command on `PATH`: `orochi-compile` writes a Go module with the generated code and runs `go build` on it. The executable needs nothing at run time. It holds orochi, the standard library and every `.py` file under the script's directory (the program's root), so it is large: 67 MB for this program on darwin/arm64, or 52 MB without the symbol table (`GOFLAGS=-ldflags=-s orochi-compile -o balls balls.py`).

It runs the script as `orochi app.py` would. Its command line is `sys.argv`, and it does not read options from it. The exit status, the signals and the tracebacks are the interpreter's. The program's files appear as the files of a zipapp do in CPython (`python app.pyz`): the root is a read-only directory at the executable's path, which is `sys.path[0]`, so the module `pkg.mod` is `<executable>/pkg/mod.py`.

## Another system

`GOOS` and `GOARCH` choose the system that the executable is for, macOS or Linux, as for any Go program. Nothing else has to be installed:

```
GOOS=linux GOARCH=amd64 orochi-compile -o app app.py
```

The packages that `-path` puts in are those of the environment on your computer. A package that only the other system needs, such as one with the marker `sys_platform == "linux"`, is not among them unless you add it.

## Packages and data files

`-path` puts installed packages into the executable, and `-data` the program's own files that are not Python, such as templates:

```
orochi -m venv .venv
.venv/bin/pip install jinja2
orochi-compile -o server -path .venv/lib/python3.15/site-packages -data templates -data 'static/*.css' main.py
```

The program finds them where it finds them without the executable: `import jinja2` works, and so does `open(Path(__file__).parent / "templates" / "index.html")`. The files can be read, not written. Another process, or `sqlite3`, cannot open them, because they exist only inside the executable; [`importlib.resources.as_file`](https://docs.python.org/3/library/importlib.resources.html#importlib.resources.as_file) gives such code a real file.

All packages of the folder go in, whether the program imports them or not. Extension modules (`.so`) are left out, since orochi cannot load them, and `orochi-compile` names them. Those [written in Go](extensions.md) go in with `-with`. The exceptions are the [compiled packages that orochi has built in](packages.md#compiled-packages-that-work), such as `pydantic_core` and asyncpg.

The packages run in the interpreter; only the program's own functions are compiled.

## A program with its permissions

The [sandbox flags of the `orochi` command](command.md#run-a-program-in-a-sandbox) become a part of the executable:

```
orochi-compile -o server -path .venv/lib/python3.15/site-packages -data templates \
    -allow-net 127.0.0.1:8000 -allow-net db:5432 -allow-env DATABASE_URL main.py
```

`./server` then always runs in the sandbox, and its command line cannot change that. It can read its own files, those inside the executable, without a flag. Whoever runs it needs to trust neither its packages nor a wrapper around it with the right options.

| Flag | Allows |
|---|---|
| `-sandbox` | Nothing more than its own files |
| `-allow-read PATH`, `-allow-write PATH` | Reading, or reading and writing, the file or the directory tree `PATH` |
| `-allow-net HOST[:PORT]` | Connecting to the host, or serving at the address |
| `-allow-env NAME` | Seeing the environment variable `NAME`, or with `NAME*` all that start so |
| `-allow-exec` | Starting other programs, and itself, as `multiprocessing` does. On Linux that needs `-allow-write /tmp` too, for the files of its locks |

- **Paths belong to the computer that runs the program.** A relative path starts at the directory in which the program is started, and `'~/.config/app'`, in quotes, at the home directory of the user. The path must exist when the program starts, or it ends with an error.
- **`-sandbox-log`** makes the program write each refusal to standard error. It is easier to find the permissions with `orochi --sandbox-log --allow-... main.py` first, and to compile the program then.
- **The operating system confines the process too**, on macOS and Linux. Where it cannot, the program ends with an error. `-confine none` builds one that relies on orochi's own checks alone.
- **The permissions protect the user from the program, not the program from its user.** Whoever starts the executable controls its process.

## What compiles

Functions, methods and the loops of a module compile, with or without annotations, as far as the types of their values are known:

- **Numbers**: all operators of `int`, `float` and `bool`, `abs`, `divmod`, `round`, `pow`, `min`, `max`, `sum`, conversions such as `int(s)` and `float(n)`, and 33 functions of `math`, such as `sqrt`, `sin`, `exp` and `floor`.
- **Strings**: all operators, indexing and slices, f-strings, `%`, `format`, `ord`, `chr`, and all methods except `format_map` and `maketrans`. Of `bytes` and `bytearray`, the operators and the methods that search, split, strip, replace, join and decode.
- **Containers**: lists, tuples, dicts and sets with items of any type: displays, comprehensions, items, slices, unpacking without a star, `in`, `+`, `*`, comparisons of lists and of tuples, the methods, `len`, `sorted`, `any` and `all`, and loops over them, also with `enumerate`, `zip`, `reversed`, `keys()`, `values()` and `items()`. Not yet: `popitem`, comparisons of dicts and of sets, and the operators and methods that combine two sets.
- **Deques**, where the program has `from collections import deque`: making one, indexing, `len`, loops, comparisons, and all methods except `count`, `index`, `insert` and `remove`.
- **Classes of the program**: making instances, attributes, methods, properties made with `@property`, the arithmetic and comparison operators that a class defines, `super()` and `isinstance`. Classes derived from `abc.ABC` count too. Of data classes, those whose fields have at most a default value.
- **Functions**: calls across the program's modules, defaults and keyword arguments, recursion, nested functions, lambdas, and closures that read and change the variables around them.
- **Generator expressions** that `sum`, `any`, `all`, `min`, `max`, `sorted`, `str.join` or a container such as `list` takes. They run as loops, without a generator.
- **Control flow**: `if`, `while`, `for`, `break`, `continue`, `raise`, `assert`, and `try` with `except`, `else` and `finally`.

An operation that is not in this list, such as an `import`, an assignment to a property or a call of a function of the standard library, runs in the interpreter, in the middle of the compiled function. Where such operations are most of a function or a loop, the whole function or loop runs in the interpreter, because that is faster.

These always run in the interpreter: functions with `yield`, other generator expressions, `async` functions, class bodies, code that `exec` or `eval` makes, and the packages that `-path` adds.

## Types without annotations

Compiled code is fast where the types of its values are known. `orochi-compile` finds them in this order:

1. **Annotations** of parameters, of class attributes and of dataclass fields.
2. **The program itself**: constants, the results of operations, and what all calls in the program pass to a parameter.
3. **A recorded run**, for what the source does not show:

```
orochi-compile -record types.json app.py args...
orochi-compile -types types.json -o app app.py
```

`-record` runs the program in the interpreter with the arguments that follow the script, and writes the types that its functions met. Run it on typical input. The file is JSON, equal for equal runs, and small enough to be kept with the program. An entry of a function that has changed since is not used.

Python does not enforce annotations, and a recorded run is one run of many, so the compiled code tests each type where a value comes in. A wrong type costs speed, never a result: that call runs in the interpreter.

Give a number one type everywhere. A `Vector(0, 1, 0)` in a program whose other vectors hold floats makes the coordinates ints in some places and floats in others, and the compiled code has to look at each value. With `Vector(0.0, 1.0, 0.0)`, it computes with floats.

## The report

`-report` prints what becomes of each function and each loop, and builds nothing. For the program above:

```console
$ orochi-compile -report balls.py
balls.py: 3 functions, 3 accepted
balls.py:2: Ball.__init__: accepted, frameless (self: __main__:Ball, height: float) -> None; stops: attribute for the interpreter 2; small: only compiled code calls it
balls.py:6: Ball.step: accepted, frameless (self: __main__:Ball, dt: float) -> None; stops: NaN 3, attribute for the interpreter 10, attribute of another type 6
balls.py:14: simulate: accepted, frameless (balls: list[__main__:Ball], steps: int, dt: float) -> None; reads range; stops: range beyond the int64 iterator 1, method for the interpreter 1, recursion limit or pending work at a call 1, callee stopped 1, pending work at a back edge 2
balls.py:15: simulate: loop compiled: 9 instructions typed, 0 generic
balls.py:16: simulate: loop compiled: 5 instructions typed, 0 generic
balls.py:20: <module>: loop compiled: 10 instructions typed, 0 generic
balls.py:22: <module>: loop compiled: 10 instructions typed, 2 generic
```

- **The types** in parentheses are those that the compiler found. `object` means that it found none. An annotation or a recorded run can give it one.
- **`frameless`** functions run without a frame of the interpreter, so their calls are the fastest.
- **`stops`** counts the tests in the code that can hand over to the interpreter ([below](#the-interpreters-results-always)). They are places, not events: most of them never fail in a run.
- **`small`** functions do so little that entering their compiled code from the interpreter would take longer than interpreting them. Compiled code calls the compiled form, and the interpreter runs the function itself.
- **Of a loop**, `typed` instructions work on known types. `generic` ones look at each value first.

Two more kinds of lines name what stands in the way:

```text
app.py:4: load: accepted (path: str) -> list[int]; reads json range; stops: ...; interpreted: 2, [global] line 6: the global json is a variable of the module, not an accepted function
app.py:14: squares: rejected [generator] line 14: a generator (yield in the body)
```

`load` compiles, but two of its operations run in the interpreter: `json.loads(...)` in line 6, a function of the standard library. `squares` runs in the interpreter as a whole.

At its end, the report names the imports that it did not follow, such as those of the standard library, and the modules of the program that raise an exception when they are imported, such as one with a syntax error.

## The interpreter's results, always

Compiled code computes what the interpreter computes. When it meets a case that it does not handle, it hands over to the interpreter, which goes on from the same instruction. Such a stop costs speed, never the result. The report lists each function's stops by kind. These are the common ones:

- An int result outside 64 bits. Python's ints have no limit, so the interpreter computes it. Hashes, random numbers and checksums, which a mask or a remainder keeps small, stay in compiled code.
- An operation that raises, such as a division by zero or a key that is not in the dict, and a path of the function that ends in `raise`. The interpreter raises the exception, with the same traceback, and runs the handler. So a loop that raises and catches an exception in each turn gains little.
- A value of another type than the compiler expects.
- A global, a method or a class that changed since the code was compiled. If the program assigns another function to a name, the calls of the new one run in the interpreter.
- An object whose class defines `__eq__`, `__getattr__` or another special method in the way of the operation.
- A signal handler, `sys.settrace`, `sys.monitoring` or another thread that wants to run. The interpreter does this work where it always does it, with the frame and the line that belong to it.

Python's rules hold in compiled code: `//` and `%` round toward negative infinity, floats keep NaN, the infinities and the sign of zero, dicts keep their order, and a recursive function raises `RecursionError` at the depth at which the interpreter raises it. Only a property that calls itself can go deeper than in the interpreter, when `sys.setrecursionlimit` allows many thousands of levels.

A function or a loop whose compiled form turns out slower than the interpreter, for example because it stops at nearly every call, is taken out of use after some time and runs in the interpreter from then on.

## Speed

These are some of the [44 programs](../benchmarks.md#compiled-programs) that measure compiled code, on an Apple M4 Max, in milliseconds. None has annotations.

| Program | orochi, interpreted | orochi, compiled | CPython 3.15.3 |
|---|---:|---:|---:|
| sums of ints in a loop | 50.4 | 1.6 | 102.5 |
| recursive Fibonacci numbers | 21.8 | 1.7 | 25.5 |
| matrix multiplication with lists of lists | 49.5 | 7.4 | 79.7 |
| planets as objects of a class | 40.4 | 5.2 | 62.6 |
| a binary heap, heapsort, shortest paths | 41.5 | 15.3 | 71.0 |
| a ray tracer: classes, inheritance, floats | 49.6 | 9.8 | 60.0 |
| a tokenizer, character by character | 54.2 | 22.8 | 56.0 |
| word and letter counts of a text | 54.2 | 35.0 | 63.2 |
| insertions and searches in a red-black tree | 37.8 | 13.8 | 47.4 |
| queues with `collections.deque` | 42.4 | 13.0 | 46.3 |
| records as data classes, mostly sorted | 37.5 | 29.4 | 48.9 |

Compiled code does not make the interpreter's own work faster: a sort with a key function, a method of `str` or `dict` on a large object, or a call into the standard library takes the time that it takes in the interpreter. To see where a program spends its time, run it with `orochi -m profiling.tracing app.py`.

## In a Go program

A Go program that embeds orochi uses compiled functions through a package. `-out` writes one:

```
orochi-compile -out kernels app.py
```

```go
import _ "example.com/app/kernels"
```

The package registers the compiled functions with orochi when it is imported. An interpreter of the program then runs a function's compiled code when it loads the function's file from any directory. A function binds by the path of its file in the program (`pkg/mod.py`), by its name and by a hash of its code, so only the code it was compiled from uses it. Build the package with the version of orochi that `orochi-compile` came from, which its `doc.go` names. The runtime of compiled code has no compatibility promise between versions.

While a `Run` has a step budget (`Options.MaxSteps`), the interpreter runs the compiled functions too, because it counts the steps. Such a `Run` stops at the same step with and without the package, and it does not get the speed of compiled code.

## Counting what ran

`-counters` makes the compiled code count, for each function, how often it ran, stopped and unwound after a callee's exception. The executable writes the counts when it exits, to the file that `OROCHI_COMPILE_COUNTS` names:

```
orochi-compile -counters -o app app.py
OROCHI_COMPILE_COUNTS=counts.txt ./app
cat counts.txt
```

Each line has a function's module and qualified name, then the three counts. A compiled loop has a line of its own, with `loop` and a number after the name. A second line for the same loop, with `wide` after the number, is for its code for larger ints. A function whose stops are close to its runs spends its time in the interpreter. With `-counters`, the package of `-out` has a function `WriteCounts` for the same.

## Limits

- **`sys.executable` is the program, not a Python interpreter.** A program that starts it runs itself again:
    - `subprocess.run([sys.executable, __file__, "--worker"])` runs the program again with the argument `--worker`, as with `orochi app.py`.
    - `[sys.executable, "-c", code]` and `[sys.executable, "-m", module]` do not run Python code. The new process ends with a message and exit status 1.
    - A program that starts itself again and again, with the same arguments and environment, is stopped with a message (on macOS and Linux).
- **`multiprocessing` needs the `spawn` start method.** `spawn` is the default on macOS, also for `ProcessPoolExecutor`. As in CPython, the program needs `if __name__ == "__main__":` around what only the first process does. `fork` and `forkserver`, the default on Linux, need `os.fork`, which orochi does not have: call `multiprocessing.set_start_method("spawn")`.
- **Every `.py` file under the root goes in.** Build from the program's own directory, not from a directory such as your home directory.
- **Imports are followed in the source.** `orochi-compile` finds the program's modules by the import statements of the script and of each module it finds, without running any of the program's code. A module whose name is computed (`importlib.import_module(name)`) runs in the interpreter. A module with a syntax error does not stop the build: `orochi-compile` names it, and the program raises the `SyntaxError` when it imports the module.
- **Very large programs take long to build, and much memory.** On an Apple M4 Max, a program with 98 modules of its own took about 30 seconds. With 260 modules and more, Go's compiler needed more than 6 GB of memory. What `orochi-compile` does before it starts Go's compiler takes less: 30 seconds and 1.4 GB for a program with 658 modules. Packages of `-path` are not compiled and do not count.
- **The executable pins its orochi version.** An `orochi-compile` installed with `go install ...@version` builds with that version. One built from a checkout of orochi needs `-orochi <dir>`, the checkout's directory.
