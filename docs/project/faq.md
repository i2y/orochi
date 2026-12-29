# FAQ

## Is orochi faster than CPython?

It depends on the program:

- **Small CPU-bound programs:** usually faster. On the 21 programs of `bench/`, orochi takes 0.58 of CPython's time.
- **Pure-Python programs of all kinds:** depends on what they do. In the pyperformance benchmarks, small programs take 0.82 of CPython 3.15's time and asyncio programs 0.86, while applications and libraries take 1.10. The mean over all that run the same code on both is 0.95.
- **Code whose work is in CPython's C modules** (`json`, `pickle`, `re`, `decimal`): about as fast, 0.98. These modules are Go translations of C, and they are being optimized.
- **Programs compiled with [`orochi-compile`](../guide/compile.md):** faster. The 44 small programs of its benchmark take 0.19 of CPython's time.
- **Start-up:** slower, 10.9 ms against 8.1 ms.

[Performance](../benchmarks.md) has every number and how they were measured.

## Can I use NumPy, pandas or other packages with C code?

No. orochi does not load C extension modules. Packages written in pure Python work; see [Packages and tools](../guide/packages.md). A few packages with compiled parts work too, because orochi has these parts built in, translated to Go: Pydantic, the PostgreSQL driver asyncpg, greenlet, which SQLAlchemy uses for asyncio, rpds-py, which jsonschema uses, and a part of cryptography. A Go translation of NumPy's C code is under way (see the [roadmap](roadmap.md)), but `import numpy` does not work yet.

You can write [extension modules of your own in Go](../guide/extensions.md).

## Can I run FastAPI or Django?

Yes. A Go program can serve the application as an `http.Handler`, beside its own routes, and there is a command too. Other applications for ASGI or WSGI run in the same way, as long as they and their packages are pure Python. [Web applications](../guide/web.md) says which were tested.

## Why does it use more memory than CPython?

An empty process takes about 30 MB, against CPython's 13 MB. Part of that is the embedded standard library and Go's runtime. The rest is Go's garbage collector: it lets some garbage gather before it runs, because that is faster. Set `GOGC` to a low value, such as `GOGC=50`, for a smaller heap.

## Does orochi have a GIL?

Yes, one per interpreter, as CPython has. Threads of one interpreter take turns. Separate interpreters run in parallel, whether your Go program opens them or Python code starts them with `concurrent.interpreters`. See [Interpreters in parallel](../guide/parallel.md).

## Is the sandbox enough for hostile code?

The sandbox, the budgets and the audit hook make the inside of the interpreter safe and predictable. They do not check your own Go functions, and they do not cap resources such as disk space. For code that may be hostile, also run it in a process of its own, under the operating system's limits. See [Running untrusted code](../guide/safety.md#what-these-controls-do-not-cover).

## Can I cross-compile?

Yes. orochi is pure Go with no cgo, so `GOOS=linux GOARCH=arm64 go build` works as for any Go program. Continuous integration builds for Linux, macOS and Windows.

## Does it run on Windows?

Not yet. The binary builds, but the modules that reach the operating system are only there for macOS and Linux: files (`open`, `os`), sockets, signals and processes. Without them, Python on Windows can import only what is part of the interpreter itself, so not most of the standard library, `json` for example. On a Windows computer, use the Linux build in the Windows Subsystem for Linux; we have not tested it there.

## Is the Go API stable?

Not yet. orochi is young, and the API may change between versions until 1.0.

## Which Python version does it follow?

Python 3.15, exactly CPython 3.15.3. orochi follows the two latest versions of CPython, with a release line for each: the main line is 3.15, and the 3.14 line still gets fixes for crashes, wrong results and security problems. The version of orochi in a `go.mod` picks the version of Python. See the [roadmap](roadmap.md).

## How is orochi licensed?

orochi is under the MIT License. The parts translated from CPython, and the embedded standard library, remain under the Python Software Foundation License. The repository's `THIRD_PARTY_NOTICES.md` lists every third-party component.

## Why "orochi"?

Yamata no Orochi is the eight-headed serpent of Japanese myth. The eight heads stand for the direction of the project: many interpreters in one process, all running at once.
