# Running code from AI agents

Many AI agents write a short Python program instead of calling tools one at a time. The program calls the tools, loops over what they return, and works out the answer. This pattern is known as CodeAct or "code mode". `orochi.Executor` runs such programs inside your Go program:

- **Nothing by default.** The code can reach no file, host or process unless you allow it.
- **Limits on every run:** time, steps, output and tool calls.
- **A session.** Names stay from one run to the next, as in a notebook.
- **Your Go functions as tools.** The code calls them as Python functions.
- **Results for the model.** The output, the value of the last expression, the exception and the reason the code stopped, ready to send back as JSON.

!!! note "Since v0.6.0"
    `Executor` and `RunCode` came in v0.6.0: `go get github.com/i2y/orochi@latest` gets them.

There are three ways to give it to a model:

- **To an agent that has tools already:** [orochi-codemode](https://i2y.github.io/orochi-codemode/) turns them into Python functions and gives the model one tool, `run_python`. See [Code mode for the tools of an agent](#code-mode-for-the-tools-of-an-agent).
- **To an agent of your own:** make the executor a tool of the framework, as [Agent frameworks](frameworks.md) shows for Eino, ADK Go, Genkit and others.
- **To an MCP client**, such as Claude Desktop, without writing Go: [Use from MCP clients](mcp.md).

## Run code once

```go
res, err := orochi.RunCode(ctx, "sum(range(10))", orochi.ExecOptions{Stdlib: stdlib.FS})
if err != nil {
	log.Fatal(err)
}
fmt.Println(res.Stop, res.Value) // finished 45
```

Whatever the Python code does, even raising an exception or looping forever, comes back in the `Result`. The `error` is only for problems on the Go side, such as invalid options or a closed session.

## A session with tools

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
		return fmt.Sprintf(`{"city": %q, "summary": "sunny", "high": 21}`, in.City), nil
	},
}}
e, err := orochi.NewExecutor(orochi.ExecOptions{
	Stdlib: stdlib.FS,
	Tools:  tools,
	Limits: orochi.Limits{Timeout: time.Second},
})
if err != nil {
	log.Fatal(err)
}
defer e.Close()

for _, code := range []string{
	"import tools\nw = tools.weather('Kyoto')\nprint(w['summary'])\nw['high']",
	"w['high'] * 9 / 5 + 32",
	"open('/etc/hosts').read()",
	"while True: pass",
} {
	res, err := e.Execute(ctx, code)
	if err != nil {
		log.Fatal(err)
	}
	if res.Exception != nil {
		fmt.Println(res.Stop, res.Exception.Type)
	} else {
		fmt.Println(res.Stop, res.Value)
	}
}
```

```text
finished 21
finished 69.8
exception PermissionError
time KeyboardInterrupt
```

- The tool receives its arguments as JSON, and its JSON result reaches the code as a dict.
- The value of the last expression comes back as its `repr`, as in a notebook: `21`. What the code prints is in `res.Stdout`, here `"sunny\n"`.
- `w` from the first run is still there in the second.
- The sandbox refuses `/etc/hosts`, as it refuses every file that you did not allow.
- `while True: pass` stops after the one-second `Timeout`, and the session can still be used.

### Tools that run at the same time

A tool with `Async: true` is a function that the code awaits. `asyncio.gather` then runs several calls at once, and the code may use `await` at its top level, as in a notebook:

```go
tools[0].Async = true
```

```python
import asyncio, tools
cities = ["Kyoto", "Osaka", "Nara"]
forecasts = await asyncio.gather(*(tools.weather(c) for c in cities))
max(forecasts, key=lambda f: f["high"])["city"]
```

If one forecast takes a second, all three take about a second. `Async` is worth it for a tool that waits for something, such as another service or a database. The model has to know that it must write `await`, so say it where you describe the tools:

```text
Await these functions: `w = await tools.weather("Kyoto")`. The code may use await at its
top level, without asyncio.run. To make several calls at once, use asyncio.gather.
```

- **Limits.** Those on tool calls hold as for other tools: up to `MaxConcurrentToolCalls` run at once, and the others wait their turn.
- **Cancellation.** When the code cancels a call, with `asyncio.timeout` for example, the `ctx` of `Call` is done. A call that still waits for its turn is not made.
- **Each run has an event loop of its own.** Tasks that the code leaves behind are cancelled at the end of the run, and a queue or a lock of `asyncio` belongs to the run that made it. Other names stay in the session.
- **Mistakes.** When a model forgets an `await`, or calls `asyncio.run` where `await main()` is right, `Result.Hint` says what to write.

## Code mode for the tools of an agent

In an agent framework, a tool has a type of the framework and a JSON Schema of its arguments. [orochi-codemode](https://i2y.github.io/orochi-codemode/) turns such tools into Python functions, with a signature and a docstring, so the agent that you have gets code mode as it is:

```go
mw, err := eino.CodeMode(ctx, &eino.Config{ // github.com/i2y/orochi-codemode/eino
	ToolsNodeConfig: compose.ToolsNodeConfig{Tools: []tool.BaseTool{getOrder}},
	ExecOptions:     orochi.ExecOptions{Stdlib: stdlib.FS},
})
```

With the middleware `mw`, the model sees one tool, `run_python`. It sends a program that calls `get_order` three times, and only the total goes back into its context:

```python
import tools
orders = [tools.get_order(i) for i in (1, 2, 3)]
sum(o["total"] for o in orders if o["status"] == "open")
```

There is a Go module for each of Eino, ADK Go, Genkit Go, the Microsoft Agent Framework, LangChainGo, Charm's Fantasy and the Anthropic SDK. One more, `connectgo`, serves the methods of [Connect services](https://i2y.github.io/orochi-codemode/server/connect/) to MCP clients in this way.

## What goes back to the model

`Result` marshals to JSON. A run that called `sys.exit(3)` after printing a line looks like this:

```json
{"stop":"exit","stdout":"hi\n","stderr":"","exit_code":3,"duration_ns":122000,
 "steps":0,"tool_calls":0,"result_size":3,"process_memory":33113600}
