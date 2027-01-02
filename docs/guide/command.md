# The orochi command

`orochi` is used like the `python3` command: it takes the same options and has the same interactive prompt.

```text
orochi [option] ... [-c cmd | -m mod | file | -] [arg] ...
```

## Everyday use

| You want to | Run |
|---|---|
| Run a script with arguments | `orochi script.py arg1 arg2` |
| Run one line | `orochi -c 'print(2 ** 100)'` |
| Run a module | `orochi -m http.server 8000` |
| Serve a [web application](web.md) | `orochi -m orochi.serve main:app` |
| Run a program that gets no file, host or secret unless you allow it | `orochi --sandbox script.py` |
| Read the program from standard input | `echo 'print(1)' \| orochi -` |
| Open the interactive prompt | `orochi` |
| Run a script, then stay in the prompt | `orochi -i script.py` |
| Check the version of Python | `orochi -V` |
| Check the version of orochi too | `orochi -VV` |

## Options

orochi supports these options of CPython's `python3`. `orochi --help` describes them.

| Option | Meaning |
|---|---|
| `-h`, `--help` | List the options |
| `-V`, `-VV` | Print the version of Python, or of orochi too |
| `-c cmd` | Run the code in `cmd` |
| `-m mod` | Run a module as a script |
| `-i` | Open the prompt after running the script |
| `-I` | Isolated mode: ignore `PYTHON*` variables and the user's site-packages |
| `-E` | Ignore `PYTHON*` environment variables |
| `-s` | Do not add the user's site-packages to `sys.path` |
| `-S` | Do not import `site` at start-up |
| `-P` | Do not put the script's directory on `sys.path` |
| `-B` | Do not write `.pyc` files |
| `-O`, `-OO` | Remove `assert` statements, and with `-OO` docstrings as well |
| `-u` | Unbuffered standard output and error |
| `-v` | Print a message for each import |
| `-W arg` | Warning control, as in `-W error` |
| `-X opt` | Implementation options; `--help-xoptions` lists them |
| `-b`, `-bb` | Warn about, or raise errors on, `bytes` compared with `str` |
| `-q` | No version banner in the prompt |
| `-x` | Skip the first line of the source |
| `--check-hash-based-pycs` | How to check hash-based `.pyc` files |
| `--help-env`, `--help-xoptions`, `--help-all` | Describe the environment variables, the `-X` options, or everything |

Some options are orochi's own:

- `orochi --mcp`, alone or with flags of its own after it, serves Python to MCP clients. [Use from MCP clients](mcp.md) describes it.
- `--sandbox` and the `--allow-` flags run the program in a sandbox, as the next section says.

## Run a program in a sandbox

A program runs with your rights, and so does every package that it imports. If one release of one of them is malicious, it can read your SSH keys and the passwords in the environment, and send them away. With `--sandbox`, the program and its packages get only what you allow:

```bash
orochi --allow-net api.example.com:443 --allow-env API_KEY --allow-write ./out report.py --month 5
```

| Flag | Allows |
|---|---|
| `--sandbox` | Nothing more than what every program gets (below) |
| `--allow-read PATH` | Reading the file or the directory tree `PATH` |
| `--allow-write PATH` | Reading and writing `PATH` |
| `--allow-net HOST[:PORT]` | Connecting to the host, or serving at the address: a name, `*.example.com`, an address or a CIDR range |
| `--allow-env NAME` | Seeing the environment variable `NAME`, or with `NAME*` all that start so |
| `--allow-exec` | Starting other programs |

Each `--allow-` flag turns the sandbox on, and those with a value can be repeated. A path must exist. The flags stand before the script, `-m` or `-c`; what comes after belongs to the program.

What is not allowed raises `PermissionError`. With `--sandbox-log`, orochi also writes each refusal to standard error, with the flag that would allow it:

```text
orochi: sandbox: refused to read /srv/app/.env; allow it with --allow-read /srv/app/.env
```

The log leaves out reads of the directories above your program and above the paths that you allow. Python asks about them when it resolves a path or makes a directory, and the program seldom needs them.

**What every program gets.** You need no flag for these:

- its own modules: the `.py` and `.pyc` files in the directory of the script and in those of `PYTHONPATH`. It can list these directories, but not read their other files: a `.env` file, a template or a data file needs `--allow-read`;
- the standard library and the installed packages, with all their files;
- the variables that say where it runs, such as `PATH`, `HOME`, `LANG`, `TERM`, `TZ` and `PYTHON*`. The others are not in the environment of the process at all;
- its terminal, its own signals and its working directory.

`multiprocessing` needs `--allow-exec`, and on Linux also `--allow-write /tmp`, or what `TMPDIR` names, for the files of its locks.

A directory that holds your home directory is never opened for its modules. A script that lies in your home directory itself can therefore run, but needs `--allow-read` for the modules beside it.

**A web application:**

```bash
orochi --allow-net 127.0.0.1:8000 --allow-net db:5432 --allow-env DATABASE_URL -m orochi.serve main:app
```

The first flag is the address that the server listens at. All interpreters of [`orochi.serve`](web.md) are in the sandbox. uvicorn works in the same way.

