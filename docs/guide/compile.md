# Compiled functions

`orochi-compile` translates the numeric functions of a Python program to Go ahead of time, and builds one binary of the program. The compiled functions give the interpreter's results, exceptions and tracebacks. The rest of the program runs in the interpreter as before. A function compiles when its parameters are annotated `int`, `float` or `bool`, or lists and tuples of them, and its body does arithmetic, comparisons, loops, reads and stores of items, and calls of other such functions or of `math`.

On loops of float and int arithmetic, compiled functions run 11 to 24 times as fast as in the interpreter, and 18 to 44 times as fast as in CPython 3.14. Code that is mostly calls gains less ([Speed](#speed)).

## Build a binary

```python
# mandelbrot.py
def mandel_point(cr: float, ci: float, limit: int) -> int:
    zr = 0.0
    zi = 0.0
    for k in range(limit):
        tr = zr * zr - zi * zi + cr
        zi = 2.0 * zr * zi + ci
        zr = tr
        if zr * zr + zi * zi > 4.0:
            return k
    return limit


def mandelbrot(w: int, h: int, limit: int) -> int:
    total = 0
    for y in range(h):
        for x in range(w):
            total += mandel_point(2.0 * x / w - 1.5, 2.0 * y / h - 1.0, limit)
    return total


print(mandelbrot(200, 200, 100))
```

```
go install github.com/i2y/orochi/cmd/orochi-compile@latest
orochi-compile -o mandelbrot mandelbrot.py
./mandelbrot
```

`orochi-compile -version` prints its version, which is the version of orochi that `-o` builds the binary with.

Building needs the `go` command on `PATH`: `orochi-compile` writes a Go module with the generated code and runs `go build` on it. The binary needs nothing at run time. It holds orochi, the standard library and every `.py` file under the script's directory (the program's root), so it is about as large as the [orochi command](command.md).

The binary runs the script as `orochi mandelbrot.py` would. Its command line is `sys.argv`, and it does not read options from it. The exit status, the signals and the tracebacks are the interpreter's. The program's files appear as the files of a zipapp do in CPython (`python app.pyz`): the root is a read-only directory at the binary's path, which is `sys.path[0]`, so the module `pkg.mod` is `<binary>/pkg/mod.py`. The root's other files, such as data files, are not in the binary, so a program that opens files next to `__file__` cannot read them.

## Which functions compile

A function compiles when everything in it is proven to behave as in the interpreter:

- It is a function at the top level of a module of the program, not nested, not a method, and without decorators.
- Its parameters are positional and annotated `int`, `float` or `bool`, or `list[T]` or `tuple[T, ...]` of one of them, without defaults, `*args` or `**kwargs`. The annotations choose the types that the code is compiled for. Python does not enforce them, so each call checks the arguments' real types; a call with other types, or with an instance of a subclass of `list` or `tuple`, runs in the interpreter. The code checks each item of a list or a tuple where it reads it.
- Every local variable keeps one type, which orochi infers from the annotations. The return type is inferred as well.
- The body uses int, float and bool constants and variables; the arithmetic, bitwise and comparison operators; `and`, `or` and `not`; `if`, `while`, `for i in range(...)`, `break`, `continue` and `return`. It can also make lists and tuples of int, float or bool with a display that has a variable or an operation in it (`[x, y]`, `(x, 0.0)`; not yet `(1, 2, 3)`), read and store their items by an int index (`xs[i]`, `xs[i] = x`), loop over them (`for x in xs`), unpack them (`a, b = t`), take their `len`, and pass and return them.
- Its calls are of other compiled functions of the program, of most functions of the `math` module (the list is below), of `abs`, `int`, `float`, `bool` and `len`, and of `min` and `max` with two arguments. Calls between modules count: `from geom import norm`, then `norm(x, y)`, or `import geom`, then `geom.norm(x, y)`.

The functions of `math` that compile, when they are called as `math.sqrt(x)` after `import math`, are `acos`, `acosh`, `asin`, `asinh`, `atan`, `atan2`, `atanh`, `cbrt`, `ceil`, `copysign`, `cos`, `cosh`, `erf`, `erfc`, `exp`, `exp2`, `expm1`, `fabs`, `floor`, `fmod`, `isfinite`, `isinf`, `isnan`, `log` (with one argument), `log10`, `log1p`, `log2`, `pow`, `sin`, `sinh`, `sqrt`, `tan` and `tanh`.

Everything else runs in the interpreter: dicts (`frozendict` too), strings, sets, `sentinel` objects, empty or nested lists, slices, `in`, `==` and the truth of a list or a tuple, list methods such as `append`, classes and methods, `try` and `with`, closures, generators, comprehensions (also those that unpack, `[*xs for xs in rows]`) and async code. A function that calls a function that runs in the interpreter runs there too.

`-report` prints the verdict of each function and builds nothing:

```
$ orochi-compile -report mandelbrot.py
mandelbrot.py: 2 functions, 2 accepted
mandelbrot.py:2: mandel_point: accepted (cr: float, ci: float, limit: int) -> int; reads range; stops: range beyond the int64 iterator 1, two NaN operands 6, global changed 1, frame locals changed by pending work 3, eval breaker after pending work 3
mandelbrot.py:14: mandelbrot: accepted (w: int, h: int, limit: int) -> int; reads mandel_point range; stops: int64 overflow 1, zero divisor 2, range beyond the int64 iterator 2, two NaN operands 2, global changed 3, callee code replaced 1, callee raised 1, callee result of another type 1, frame locals changed during the call 1, eval breaker after the call 1, frame locals changed by pending work 5, eval breaker after pending work 5
```

A rejected function has its reason and line, such as `rejected [missing-annotation] line 2: the parameter n has no annotation`. orochi-compile finds the program's modules by following the import statements of the script and of each module it finds, without running any of the program's code. Lazy imports are followed as other imports are. It does not follow imports of the standard library, or imports whose module names are computed (`importlib.import_module(name)`). Their modules run in the interpreter. A module with a syntax error does not stop the build: `orochi-compile` names it, and the program raises the `SyntaxError` when it imports the module.

## The interpreter's results, always

Compiled code computes what the interpreter computes. When it meets a case that it does not handle, it hands its frame to the interpreter, which continues from the same instruction. Such a stop changes the speed, never the result. The report lists each function's stops by kind. These are the common ones:

- An int result outside 64 bits. Python's ints have no limit, so the interpreter computes it.
- An operation that raises, such as a division by zero or `math.sqrt(-1.0)`. The interpreter raises the exception, with the same traceback.
- A global or a callee that changed since the code was compiled. If the program assigns another function to `mandel_point`, the calls of the new one run in the interpreter.
- An index outside a list or a tuple, an item of another type (Python does not enforce `list[int]`), or an unpacking of another length.
- The first read of a name that `lazy import` or `lazy from` bound. The interpreter imports the module at that point, as CPython does, and runs the rest of that call. The next calls stay in compiled code. So do not read such a name for the first time in a long loop that runs only once.
- Periodic work of the interpreter, such as a signal handler, that assigns to a local variable of the function through `frame.f_locals`, or turns on `sys.settrace` or `sys.monitoring`.

Compiled code does the interpreter's periodic work itself, where the interpreter does it: when a function starts, at the end of each pass of a loop, and after each call of a builtin or `math` function (after a call of `len` only the first time, as in CPython). Signal handlers run there, with the frame and the line that the interpreter gives them, other threads take their turn, and the function goes on in compiled code.

The arithmetic is Python's: `//` and `%` round toward negative infinity, `/` of two ints gives a float, and floats keep NaN, the infinities and the sign of zero. A recursive function raises `RecursionError` at the depth at which the interpreter raises it.

Compiled code starts at every call of the function with positional arguments, from the interpreter or from Go code, such as `map(f, xs)`. That includes `f(*args)` and a call site that calls several different functions. A call with keyword arguments runs the function in the interpreter.

## Speed

The programs of [`bench/compiled/`](https://github.com/i2y/orochi/tree/main/bench/compiled) time their own work in the interpreter, as the binary that `orochi-compile` builds of them, and in CPython 3.14.6. Each time is the median of three runs of the benchmark runner, each the best of nine, on an Apple M4 Max with Go 1.27.0. The last two columns say how many times as fast the compiled code is.

| program | interpreter (ms) | compiled (ms) | CPython (ms) | vs interpreter | vs CPython |
|---|---:|---:|---:|---:|---:|
| `01_fib` | 27.5 | 19.1 | 34.6 | 1.4× | 1.8× |
| `02_loop_arithmetic` | 55.9 | 2.35 | 103.1 | 23.8× | 43.9× |
| `03_leibniz` | 45.9 | 3.37 | 100.5 | 13.6× | 29.8× |
| `04_mandelbrot` | 61.8 | 5.02 | 89.2 | 12.3× | 17.8× |
| `05_integrate` | 40.6 | 15.0 | 56.5 | 2.7× | 3.8× |
| `06_collatz` | 219.3 | 20.0 | 392.3 | 10.9× | 19.6× |

Loops of arithmetic gain the most. Calls gain less: `01_fib` is almost only calls, and `05_integrate` calls `math.sin` at each step. The code that runs in the interpreter keeps its speed, because the binary is built with the profile that the orochi command is built with. A binary of `bench/21_richards.py`, in which no function compiles, takes the time of the orochi command (158 ms each). [Benchmarks](../benchmarks.md#compiled-functions) gives the commands that measure them.

## In a Go program

A Go program that embeds orochi uses compiled functions through a package. `-out` writes one:

```
orochi-compile -out kernels app.py
```

```go
import _ "example.com/app/kernels"
```

The package registers the compiled functions with orochi when it is imported. An interpreter of the program then runs a function's compiled code when it loads the function's file from any directory. A function binds by the path of its file in the program (`pkg/mod.py`), by its name and by a hash of its code, so only the code it was compiled from uses it. Build the package with the version of orochi that `orochi-compile` came from, which its `doc.go` names. The runtime of compiled code has no compatibility promise between versions.

## Counting what ran

`-counters` makes the compiled code count, for each function, how often it ran, stopped and unwound after a callee's exception. The binary writes the counts when it exits, to the file that `OROCHI_COMPILE_COUNTS` names:

```
orochi-compile -counters -o mandelbrot mandelbrot.py
OROCHI_COMPILE_COUNTS=counts.txt ./mandelbrot
cat counts.txt
```

Each line has a function's module and qualified name, then the three counts. A function whose stops are close to its runs spends its time in the interpreter. The package of `-out` has `WriteCounts` for the same.

## Limits

- **`sys.executable` is the binary, not a Python interpreter.** A program that starts it runs itself again:
    - `subprocess.run([sys.executable, __file__, "--worker"])` runs the program again with the argument `--worker`, as with `orochi app.py`.
    - `[sys.executable, "-c", code]` and `[sys.executable, "-m", module]` do not run Python code. The new process ends with a message and exit status 1.
    - A program that starts itself again and again, with the same arguments and environment, is stopped with a message (on macOS and Linux).
- **`multiprocessing` needs the `spawn` start method.** `spawn` is the default on macOS, also for `ProcessPoolExecutor`. As in CPython, the program needs `if __name__ == "__main__":` around what only the first process does. `fork` and `forkserver`, the default on Linux, need `os.fork`, which orochi does not have: call `multiprocessing.set_start_method("spawn")`.
- **Every `.py` file under the root goes in.** Build from the program's own directory, not from a directory such as your home directory.
- **The binary pins its orochi version.** An `orochi-compile` installed with `go install ...@version` builds with that version. One built from a checkout of orochi needs `-orochi <dir>`, the checkout's directory.
- **Not compiled yet:** attributes of objects, methods, and lists and tuples of other items than int, float and bool. A call that started in the interpreter cannot enter compiled code in the middle of a loop.
