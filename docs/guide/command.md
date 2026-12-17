# The orochi command

`orochi` is a drop-in for the `python3` command: same options, same behavior, same interactive prompt.

```text
orochi [option] ... [-c cmd | -m mod | file | -] [arg] ...
```

## Everyday use

| You want to | Run |
|---|---|
| Run a script with arguments | `orochi script.py arg1 arg2` |
| Run one line | `orochi -c 'print(2 ** 100)'` |
| Run a module | `orochi -m http.server 8000` |
| Read the program from standard input | `echo 'print(1)' \| orochi -` |
| Open the interactive prompt | `orochi` |
| Run a script, then stay in the prompt | `orochi -i script.py` |
| Check the version | `orochi -V` |

## Options

orochi supports these options of CPython's `python3`. `orochi --help` describes them.

| Option | Meaning |
|---|---|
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
| `--help-env`, `--help-all` | Describe the environment variables, or everything |

## The interactive prompt

The prompt is CPython 3.14's own, translated: colored output, multi-line editing, tab completion, paste mode (++f3++), and history in `~/.python_history` (or in the file that `PYTHON_HISTORY` names).

`PYTHON_BASIC_REPL=1` gives the simple prompt, which reads plain lines.

## Environment variables

orochi reads the same `PYTHON*` variables that CPython does, such as `PYTHONPATH`, `PYTHONDONTWRITEBYTECODE` and `PYTHONHASHSEED`. Three more are specific to the command:

| Variable | Effect |
|---|---|
| `GOGC` | How often Go's garbage collector runs. The command uses `500` unless you set it. Lower values use less memory and run a little slower. |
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
