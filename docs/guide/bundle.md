# One executable of a program

`orochi.bundle` puts a Python program, its packages and orochi into one file. The file runs on a computer that has neither Python nor orochi nor the packages. Making it takes about a quarter of a second, and needs nothing but the `orochi` command: no Go, no compiler. [`pip install orochi-sandbox`](#with-pip-without-go) is enough.

The executable does what `orochi SCRIPT` does, at the same speed. A program that computes much runs faster when [`orochi-compile`](compile.md) translates it to Go: [which of the two](#orochibundle-or-orochi-compile).

## Make it

```python title="greet.py"
import sys

for name in sys.argv[1:] or ["world"]:
    print(f"Hello, {name}!")
```

```console
$ orochi -m orochi.bundle -o greet greet.py
orochi.bundle: embedded 1 .py files under /work/greet, 80 bytes
orochi.bundle: wrote /work/greet/greet, 78406290 bytes
$ ./greet Ada Grace
Hello, Ada!
Hello, Grace!
```

The command line of the executable is the program's: `./greet --help` gives `--help` to the program. Arguments that stand after the script go into the executable, in front of those that it is started with. After `orochi -m orochi.bundle -o greet greet.py Ada`, `./greet Grace` greets both.

The options of `orochi.bundle` stand before the script. What follows belongs to the program.

## A web server

`-m` takes a module in place of a script, as the option of the `orochi` command does. The module can be a program of a package, or [`orochi.serve`](web.md) with your application:

```console
$ orochi -m venv .venv
$ .venv/bin/pip install --only-binary pydantic-core fastapi
$ .venv/bin/orochi -m orochi.bundle -o server -m orochi.serve main:app
orochi.bundle: embedded 1 .py files under /work/shop, 370 bytes
orochi.bundle: embedded 353 files of packages under /work/shop/.venv/lib/python3.15/site-packages, 4650282 bytes
orochi.bundle: wrote /work/shop/server, 85882530 bytes
$ ./server --port 8080
2026/12/31 12:13:08 orochi.serve: main:app runs in 1 interpreter at http://127.0.0.1:8080 (Ctrl-C ends it)
```

Copy `server` to the machine that serves. One for Linux, made there or with [`--runtime`](#another-system), also runs in an empty container image:

```dockerfile
FROM scratch
COPY server /server
ENTRYPOINT ["/server", "--host", "0.0.0.0"]
```

An application that calls HTTPS services needs the certificates of the authorities in the image too, such as Debian's file `/etc/ssl/certs/ca-certificates.crt`.

## With pip, without Go

`pip` installs the `orochi` command too, on macOS with Apple silicon and on Linux. `orochi.bundle` needs nothing else:

```console
$ pip install orochi-sandbox
$ orochi -m venv env
$ env/bin/pip install --only-binary pydantic-core fastapi
$ env/bin/orochi -m orochi.bundle -o server -m orochi.serve main:app
```

The program's packages go into an environment that `orochi` makes, here `env`. Packages installed beside `orochi-sandbox` belong to CPython, and `orochi.bundle` does not see them. A program without packages needs no environment: `orochi -m orochi.bundle -o greet greet.py`.

This command has no symbol table, so its executables are about 18 MB smaller: about 60 MB and the packages.

With [uv](https://docs.astral.sh/uv/), `uvx --from orochi-sandbox orochi -m orochi.bundle -o greet greet.py` needs no installation. An environment links to the `orochi` that made it, and `uvx` keeps that one in its cache. So make environments with an installed command: `uv tool install orochi-sandbox`.

## What goes in

- **The program's Python files**: every `.py` file in the directory of the script and below it. With `-m`, it is the current directory. Directories whose names start with a dot, `__pycache__` and virtual environments are left out.
- **The packages of the virtual environment** whose `python` or `orochi` runs `orochi.bundle`: all but pip, whether the program imports them or not. An environment of its own, without test tools, keeps the executable small.
- **Other packages**, with `--path`: a folder in which packages are installed, such as one of `pip install --target`.
- **Data files**, with `--data`: a file, a folder or a pattern below the program's directory. Nothing else goes in, and so no file with passwords either.

```
.venv/bin/orochi -m orochi.bundle -o server --data templates --data 'static/*.css' -m orochi.serve main:app
```

The program finds its files where it finds them without the executable: `open(Path(__file__).parent / "templates" / "index.html")` works. The files can be read, not written. They exist only inside the executable, whose path is `sys.path[0]`; [`importlib.resources.as_file`](https://docs.python.org/3/library/importlib.resources.html#importlib.resources.as_file) gives a real file to code that needs one.

Extension modules (`.so`) are left out, since orochi cannot load them, and `orochi.bundle` names them. The [compiled packages that orochi has built in](packages.md#compiled-packages-that-work) work, such as Pydantic's core. Extension modules that are [written in Go](extensions.md) are a part of the `orochi` command that `orochi-build` makes. Run `orochi.bundle` with that command, and the executable has them too.

Packages that are installed in place (editable) are links to another folder, which are not followed. Give that folder with `--path`.

## Options

| Option | What it does |
|---|---|
| `-o FILE`, `--output FILE` | The executable to write. An existing file is replaced, also while it runs. |
| `-m MODULE` | Runs a module, as `orochi -m MODULE` does. |
| `--path DIR` | Puts the packages of a folder in. |
| `--data PATH` | Puts files of the program's directory in that are not Python. |
| `--runtime FILE` | Takes another `orochi` command, for [another system](#another-system). |
| `--sandbox`, `--allow-...` | Runs the program in a sandbox: [permissions](#a-program-with-its-permissions). |
| `-q`, `--quiet` | Writes nothing but errors. |

`--path`, `--data` and the `--allow-` options with a value can be repeated.

## A program with its permissions

The [sandbox options of the `orochi` command](command.md#run-a-program-in-a-sandbox) become a part of the executable:

```
.venv/bin/orochi -m orochi.bundle -o server --data templates \
    --allow-net 127.0.0.1:8000 --allow-net db:5432 --allow-env DATABASE_URL \
    -m orochi.serve main:app
```

`./server` then always runs in the sandbox, and its command line cannot change that. It can read its own files without an option. Paths belong to the computer that runs the program: a relative one starts at the directory in which the program is started. The rest is as for [`orochi-compile`](compile.md#a-program-with-its-permissions), whose flags have one dash.

`orochi.bundle` itself does not run in the sandbox.

## Another system

The executable is a copy of the `orochi` command that runs `orochi.bundle`, so it runs on the same system. `--runtime` takes the command for another one, macOS or Linux, on arm64 or amd64. It must be of the same version:

```console
$ orochi -VV
Python 3.15.3 (orochi v0.24.0) [Go go1.27.5]
$ GOOS=linux GOARCH=amd64 go install github.com/i2y/orochi/cmd/orochi@v0.24.0
$ orochi -m orochi.bundle --runtime ~/go/bin/linux_amd64/orochi -o server -m orochi.serve main:app
```

Without Go, take the command out of the Python package for that system, whose file is a zip archive:

```console
$ pip download --no-deps --only-binary :all: --platform manylinux2014_x86_64 \
    -d ~/orochi-linux 'orochi-sandbox==0.24.0.*'
$ python3 -m zipfile -e ~/orochi-linux/*.whl ~/orochi-linux
$ env/bin/orochi -m orochi.bundle --runtime ~/orochi-linux/orochi_sandbox/bin/orochi \
    -o server -m orochi.serve main:app
```

The platform for Linux on arm64 is `manylinux2014_aarch64`, and that for macOS `macosx_13_0_arm64`.

The packages are those of the environment on your computer. A package that only the other system needs is not among them unless you add it.

## orochi.bundle or orochi-compile

| | `orochi.bundle` | [`orochi-compile`](compile.md) |
|---|---|---|
| Makes one executable, with packages, data files and permissions | yes | yes |
| Time to make it | 0.04 s for a script, 0.2 s with FastAPI | seconds to minutes, as Go's compiler runs |
| Needs | the `orochi` command, from Go or pip | Go |
| The program's functions run | in the interpreter | as compiled Go code, [five times as fast as CPython](compile.md#speed) on average in small programs that compute |
| Starts with | a script or a module | a script |

Take `orochi.bundle` for tools, web applications and all programs that wait for files, databases and the network more than they compute, and while you develop. Take `orochi-compile` for programs whose own functions take the time.

## Limits

- **The file is large**: it holds orochi and the standard library, 78 MB on macOS for arm64. With the `orochi` command [from pip](#with-pip-without-go), or one that was [built without the symbol table](../start/install.md#make-the-binary-smaller), it has about 60 MB.
- **`sys.executable` is the program, not a Python interpreter.** `subprocess.run([sys.executable, __file__, "--worker"])` runs the program again with the argument `--worker`, and `[sys.executable, *sys.argv]` with the same arguments. `[sys.executable, "-c", code]` ends with a message. `multiprocessing` works with the `spawn` start method. [The limits of `orochi-compile`](compile.md#limits) say more.
- **Every `.py` file below the program's directory goes in.** Keep the program in a directory of its own, not in your home directory.
- **On Linux, `strip` removes the program.** The executable then ends with a message.
- **On macOS, the signature is made on your computer** (ad hoc), as that of every program that Go builds. To give the executable to others, sign it with your certificate: `codesign -f -s "Developer ID Application: ..." server`.
- **Windows** is not supported yet.
