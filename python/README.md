# orochi-sandbox

Run Python code that you do not trust, such as the code that an AI agent writes, from your Python program.

```console
$ pip install orochi-sandbox
```

```python
import orochi_sandbox

r = orochi_sandbox.run("""
import statistics
statistics.mean([1, 2, 6])
""")
r.value     # 3
```

- **Nothing is allowed until you allow it.** The code reaches no file, no network host, no other program and none of your environment variables.
- **It stops.** An endless loop ends after the time limit, and a program that takes too much memory gets `MemoryError`.
- **No containers and no service.** The code runs in a process of its own on your machine, confined by the operating system too: Landlock and seccomp on Linux, Seatbelt on macOS.
- **Ordinary Python 3.15.** Classes, generators, `asyncio` and the standard library are there, so the code that a model writes runs as it is.

The interpreter is [orochi](https://github.com/i2y/orochi), Python 3.15 in Go. It is inside the package, so your own Python can be any version from 3.10.

## Give the code your functions

```python
from orochi_sandbox import Sandbox

def get_order(id: int) -> dict:
    "An order by its number."
    return db.orders[id]

with Sandbox(tools=[get_order], timeout=10, memory_mb=256) as box:
    r = box.run("""
import tools
orders = [tools.get_order(i) for i in (1, 2, 3)]
sum(o["total"] for o in orders if o["status"] == "open")
""")
    if r.ok:
        print(r.value)
    else:
        print(r.error, r.hint)     # give these back to the model
```

The functions run in your program, and arguments and results pass as JSON. Check the arguments, as you would those of a request from the internet. When a function raises an exception, the code gets `tools.ToolError` with its message.

In `asyncio`, use `await box.arun(...)`. A coroutine function in `tools` runs in your event loop, and the code awaits it: `await tools.fetch(url)`.

A `Sandbox` is a session: the names that one run defines are there for the next one. `inputs` gives the code values: `box.run("len(rows)", inputs={"rows": rows})`.

## Allow more

| Setting | What it allows |
|---|---|
| `read=["./data"]` | Reading these files and folders |
| `write=["./out"]` | Reading and writing them |
| `net=["api.example.com:443"]` | Connecting to these hosts. A name leads to public addresses only. |
| `packages=["./libs"]` | Importing pure-Python packages from these folders, made with `pip install --target ./libs ...` |
| `env={"LANG": "C"}` | These environment variables |
| `confine=False` | Running where the operating system cannot confine the process, such as a Linux kernel without Landlock. The checks of orochi itself stay. |

| Limit | Default | Past it, `r.stop` is |
|---|---|---|
| `timeout` | 30 seconds for each run | `time` |
| `memory_mb` | 512 | `memory` |
| `max_tool_calls` | 1000 for each run | `tool_calls` |
| `max_steps` | none | `steps` |
| `max_output` | 1 MiB of output is kept | `r.truncated` is true |

## The command

The package has the `orochi` command, which runs Python programs as `python3` does, and `orochi-sandbox`, which runs them in the sandbox:

```console
$ uvx orochi-sandbox app.py                      # no file, host or secret but its own
$ uvx orochi-sandbox --allow-net api.example.com:443 app.py
$ uvx --from orochi-sandbox orochi --mcp         # a Python tool for MCP clients
$ uvx --from orochi-sandbox orochi -m orochi.bundle -o app app.py    # one executable of a program
```

The executable runs on a machine without Python, and making it needs no Go. [One executable of a program](https://i2y.github.io/orochi/guide/bundle/#with-pip-without-go) says how packages go in.

[The orochi command](https://i2y.github.io/orochi/guide/command/) describes the flags.

## Know the limits

- **Packages with compiled parts**, such as NumPy and pandas, cannot be imported. `r.hint` tells the model so.
- **Systems:** macOS 13 or later on Apple silicon, and Linux on x86-64 and ARM. There is no package for Intel Macs or Windows.
- **Memory:** a session takes about 40 MB. One more is kept ready for five minutes, so that the next `Sandbox` starts at once; `warm=0` turns that off.
- **For code that may be hostile**, know what the sandbox covers and what it does not: [Running untrusted code](https://i2y.github.io/orochi/guide/safety/).
- The package is new, and its interface may still change.

orochi is under the MIT License. [THIRD_PARTY_NOTICES.md](https://github.com/i2y/orochi/blob/main/THIRD_PARTY_NOTICES.md) has the notices of the works that it builds on, CPython first of all.
