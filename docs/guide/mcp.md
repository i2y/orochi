# Use from MCP clients

`orochi --mcp` is a server of the Model Context Protocol (MCP). Add it to an MCP client, and the model gets a Python tool: it sends code, orochi runs it, and the model reads the output.
- The clients include Claude Desktop, Claude Code, and the MCP clients of agent frameworks.
- The code runs in a sandbox that allows nothing until you allow it.

To let the code call the methods of your own services, serve them with [orochi-codemode's `connectgo`](https://i2y.github.io/orochi-codemode/server/connect/), an MCP server for connect-go services and OpenAPI documents.

!!! note "Since v0.6.0"
    `orochi --mcp` came in v0.6.0. `go version -m $(command -v orochi)` shows the version that you have, and `go install github.com/i2y/orochi/cmd/orochi@latest` updates it.

## Add it to a client

=== "Claude Code"

    ```console
    $ claude mcp add orochi -- orochi --mcp
    ```

    Flags for the server go after `--mcp`, as in `claude mcp add orochi -- orochi --mcp --allow-read ./data`.

=== "Claude Desktop"

    Add the server to `claude_desktop_config.json`:
    - on macOS, the file is in `~/Library/Application Support/Claude/`;
    - on Windows, it is in `%APPDATA%\Claude\`.

    ```json
    {
      "mcpServers": {
        "orochi": {
          "command": "/Users/you/go/bin/orochi",
          "args": ["--mcp"]
        }
      }
    }
    ```

    Write the full path of the binary, which `command -v orochi` prints, as the app may not see the `PATH` of your shell. Then restart the app.

=== "Other clients"

    Any client that starts MCP servers as commands takes the same two things:
    - the command `orochi`;
    - the arguments `["--mcp"]`, followed by the flags you want.

    Most clients write them in a JSON file like the one for Claude Desktop.

## What the model gets

Two tools:

| Tool | What it does |
|---|---|
| `run_python` | Runs Python code in the session, and returns what happened. |
| `reset` | Throws the session away and starts a fresh one. |

`run_python` keeps names, imports and files from one call to the next, as a notebook does. Its result, as the model reads it:

```text
stop: finished
stdout:
mean 2.5
value:
42
```

The value is that of the last expression of the code. The code may use `await` at its top level. When the code fails, the model sees why, and can fix its code:

```text
stop: exception
exception: ModuleNotFoundError: No module named 'numpy'
traceback:
Traceback (most recent call last):
  File "<cell-3>", line 1, in <module>
    import numpy
ModuleNotFoundError: No module named 'numpy'. Site initialization is disabled, did you forget to add the site-packages directory to sys.path or to enable your virtual environment?
hint:
numpy is not available: this interpreter runs Python code and the standard library, without packages of C extensions. Rewrite the code with the standard library, such as csv, statistics, math, datetime, collections, json and sqlite3.
```

Clients of MCP 2025-06-18 or later also get the result as structured content. It is the JSON of `orochi.Result`, which [Running code from AI agents](agents.md#what-goes-back-to-the-model) describes.

## What the code may do

By default, the code reaches nothing outside the interpreter: no file, no host, no process. The tool's description tells the model so. Allow what you need with flags:

| Flag | What it allows |
|---|---|
| `--allow-read PATH` | Reading the file or the directory tree `PATH` |
| `--allow-write PATH` | Writing (and reading) `PATH` |
| `--allow-net HOST` | Connecting to `HOST`: a name, `host:port`, `*.example.com`, an address or a CIDR |
| `--allow-exec` | Starting programs, which then run outside the sandbox |
| `--allow-module NAME` | Importing `NAME`, an [extension module written in Go](extensions.md) that this `orochi` was built with, or a package that comes with one |
| `--no-sandbox` | Everything that the server process may do |

The `--allow-` flags that take a value can be repeated. Each path must exist when the server starts.

Each call has limits:

| Flag | Limit | Default |
|---|---|---|
| `--timeout DURATION` | Time of each call, such as `2m`; a negative value is none | `30s` |
| `--max-steps N` | Steps of the interpreter in each call | none |
| `--max-output BYTES` | Output of each call that the model gets | 1 MiB |

`orochi --mcp --help` lists the flags.

!!! warning "Windows"
    The sandbox works on macOS and Linux. On Windows, `orochi --mcp` starts only with `--no-sandbox`, which gives the code all the rights of the server process.

## Good to know

- **Extension modules run in a child process.** With `--allow-module`, the server runs the code in a child process, which the operating system confines to the sandbox too: the Go code of a module is not Python code, which orochi's own sandbox checks. When a module crashes the child, the model reads so, and the next call starts a new session. On Linux this needs a kernel with Landlock, unless `--no-sandbox` is given.
- **The protocol is safe from the code.** Bytes that the code writes to file descriptor 1 directly, and the output of programs it starts, go to the server's standard error, which clients keep as the server's log. They never reach the protocol.
- **One call at a time.** Calls that arrive together run one after the other, in order.
- **Cancelling works.** When the client cancels a call, the code is interrupted as a ++ctrl+c++ would interrupt it.

## From Go

The server is the package `github.com/i2y/orochi/mcpserver`. `mcpserver.Serve` serves the same tools over any reader and writer, with the `ExecOptions` you choose. With `Tools` among them, the code that the model writes can call your Go functions too. The description of `run_python` lists them for the model, and says which ones it has to `await`:

```go
err := mcpserver.Serve(ctx, os.Stdin, os.Stdout, mcpserver.Options{
	Exec: orochi.ExecOptions{Stdlib: stdlib.FS, Tools: tools},
})
```

To give your Go functions to an agent in your own program, without MCP, see [Agent frameworks](frameworks.md).
