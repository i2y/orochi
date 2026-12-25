---
hide:
  - navigation
  - toc
---

# orochi

**Python 3.14, written in pure Go.** orochi is one binary with the standard library inside. It needs no cgo and no installed Python. Use it in two ways:

- as a `python3` command;
- as a library that Go programs embed, to run Python inside them.

=== "As a command"

    ```console
    $ go install github.com/i2y/orochi/cmd/orochi@v0.10
    $ orochi -c 'import sys; print(sys.version)'
    3.14.6 (orochi v0.10.10) [Go go1.27.5]
    $ orochi
    Python 3.14.6 (orochi v0.10.10) [Go go1.27.5] on darwin
    Type "help", "copyright", "credits" or "license" for more information.
    >>> 6 * 7
    42
    ```

=== "Inside a Go program"

    ```go
    interp, err := orochi.New(orochi.Options{Stdlib: stdlib.FS})
    if err != nil {
        log.Fatal(err)
    }
    defer interp.Close()

    interp.Exec(ctx, `print(sum(range(10)))`) // prints 45
    ```

## What you can do with it

<div class="grid cards" markdown>

-   :lucide-terminal: **Run Python anywhere**

    ---

    Copy one file of about 60 MB, standard library included, to any Mac or Linux machine and run `orochi script.py`. Nothing else needs to be installed there. Type `orochi` alone for CPython 3.14's interactive prompt, with colors, completion and history.

    [:lucide-arrow-right: Install and run](start/install.md) · [:lucide-arrow-right: The interactive prompt](guide/command.md#the-interactive-prompt)

-   :lucide-blocks: **Embed Python in Go**

    ---

    Run Python code from Go and pass values both ways. Let Python call your Go functions as an ordinary module.

    [:lucide-arrow-right: Embed in Go](start/embed.md)

-   :lucide-shield-check: **Run code you do not trust**

    ---

    Allow only the files and hosts you choose. Stop code after a time limit or a number of steps. Cap memory, and watch every sensitive operation. AI agents get a Python tool this way, in Go agent frameworks or through MCP.

    [:lucide-arrow-right: Running untrusted code](guide/safety.md) · [:lucide-arrow-right: Code from AI agents](guide/agents.md)

-   :lucide-cpu: **Use every core**

    ---

    Each interpreter has its own lock, so interpreters in one Go program run in parallel. Eight of them do seven times the work of one.

    [:lucide-arrow-right: Interpreters in parallel](guide/parallel.md)

-   :lucide-package: **Use pure-Python packages**

    ---

    `venv`, pip, pytest and uv's lock files work. A built-in installer installs a `pylock.toml` without pip.

    [:lucide-arrow-right: Packages and tools](guide/packages.md)

-   :lucide-gauge: **Fast where it counts**

    ---

    orochi takes 0.59 of CPython's time on small CPU-bound programs. On pyperformance's programs that run the same code on both, it takes 1.24 of it.

    [:lucide-arrow-right: Performance](benchmarks.md)

</div>

## Is it for you?

**A good fit:**

- A Go program that needs a scripting language its users already know: plugins, rules, notebooks, configuration with logic.
- Running Python that someone else wrote, such as an [AI agent](guide/agents.md) or a user, inside limits that you set.
- Shipping a Python tool as one file, or running Python where you cannot install it.

**Not a fit (yet):**

- Packages with C extensions: NumPy, pandas, lxml and the like. orochi runs pure Python only, and `import numpy` fails with `ModuleNotFoundError`. A Go translation of NumPy is on the [roadmap](project/roadmap.md).
- A drop-in replacement for CPython everywhere. orochi follows CPython 3.14.6 closely, and CPython's own test suites mostly pass, but not everything works yet. See [Compatibility](reference/compatibility.md).

!!! note "Status"
    orochi is young. The Go API may still change between versions. macOS on Apple silicon and Linux are the tested platforms.
