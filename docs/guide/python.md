# Use from Python

The package `orochi-sandbox` runs Python code that you do not trust, such as the code that an AI agent writes, from a Python program. Your program stays on the Python that you have, version 3.10 or later, and the code runs in orochi, which is inside the package.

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

You need no Go, no container and no service. The code runs in a process of its own. It reaches no file, no network host, no other program and none of your environment variables, until you allow it.

If your program is in Go, use an [`Executor`](agents.md) instead: the package is a thin layer on it.

## Give the code your functions

With `tools`, the code calls functions of your program. A model can then write one program that calls several of them, and only the answer goes back into its context:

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
```

- The functions run in your program, not in the sandbox. Check their arguments, as you would those of a request from the internet.
- Arguments and results pass as JSON.
- When a function raises an exception, the code gets `tools.ToolError` with its type and message.
- `tools={"get_order": db.fetch_order}` gives a function another name.

## In asyncio

`arun` is `run` for `asyncio`. A coroutine function in `tools` runs in your event loop, and the code awaits it:

```python
async def fetch(url: str) -> str:
    "The text of a page."
    ...

async with Sandbox(tools=[fetch]) as box:
    r = await box.arun("""
import asyncio, tools
await asyncio.gather(tools.fetch("https://a.example"), tools.fetch("https://b.example"))
""")
```

When the task that waits for `arun` is cancelled, the code stops too.

## Sessions and inputs

A `Sandbox` is a session: the names that one run defines are there for the next one, as in a notebook. `inputs` gives the code values that JSON can hold:

```python
with Sandbox() as box:
    box.run("total = sum(r['price'] for r in rows)", inputs={"rows": rows})
    box.run("total").value
```

`orochi_sandbox.run(code)` and `arun(code)` make a session for one run.

## What comes back

| Field | What it has |
|---|---|
| `r.ok` | True when the code ran to its end, or ended with exit code 0 |
| `r.value` | The last expression, when it is made of numbers, strings, lists, dicts and the like; `ValueError` for other objects |
| `r.repr` | The text of the last expression, as the interactive prompt shows it |
| `r.stdout`, `r.stderr` | What the code wrote |
| `r.error`, `r.error_type` | The traceback, and the name of the exception |
| `r.hint` | Advice for the model that wrote the code, such as what to use in place of a package that is not there |
| `r.stop` | Why the code stopped, in the words of [What goes back to the model](agents.md#what-goes-back-to-the-model) |
| `r.session_lost` | True when the process of the session ended, and the names of earlier runs with it |

What the code does wrong is in the result. `OrochiError` is for a sandbox that cannot run code at all.

## Allow more

| Setting | What it allows |
|---|---|
| `read=["./data"]` | Reading these files and folders |
| `write=["./out"]` | Reading and writing them |
| `net=["api.example.com:443"]` | Connecting to these hosts |
| `packages=["./libs"]` | Importing pure-Python packages from these folders, made with `pip install --target ./libs ...` |
| `env={"LANG": "C"}` | These environment variables |

[Running untrusted code](safety.md#the-sandbox) has the rules of paths and hosts, and says what the sandbox does not cover.

## Limits

| Setting | Default | Past it, `r.stop` is |
|---|---|---|
| `timeout` | 30 seconds for each run | `time` |
| `memory_mb` | 512 | `memory` |
| `max_tool_calls` | 1000 for each run | `tool_calls` |
| `max_steps` | none | `steps` |
| `max_output` | 1 MiB of output is kept, and the code goes on | `r.truncated` is true |

`box.run(code, timeout=2)` shortens the time for one run.

## Speed and memory

A session takes about 40 MB of memory. On an Apple M4 Max, a new session and its first run take about 27 ms, or 1.3 ms when a session waits ready. By default one session with the same settings is kept ready for five minutes. `warm=4` keeps four, and `warm=0` none. With `read` or `write` the default is none.

## The command

The package has two commands: `orochi`, which runs Python programs as `python3` does, and `orochi-sandbox`, which runs them [in the sandbox](command.md#run-a-program-in-a-sandbox). With [uv](https://docs.astral.sh/uv/) you need not install them:

```console
$ uvx orochi-sandbox app.py
$ uvx orochi-sandbox --allow-net api.example.com:443 app.py
$ uvx --from orochi-sandbox orochi --mcp
```

The last line is the server for [MCP clients](mcp.md).

`orochi` also makes [one executable of a program](bundle.md#with-pip-without-go), which runs on a machine without Python. It needs no Go:

```console
$ orochi -m orochi.bundle -o app app.py
```

## Systems

- **macOS** 13 or later on Apple silicon, and **Linux** on x86-64 and ARM. There is no package for Intel Macs or Windows.
- The operating system confines the process of the code as well: with Landlock and seccomp on Linux, and with Seatbelt on macOS. On a system that cannot do it, such as a Linux kernel without Landlock, `OrochiError` says so. `confine=False` runs the code there with the checks of orochi alone.
- Packages with compiled parts, such as NumPy and pandas, [cannot be imported](packages.md).
