---
hide:
  - navigation
  - toc
---

# ![orochi](images/logo-light.svg#only-light){ width="264" } ![orochi](images/logo-dark.svg#only-dark){ width="264" } { #orochi data-toc-label="orochi" }

![A gopher in a blue and yellow knitted hat waves](images/gopher-wave.svg#only-light){ align=right width="130" }
![A gopher in a blue and yellow knitted hat waves](images/gopher-wave-dark.svg#only-dark){ align=right width="130" }

**Python 3.15 in pure Go, with a sandbox for code that you do not trust, a compiler that turns programs into executables, and a Go package that runs Python inside your Go program.** It runs ordinary Python programs, and needs no cgo and no installed Python: the standard library is inside.

=== "Sandbox"

    ```go
    res, err := orochi.RunCode(ctx, code, orochi.ExecOptions{ // code that a user or a model wrote
        Stdlib:  stdlib.FS,
        Sandbox: &orochi.Sandbox{Read: []string{"./data"}},
        Limits:  orochi.Limits{Timeout: 2 * time.Second},
    })
    ```

    The code can read the files in `data`, and nothing else: another file, a network host or a subprocess raises `PermissionError`. An endless loop ends after 2 seconds.

=== "Compile"

    ```console
    $ go install github.com/i2y/orochi/cmd/orochi-compile@latest
    $ orochi-compile -o balls balls.py    # an ordinary program, without type annotations
    $ ./balls                # takes 0.2 s
    $ python3.15 balls.py    # takes 1.3 s
    ```

    [The program](guide/compile.md#build-an-executable) lets 100 balls bounce.

=== "Embed"

    ```go
    greet := orochi.FuncOf("greet", func(name string) string { return "Hello, " + name + "!" })
    interp, err := orochi.New(orochi.Options{
        Stdlib:  stdlib.FS,
        Modules: []*orochi.Module{orochi.NewModule("host", orochi.Members{"greet": greet})},
    })
    if err != nil {
        log.Fatal(err)
    }
    defer interp.Close()

    interp.Exec(ctx, `import host; print(host.greet("Gopher"))`) // Python calls Go: Hello, Gopher!
    ```

=== "Run"

    ```console
    $ go install github.com/i2y/orochi/cmd/orochi@latest
    $ orochi -c 'import sys; print(sys.version)'
    3.15.3 (orochi v0.24.0) [Go go1.27.5]
    $ orochi
    Python 3.15.3 (orochi v0.24.0) [Go go1.27.5] on darwin
    Type "help", "copyright", "credits" or "license" for more information.
    >>> 6 * 7
    42
    ```

## Main features

<div class="grid cards" markdown>

-   :lucide-shield-check: **A sandbox in the interpreter**

    ---

    Code gets no file, no network host and no process unless you allow it. It stops after the time, the steps or the memory that you give it, and you can watch every sensitive operation. This takes no container: a fresh interpreter is ready in about 4 ms, inside your process.

    `orochi --allow-net db:5432 app.py` does the same for a whole program and its packages, and the operating system confines the process too.

    [:lucide-arrow-right: Running untrusted code](guide/safety.md) · [:lucide-arrow-right: A malicious package](guide/malicious-package.md)

-   :lucide-hammer: **A compiler for ordinary programs**

    ---

    `orochi-compile` translates the functions and loops of a program to Go and builds one executable, with the packages and data files that it needs. It finds the types itself, so programs compile as they are. On [44 small programs](benchmarks.md#compiled-programs) the result is five times as fast as CPython on average, and up to 64 times for loops of arithmetic.

    [`orochi.bundle`](guide/bundle.md) makes one executable of a program that computes little, such as a web server, in a quarter of a second. It needs no Go: `pip install orochi-sandbox` is enough.

    [:lucide-arrow-right: Compile a program](guide/compile.md) · [:lucide-arrow-right: One executable of a program](guide/bundle.md)

-   :lucide-blocks: **Python as a Go library**

    ---

    `go get` adds Python to a Go program, without cgo. Go calls Python and Python calls Go, values pass both ways, and the `context` of a call stops its code. Async Python code can `await` a Go function while its event loop goes on. Interpreters in one program run in parallel: eight do seven times the work of one.

    [:lucide-arrow-right: Embed in Go](start/embed.md) · [:lucide-arrow-right: Interpreters in parallel](guide/parallel.md)

</div>

## What you can do with it

<div class="grid cards" markdown>

-   :lucide-bot: **Give an AI agent one tool: Python**

    ---

    The model writes one program that calls your Go functions, instead of calling tools one at a time. orochi runs it in the sandbox. [orochi-codemode](https://i2y.github.io/orochi-codemode/) does this with the tools that an agent already has, in Eino, ADK Go, Genkit Go, Microsoft Agent Framework, LangChainGo, Fantasy and the Anthropic SDK.

    [:lucide-arrow-right: Code from AI agents](guide/agents.md) · [:lucide-arrow-right: From MCP clients](guide/mcp.md)

-   :lucide-globe: **Serve FastAPI, with a database**

    ---

    Mount a FastAPI, Django or other web application into your Go server as an `http.Handler`, or start it with one command. SQLAlchemy reaches PostgreSQL, MySQL and SQLite, with asyncio too. All of it can be one executable.

    [:lucide-arrow-right: Web applications](guide/web.md) · [:lucide-arrow-right: Databases](guide/databases.md)

-   :lucide-terminal: **Run Python anywhere**

    ---

    Copy one file of about 78 MB, standard library included, to any Mac or Linux machine and run `orochi script.py`. Nothing else needs to be installed there. Type `orochi` alone for CPython 3.15's interactive prompt, with colors, completion and history.

    [:lucide-arrow-right: Install and run](start/install.md) · [:lucide-arrow-right: The interactive prompt](guide/command.md#the-interactive-prompt)

-   :lucide-package: **Use pure-Python packages**

    ---

    `venv`, pip, pytest and [projects of uv](guide/packages.md#projects-with-uv-orochisync) work. A built-in installer installs a `pylock.toml` without pip. Pydantic works too, because its core is built in.

    [:lucide-arrow-right: Packages and tools](guide/packages.md)

</div>

## Is it for you?

**A good fit:**

- A Go program that needs a scripting language its users already know: plugins, rules, notebooks, configuration with logic.
- Running Python that someone else wrote, such as an [AI agent](guide/agents.md) or a user, inside limits that you set.
- Shipping a Python program as [one executable](guide/compile.md), or running Python where you cannot install it.
- A Python program with loops and arithmetic in pure Python that takes too long, and that you do not want to rewrite.

**Not a fit (yet):**

- Packages with C extensions: NumPy, pandas, lxml and the like. orochi runs pure Python only, and `import numpy` fails with `ModuleNotFoundError`. Pydantic, asyncpg, greenlet, rpds-py and a part of cryptography are the exceptions: orochi has [their compiled parts built in](guide/packages.md#compiled-packages-that-work). A Go translation of NumPy is on the [roadmap](project/roadmap.md).
- A drop-in replacement for CPython everywhere. orochi follows CPython 3.15.3 closely, and CPython's own test suites mostly pass, but not everything works yet. See [Compatibility](reference/compatibility.md).

!!! note "Status"
    orochi is young. The Go API may still change between versions. macOS on Apple silicon and Linux are the tested platforms.

## Built on CPython

orochi builds on the work of the people who make [CPython](https://www.python.org/), the reference implementation of Python. It follows CPython 3.15.3, much of its Go code is a translation of CPython's C code, the standard library inside is CPython's own, and CPython's test suites check the result.

[:lucide-arrow-right: How it works](project/how-it-works.md) · [:lucide-arrow-right: Compatibility](reference/compatibility.md) · [:lucide-arrow-right: Performance](benchmarks.md)
