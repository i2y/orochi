# Running untrusted code

![The gopher plays in a sandbox](../images/gopher-sandbox.svg#only-light){ align=right width="170" }
![The gopher plays in a sandbox](../images/gopher-sandbox-dark.svg#only-dark){ align=right width="170" }

Python that someone else wrote (a user, a plugin author, an AI agent) may loop forever, use too much memory, or read files it should not. orochi gives you a separate control for each of these.

For the code that AI agents write, [`Executor`](agents.md) puts these controls together, with tools and results ready for the model.

## Pick the right control

| The risk | The control | What the code sees |
|---|---|---|
| It runs too long | The `ctx` of the call (a timeout) | `KeyboardInterrupt`, which it cannot suppress |
| It runs too many steps | `Options.MaxSteps` | the same, at the same step every time |
| It uses too much memory | `orochi.SetMemoryLimit` | `MemoryError` |
| It recurses without end | The recursion limit (always on) | `RecursionError` |
| It reads or writes files, uses the network, or starts programs | `Options.Sandbox` | `PermissionError` |
| You want to see, or veto, what it does | `Options.Audit` | your error, raised as an exception |

Interpreters that the code starts itself, with `concurrent.interpreters`, keep every one of these controls.

## All of them together

```go
interp, err := orochi.New(orochi.Options{
	Stdlib:   stdlib.FS,
	MaxSteps: 10_000_000, // per Run
	Sandbox: &orochi.Sandbox{
		Read:  []string{"./data"},              // read-only
		Write: []string{"./out"},               // read and write
		Net:   []string{"api.example.com:443"}, // one host, one port
		// Exec is false: no subprocesses
	},
	Audit: func(t *orochi.Thread, event string, args []orochi.Object) error {
		log.Println("audit:", event)
		return nil // or an error, to refuse the operation
	},
})
if err != nil {
	log.Fatal(err)
}

ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
defer interp.CloseContext(ctx) // the time limit holds for the end as well
err = interp.Exec(ctx, untrustedCode)
```

Here is what such code meets:

```python
open("data/in.txt").read()          # allowed
open("/etc/passwd")                 # PermissionError: [Errno 13] Permission denied by the sandbox: '/etc/passwd'
open("data/new.txt", "w")           # PermissionError: data/ is read-only
open("out/new.txt", "w")            # allowed
socket.create_connection(("example.org", 80))  # PermissionError: not in Net
subprocess.run(["ls"])              # PermissionError: Exec is false
while True: pass                    # stopped after 10,000,000 steps or 5 seconds
```

## Time limits

Cancel the `ctx` of a call, or give it a deadline, and the Python code is interrupted at its next loop iteration, call or blocking wait, such as `time.sleep`, a lock, a queue or a socket. The code receives `KeyboardInterrupt`, and it cannot catch it and carry on. If it tries, it is interrupted again.

The code then has a short grace period, `Options.CancelGrace` (one second by default), to run its `finally` blocks and `with` exits. After that, those are interrupted too. The call returns an error that wraps `ctx.Err()`, so `errors.Is(err, context.DeadlineExceeded)` works, and the interpreter can be used again.

!!! note
    Go code that the Python code calls, such as your host functions, is not interrupted. Make it watch `t.Context()`, and return the error of the context when that is done: the Python code is interrupted at the call.

**The start and the end.** Python code also runs while an interpreter starts and while it closes: `Close` waits for the threads that the code left behind, and runs the functions that it registered with `atexit`, however long they take. `NewWithContext(ctx, opts)` and `CloseContext(ctx)` put a limit on that:

```go
ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
defer cancel()
interp.CloseContext(ctx) // closes the interpreter in any case; an error says that code was interrupted
```

## Step budgets

`Options.MaxSteps` limits how many *steps* each `Run` may take. A step is roughly one loop iteration or one function call. Unlike a timeout, the count does not depend on the machine or its load: the same program stops at the same place every time. That makes budgets fair, and tests repeatable.

```go
err := interp.Exec(ctx, "while True: pass")
errors.Is(err, orochi.ErrMaxSteps) // true
```

Inside a `Run`, `t.Steps()` tells how many steps were taken so far, and `t.SetMaxSteps(n)` changes the budget.

A budget costs little speed: the programs of orochi's benchmarks take about 1.5% more instructions with one than without.

## Memory

```go
orochi.SetMemoryLimit(512 << 20) // 512 MiB
```

Past the limit, Python code gets `MemoryError` where it would otherwise exhaust memory:

```python
x = bytearray(1 << 32)   # MemoryError
```

!!! warning "The memory limit is for the whole process"
    `SetMemoryLimit` counts all the memory of your Go process, and every interpreter in it shares the limit. One runaway script can therefore make code in other interpreters fail with `MemoryError` too. To limit tasks one by one, run them in separate processes.

## The sandbox

`Options.Sandbox` is an allow-list, like Deno's `--allow-read`, `--allow-write`, `--allow-net` and `--allow-run`. Anything not listed is refused with `PermissionError`.

| Field | Allows |
|---|---|
| `Read` | Reading these files and directories, with everything below them |
| `Write` | Reading and writing them. Where entries overlap, the longest path decides. |
| `Net` | Connecting to these hosts: `"host"`, `"host:port"`, `"*.example.com"`, IP addresses, CIDR ranges |
| `Exec` | Starting subprocesses. A child process is outside the sandbox. |
| `FDs` | Using these file descriptors of your process, such as a pipe to the host |

Details worth knowing:

- **Paths are checked safely.** Symbolic links are resolved, as Go's `os.Root` resolves them, so a link cannot lead out of an allowed directory.
- **Names lead only to public addresses.** A name in `Net` allows the addresses it resolves to only when they are global, as Python's `ipaddress` says. An address of the loopback interface or of a private or link-local network, such as the metadata service of a cloud at 169.254.169.254, needs an entry of its own, such as `"127.0.0.1:8080"` or `"10.0.0.0/8"`. So a name cannot lead the code to a local service.
- **Descriptors are private.** The code can use only the descriptors that it opened itself, its standard streams, and those in `FDs`. To the code, every other descriptor of your process is closed.
- **Process-wide changes are refused**, even with every other permission. Examples: signals to other processes, changing user ids, resource limits or the working directory.
- **What is checked:** everything in orochi that reaches the operating system: files and directories, sockets and name lookups, TLS certificate files, SQLite databases and subprocesses.
- **Certificates on macOS.** Code with an entry in `Net` can ask the system, through [truststore](packages.md#compiled-packages-that-work), whether it trusts a certificate. The answer tells which certificate authorities the user of the computer has added to the keychain. The system fetches nothing for such a question, since the certificate would name the address, and the check for revoked certificates is refused for the same reason.
- **Platforms:** macOS and Linux. On Windows, `New` refuses a sandbox rather than run without one.

## The sandbox of the command

`orochi --sandbox` and the `--allow-` flags put a whole program in the sandbox, without a line of Go. [The orochi command](command.md#run-a-program-in-a-sandbox) describes the flags. They are meant for a program that you trust and packages that you cannot all read. [`orochi.bundle`](bundle.md#a-program-with-its-permissions) and [`orochi-compile`](compile.md#a-program-with-its-permissions) build them into an executable.

| A malicious package tries to | In the sandbox |
|---|---|
| Read `~/.ssh`, a `.env` file or a cloud's credential files | Refused, unless a flag allows the path |
| Read a secret in the environment | It sees only the variables that `--allow-env` names |
| Send data to a host of its own | Refused, unless `--allow-net` allows the host |
| Ask the cloud's metadata service for credentials | Refused, unless `--allow-net` names its address |
| Start a program, or change your shell's files | Refused, unless a flag allows it |
| Type a command into your terminal for the shell to run | Always refused |
| Read what the program itself can read, and send it to a host that the program may reach | **Not prevented** |
| Change what the program does, or its answers | **Not prevented** |

So the packages of a program share its permissions: give a program few hosts, and the secrets that it needs only. [A malicious package](malicious-package.md) tries all this in a web application, with one command that you can run yourself.

Two rules differ from those of `Options.Sandbox`, since the process belongs to the program and not to a host:

- The program can handle its own signals, change its working directory to one that it may list, and end the process.
- A full name with a port in `--allow-net` may lead to an address in a private network.

What the operating system does not check, so that only orochi's own checks hold there:

- **The hosts.** With any `--allow-net`, the kernel lets the process reach every host. With `--allow-exec` too, a program that yours starts, such as `curl`, can therefore reach any host.
- **On Linux, the files beside the program.** Landlock has no rule by the name of a file. A program that yours starts with `--allow-exec` can read a `.env` file beside the script.
- **On Linux, the attributes of files.** A program that yours starts with `--allow-exec` cannot read, write or remove a file that no flag allows, but Landlock does not keep it from seeing that the file is there, or from changing its mode (`chmod`) and its times.

## Audit hooks

`Options.Audit` is called for every audit event ([PEP 578](https://peps.python.org/pep-0578/)) that the code raises: `open`, `import`, `exec`, `socket.connect`, `subprocess.Popen` and many more. Return an error to refuse the operation:

```go
Audit: func(t *orochi.Thread, event string, args []orochi.Object) error {
	if event == "socket.gethostbyname" {
		return errors.New("no DNS lookups here") // raised as RuntimeError
	}
	return nil
},
```

Python code cannot remove this hook.

## What these controls do not cover

Know the limits before you rely on them:

- **Your Go functions.** The sandbox checks orochi's own code. A host function that you give to Python can do anything that Go can, so check its arguments yourself. When it opens files or connections that the code names, [`Thread.Permissions`](extensions.md#files-and-connections-in-a-sandbox) opens them as the sandbox allows.
- **Amounts of resources.** The sandbox decides *which* files and hosts, not *how much*: disk space, the number of connections or threads.
- **The depth of the stack.** Code that recurses too deeply gets `RecursionError`, in Python functions and in built-in ones, before Go's stack is full. You cannot set a lower limit yet: that is on the [roadmap](../project/roadmap.md).
- **Windows** has no sandbox yet.

!!! tip "For code that may be hostile"
    Use these controls, and also run the code in a process of its own, under the operating system's limits: a container, a separate user, `ulimit`. orochi makes the inside safe and predictable, and the process boundary contains the rest.

    An [`Executor`](agents.md) with the `ChildProcess` backend does part of this for you: it confines its child process to the sandbox with the operating system (Landlock and seccomp on Linux, a Seatbelt profile on macOS), so that a bug in orochi's own checks is contained by the kernel, and the programs that the code starts are confined too. Where the system cannot do it, `NewExecutor` fails rather than run without. The kernel does not filter the hosts of `Net`: any `Net` entry lets the child reach every host as far as the kernel is concerned.

The [Go API reference](../go-api.md) has the exact rules of each control.
