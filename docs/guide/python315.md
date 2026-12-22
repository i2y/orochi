# Python 3.15

orochi follows CPython 3.15.3. This page shows what Python 3.15 adds to the programs that you run in orochi, and what to check if you come from a version of orochi that followed Python 3.14. CPython's own list has every change: [What's new in Python 3.15](https://docs.python.org/3.15/whatsnew/3.15.html).

## Lazy imports

An import that starts with `lazy` loads the module when the program first uses the name:

```python
lazy import json
lazy from decimal import Decimal

def total(body):
    return sum(Decimal(x) for x in json.loads(body))   # loaded here, on the first call
```

A program that imports a lot and uses a part of it starts faster. You can try this on code that you do not want to change, because an option makes every import at the top level of a module lazy:

```console
$ orochi -c 'import sys, argparse, asyncio, json, urllib.request; print(len(sys.modules))'
204
$ orochi -X lazy_imports=all -c 'import sys, argparse, asyncio, json, urllib.request; print(len(sys.modules))'
33
```

Two things to know:

- `lazy` is allowed at the top level of a module only, not in functions, classes or `try` blocks.
- If the module does not exist, the error comes at the first use of the name, not at the import.

## New built-in types

`frozendict` is a dictionary that cannot change. If its values are hashable, it can be a key of another dictionary or an argument of a function with `functools.cache`:

```pycon
>>> small = frozendict(cpu=2, memory="512M")
>>> small["cpu"] = 4
Traceback (most recent call last):
  ...
TypeError: 'frozendict' object does not support item assignment
>>> small | {"cpu": 4}
frozendict({'cpu': 4, 'memory': '512M'})
>>> {small: "the small machine"}[frozendict(memory="512M", cpu=2)]
'the small machine'
```

`json`, `pickle` and `copy` accept it, and so does the Go API: [`ToGo`](../go-api.md) turns a `frozendict` into a map or a struct, as it does with a `dict`.

`sentinel` makes a unique value for "no argument given", with a readable name:

```pycon
>>> MISSING = sentinel("MISSING")
>>> def get(key, default=MISSING): ...
...
>>> MISSING
MISSING
```

## Unpacking in comprehensions

`*` and `**` work inside comprehensions, so flattening needs no second loop:

```pycon
>>> parts = [[1, 2], [3], []]
>>> [*p for p in parts]
[1, 2, 3]
>>> {**d for d in ({"a": 1}, {"b": 2})}
{'a': 1, 'b': 2}
```

## UTF-8 everywhere

`open()`, the standard streams and file names use UTF-8, whatever the locale of the machine says. Pass `encoding="locale"` where you need the locale's encoding, or start `orochi` with `-X utf8=0` for the old behavior.

## Modules that orochi did not have before

These parts of the standard library are new in orochi with this version:

| Module | What it does |
|---|---|
| `compression.zstd` | Reads and writes Zstandard. `tarfile`, `zipfile` and `shutil` use it for `.tar.zst` files and for the entries of ZIP files |
| `cProfile`, with the new name `profiling.tracing` | Shows where a program spends its time |
| `locale` | `locale.setlocale` and the formats that follow it: all locales of the system on macOS, the C locale on Linux |
| `syslog` | Writes to the log of the system |
| `dbm.ndbm` | Opens the database files of macOS's `ndbm` |

`compression.zstd` gives the same bytes as CPython with version 1.6.0 of the zstd library, at every level:

```python
import shutil
from compression import zstd

log = b"GET /index.html 200\n" * 10_000
print(len(log), len(zstd.compress(log)))      # 200000 52

shutil.make_archive("backup", "zstdtar", "logs")   # writes backup.tar.zst
```

To profile a program, start it with the profiler and sort the functions by the time that they took:

```console
$ orochi -m profiling.tracing -s cumtime app.py
```

`tracemalloc` can be imported now, so programs that only ask whether it is active work. `tracemalloc.start()` raises `NotImplementedError`, because the Go runtime allocates orochi's objects and does not know the Python line that asked for them.

## What orochi leaves out

- `profiling.sampling`, the new sampling profiler, reads the memory of a running CPython process, which orochi's processes do not resemble. `sys.remote_exec`, which runs code in another process, is off for the same reason.
- The JIT, the free-threaded build and the stable ABI for C extensions are parts of CPython's own implementation. For parallel work, use [several interpreters](parallel.md).

## Coming from Python 3.14

- **You can stay on 3.14 for now.** The version of orochi in your `go.mod` picks the version of Python. The releases that follow 3.14 get fixes for crashes, wrong results and security problems until CPython 3.16 comes out, planned for October 2027.
- **Look at what is gone.** Python 3.15 removes some functions that were deprecated for years. CPython lists them under [Removed](https://docs.python.org/3.15/whatsnew/3.15.html#removed), with advice for each under [Porting to Python 3.15](https://docs.python.org/3.15/whatsnew/3.15.html#porting-to-python-3-15). To find the uses in your code, run its tests on the 3.14 version with `-W error::DeprecationWarning`.
- **Nothing to clean up.** Compiled files of the two versions have different names, so both can use the same directories.
- **The Go API is the same.**