A name with a port, such as `db:5432`, may lead to an address in a private network, as it does between containers, and `localhost:5432` to your own machine. A name without a port and one with `*` lead to public addresses only. No name leads to a link-local address, where the clouds have the service that gives out credentials.

With `--certfile` and `--keyfile`, the server gets the certificate and its key, and no Python code can read the key. A program that calls `orochi.serve.run` itself needs `--allow-read` for the two files, and its packages can then read the key too.

`orochi.install`, `orochi.sync` and `orochi.bundle` do not run in the sandbox.

**Two checks.** orochi checks each operation, from before the first line of any package runs: the code in `.pth` files is in the sandbox too. The operating system then confines the process as well (Landlock and seccomp on Linux, a Seatbelt profile on macOS). Where it cannot, as in a container without Landlock, orochi stops with an error. `--confine none` runs the program with orochi's own checks alone. They do not see what the Go code of an extension module does: it can then open any file that you can, unless it [asks for the permissions](extensions.md#files-and-connections-in-a-sandbox) of the Python code.

[Running untrusted code](safety.md#the-sandbox-of-the-command) says what the sandbox does not protect, and [A malicious package](malicious-package.md) shows it at work. It works on macOS and Linux.

[`orochi.bundle`](bundle.md#a-program-with-its-permissions) takes the same flags, and makes an executable of the program that always runs with these permissions. So does [`orochi-compile`](compile.md#a-program-with-its-permissions).

## The interactive prompt

Run `orochi` with no arguments to start the interactive prompt (the REPL). It is CPython 3.15's own prompt (the package `_pyrepl` of its library), so it looks and works the same:

```pycon
$ orochi
Python 3.15.3 (orochi v0.25.0) [Go go1.27.5] on darwin
Type "help", "copyright", "credits" or "license" for more information.
>>> def double(x):
...     return x * 2
...
>>> double(21)
42
>>> exit
```

What it does for you:

- **Colors.** Keywords, strings and numbers are colored as you type, and so are the prompts and the tracebacks.
- **Blocks.** After a line that ends with `:`, the next line is indented for you. An empty line ends the block and runs it. ++arrow-up++ brings a whole block back, to edit and run again.
- **Completion.** ++tab++ completes names, attributes, and the modules in an `import` statement.
- **History.** What you type is saved in `~/.python_history`, or in the file that `PYTHON_HISTORY` names, and comes back in the next session.
- **Commands.** `exit`, `quit`, `help` and `clear` work without parentheses.

### Keys

| Key | What it does |
|---|---|
| ++enter++ | Run the entry, or start a new line inside a block |
| ++tab++ | Complete a name, an attribute or a module |
| ++arrow-up++ ++arrow-down++ | The previous and the next entries of the history |
| ++ctrl+r++ | Search the history as you type. ++enter++ ends the search with the entry it found, and ++enter++ again runs it |
| ++f1++ | Python's help. `q` goes back to the prompt |
| ++f2++ | The history without prompts or output, to copy code from. `q` closes it |
| ++f3++ | Paste mode: a pasted block keeps its own indentation. ++f3++ again ends it, and ++enter++ runs the block |
| ++ctrl+c++ | Drop the current entry, or stop the code that is running |
| ++ctrl+d++ | Leave the prompt (on an empty line) |
| ++ctrl+l++ | Clear the screen |

In terminals that support bracketed paste, which most do, a pasted block keeps its indentation without ++f3++.

### Options and settings

| You want to | Use |
|---|---|
| Run a script, then stay in the prompt with its variables | `orochi -i script.py` |
| Start without the banner | `orochi -q` |
| Run a file of your own each time the prompt starts | `PYTHONSTARTUP=~/.pythonrc.py orochi` |
| Turn the colors off | `NO_COLOR=1` or `PYTHON_COLORS=0` |
| Use the simple prompt, which reads plain lines | `PYTHON_BASIC_REPL=1` |

## Environment variables

orochi reads the same `PYTHON*` variables that CPython does, such as `PYTHONPATH`, `PYTHONDONTWRITEBYTECODE` and `PYTHONHASHSEED`. Three more are specific to the command:

| Variable | Effect |
|---|---|
| `GOGC` | How often Go's garbage collector runs: how much the program may allocate before the next run, in percent of its live data. Unless you set it, the command chooses a value between 50 and 500 after each run, by the size of the data and by how fast the program allocates. A lower value of your own uses less memory and runs a little slower. |
| `OROCHI_CPUPROFILE=file` | Write a Go CPU profile of the run to `file` |
| `OROCHI_CPUPROFILE_HZ` | The sampling rate of that profile |

## Files that orochi writes

The compiled bytecode of the standard library is cached in your user cache directory, under `orochi`:

- `~/Library/Caches/orochi` on macOS;
- `~/.cache/orochi` on Linux.

It is safe to delete. Your own modules get `__pycache__` directories, as with CPython.

## Exit status

The exit status is the same as with `python3`:

- 0 on success;
- 1 for an uncaught exception;
- the value given to `sys.exit(n)`;
- 2 for a command-line error.

A program that `KeyboardInterrupt` ends (++ctrl+c++) ends by SIGINT, as `python3` does.