```

A run that raised an exception has an `exception` object, with its `type`, `message` and `traceback`. `stop` says why the code stopped:

| `stop` | When |
|---|---|
| `finished` | The code ran to its end. |
| `exception` | It raised an exception. |
| `exit` | It called `exit()` or `sys.exit()`; `exit_code` has the code. |
| `time` | It ran past `Limits.Timeout`. |
| `cancelled` | The `ctx` given to `Execute` was cancelled. |
| `steps` | It ran past `Limits.MaxSteps`. |
| `tool_calls` | It called tools more often than `Limits.MaxToolCalls`. |
| `result_size` | Its output and tool results passed `Limits.MaxResultSize`. |
| `memory` | It ran out of memory under `orochi.SetMemoryLimit`, or under `MemoryLimit` in a child process. |
| `crash` | The session ended during the run: its interpreter by a bug in orochi, for example (`Result.Crash` has the error, see [Faults](../go-api.md#faults)), or its child process (see [A process for each session](#a-process-for-each-session)). |

## Limits

`ExecOptions.Limits` applies to each run. A zero field takes its default:

| Field | Default | Past it |
|---|---|---|
| `Timeout` | 30 seconds | The code is interrupted: `time`. |
| `MaxSteps` | none | The code is interrupted: `steps`. |
| `MaxOutput` | 1 MiB | Further output is dropped and counted in `output_dropped`; the code goes on. |
| `MaxToolCalls` | 1000 | The call fails with `ToolError`, and the code is interrupted: `tool_calls`. |
| `MaxConcurrentToolCalls` | 16 | The call waits, without the GIL, until another ends (negative for no limit). |
| `MaxResultSize` | 64 MiB | The code is interrupted: `result_size`. |

A `Tool` can also set `MaxConcurrent` (the calls of that tool at once), and declare what its calls touch: `Mutating` and `Keys` keep a call that changes some state (a write) apart from the calls that touch the same keys, while calls that only read run together. The calls wait in the order that the code made them, so that a write is not starved by a stream of reads. A call that waits when the run ends is not made: the code is interrupted there.

A program in Python has the same sandbox in the package [`orochi-sandbox`](python.md).

## Packages that are not there

Models often reach for NumPy or pandas. orochi runs pure Python only, so `import pandas` fails with `ModuleNotFoundError`, as it would in a CPython without pandas. The `Result` then also carries a hint for the model:

```json
"hint": "pandas is not available: this interpreter runs Python code and the standard library, without packages of C extensions. Rewrite the code with the standard library, such as csv, statistics, math, datetime, collections, json and sqlite3."
```

To tell the model up front what it can import, put the list from `Executor.Modules` in your tool's description:

```go
mods, err := e.Modules(ctx) // abc, annotationlib, antigravity, argparse, array, ...
```

## Files and the network

The sandbox starts empty. To give the code a directory to work in, or hosts to reach, set `ExecOptions.Sandbox`. It takes the same rules as the sandbox of [Running untrusted code](safety.md):

```go
orochi.ExecOptions{
	Stdlib:  stdlib.FS,
	Sandbox: &orochi.Sandbox{Read: []string{"./data"}, Write: []string{"./scratch"}},
}
```

`NoSandbox: true` runs the code with every right of your process. Use it only for code that you trust.

## A process for each session

!!! note "Since v0.7.0"
    The `ChildProcess` backend came in v0.7.0: `go get github.com/i2y/orochi@latest` gets it.

By default the code runs inside your process. With `Backend: orochi.ChildProcess`, each session runs in a child process instead. The API and the `Result` stay the same. The child process adds four things:

- **A memory limit of its own.** `MemoryLimit` caps the memory of the session's process. Code that passes it gets `MemoryError` (`memory`), and the session goes on.
- **A hard stop.** Some work in Go cannot be interrupted, such as the compression of one large buffer (`lzma.compress(os.urandom(3 * 10**7))`). If the code has not stopped when the grace after its time limit ends, the child is killed.
- **Crash containment.** A bug in orochi ends a session, not your program, with both backends. An error that Go lets no program survive, such as running out of memory, ends only the child.
- **The operating system's confinement.** The child is confined to the sandbox by the kernel too: Landlock and seccomp on Linux, a Seatbelt profile on macOS. The programs that the code starts are confined with it. Where the system cannot confine the child, `NewExecutor` fails; `Confine: orochi.ConfineNone` turns it off, for a `Command` that confines the child itself.

```go
e, err := orochi.NewExecutor(orochi.ExecOptions{
	Backend:     orochi.ChildProcess,
	MemoryLimit: 512 << 20, // 512 MiB for this session's process
	Tools:       tools,
})
```

The child is the `orochi` command, found in `PATH` (`go install github.com/i2y/orochi/cmd/orochi@latest`), which has its own standard library: `Stdlib` is not needed. To ship one binary instead, make your own program the child. Call `orochi.ChildMain` first in `main`, and name the program in `Command`:

```go
func main() {
	orochi.ChildMain(stdlib.FS) // serves an Executor that started this process; returns at once otherwise
	// ... the rest of your program
}

exe, _ := os.Executable()
opts := orochi.ExecOptions{Backend: orochi.ChildProcess, Command: []string{exe}}
```

When the child is killed or crashes, the `Result` has `"session_lost": true`, and `stop` is `time`, `cancelled` or `crash`. The names that earlier runs defined are gone, and so is the output of that run. The `hint` tells the model so. The next run starts a new session with the same options.

The tools still run in your process: the child calls them through a pipe. The child gets a minimal environment, so the secrets in yours do not reach it; the code's `os.environ` is `ExecOptions.Env`, as in process. On Linux and macOS, killing the child also ends the subprocesses that the code started. On Windows only the child is killed.

## Good to know

- **Memory.** In your process, the memory limit (`orochi.SetMemoryLimit`) is shared by everything in it. With `ChildProcess`, each session has its own (`MemoryLimit`).
- **Tools are your code.** The sandbox does not check what a tool does. Check its arguments, and make it return when its `ctx` is done.
- **Threads** that the code starts keep running between the runs of a session, as in a notebook. `Close` stops them.
- **Windows** [does not work yet](../project/faq.md#does-it-run-on-windows).

The [Go API reference](../go-api.md) has every option. Next: [Agent frameworks](frameworks.md) and [Use from MCP clients](mcp.md).
