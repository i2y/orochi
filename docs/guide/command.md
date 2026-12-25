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

One option is orochi's own: `orochi --mcp`, alone or with flags of its own after it, serves Python to MCP clients. [Use from MCP clients](mcp.md) describes it.

## The interactive prompt

Run `orochi` with no arguments to start the interactive prompt (the REPL). It is CPython 3.15's own prompt (the package `_pyrepl` of its library), so it looks and works the same:

```pycon
$ orochi
Python 3.15.3 (orochi v0.16.0) [Go go1.27.5] on darwin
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
