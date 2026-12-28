# How it works

orochi is a complete Python implementation in Go. Where Python's behavior is concerned, it follows CPython closely: much of its source is CPython's C code translated to Go, function by function and under the same names. Where the implementation is free to differ, it takes ideas from [Ekuma](https://github.com/hajimehoshi/ekuma), a JavaScript engine in pure Go.

## From source code to running code

```mermaid
flowchart LR
    S[Python source] --> T[Tokenizer]
    T --> P[PEG parser]
    P --> A[AST]
    A --> Y[Symbol table]
    Y --> C[Compiler]
    C --> B[Register bytecode]
    B --> L[Interpreter loop]
```

- **The front end is CPython's.** The tokenizer, the PEG parser (generated from CPython's grammar), the AST and the symbol table are translations, so syntax errors and their messages match CPython's.
- **The bytecode is orochi's own.** Its compiler emits *register* bytecode: instructions name their operands directly, instead of pushing and popping a stack. That means fewer instructions for the same work. Programs that read `co_code`, such as `dis`, get a program for the stack machine of CPython 3.15 instead, which orochi makes from the register code when they ask for it.
- **The loop has two parts.** A fast loop runs the common instructions, and a general loop handles the rest. Python-to-Python calls run on an interpreter stack of their own.
- **Inline caches** remember, at each attribute access and call, what the lookup found last time, keyed on the type's version. A repeated lookup costs a comparison.
- **There is no JIT.** Go cannot safely run generated machine code that calls back into Go, and the costs that matter most lie elsewhere.

## Compiled programs

[`orochi-compile`](../guide/compile.md) starts from the same register bytecode and writes Go for it, before the program runs:

```mermaid
flowchart LR
    B[Register bytecode] --> T[Types of the registers]
    T --> G[Go source]
    G --> X["go build"]
    X --> E[Executable]
```

- **The types come from the whole program.** An analysis follows the values through the functions, the classes and the calls between them, until nothing changes any more. Where it finds an `int`, the Go code has an `int64` in a variable, and an addition is one machine instruction with a test for overflow.
- **What is assumed is tested.** The Go code tests the types of values that come from outside, that a class has not changed, and that a name still holds the function that it was compiled for.
- **The interpreter is always there.** When a test fails, or an operation raises, the compiled code hands its registers to the interpreter, which goes on from the same instruction. So the compiled code needs only the common cases, and exceptions, tracebacks and debuggers work as they always do.
- **Small functions disappear into their callers.** The code of a small function, method or constructor stands in place of its call, and an object of which that code only reads and sets attributes often need not be made at all.
- **Loops compile on their own.** Code that does not compile as a whole, such as the code of a module, still enters its compiled loops.

## Objects and memory

Python objects are Go values, and Go's garbage collector frees them. There are no reference counts. Two visible consequences:

- An object is not freed the moment its last reference goes away, but at the next collection. Close files with `with` blocks, as good Python code does anyway, rather than relying on immediate finalization.
- `sys.getrefcount` cannot give CPython's exact numbers.

## Threads and interpreters

A global interpreter lock (GIL) serializes the Python threads of an interpreter, as in CPython. Each interpreter has its own lock, so separate interpreters run in parallel on different goroutines. See [Interpreters in parallel](../guide/parallel.md).

## Built-in modules

The modules that CPython writes in C are Go translations of that C: `_json`, `_pickle`, `_sre` (regular expressions), `_decimal`, `_datetime`, `_elementtree`, `_sqlite3`, `_lzma`, `_bz2`, `_zstd`, `pyexpat` and others. `_ssl` is built on Go's `crypto/tls`. The C libraries behind them are Go code too: orochi translates mpdecimal, expat, bzip2, xz, zstd and zlib itself, and uses [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite), a Go translation of SQLite. That is why there is no cgo.

The pure-Python standard library is embedded in the binary, with its compiled bytecode in release builds.

## Want the full picture?

[DESIGN.md](https://github.com/i2y/orochi/blob/main/DESIGN.md) in the repository describes the architecture in depth.
