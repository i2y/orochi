# Packages and tools

orochi runs **pure-Python packages**: those whose wheels are `py3-none-any`, as many packages on PyPI are. It cannot load C extensions, so NumPy, pandas, lxml and the like do not import:

```pycon
>>> import pandas
Traceback (most recent call last):
  File "<python-input-0>", line 1, in <module>
    import pandas
ModuleNotFoundError: No module named 'pandas'
```

A few compiled packages work all the same, because orochi [has them built in](#compiled-packages-that-work): Pydantic's core, asyncpg, greenlet, rpds-py and a part of cryptography. You can also [write extension modules in Go](extensions.md).

## A virtual environment with pip

```console
$ orochi -m venv .venv
$ .venv/bin/pip install requests rich
$ .venv/bin/python -c 'import requests; print(requests.__version__)'
```

`orochi -m venv` puts pip into the environment, from the copy of pip that the standard library carries. The environment has no `activate` scripts. Run its programs by their path, as above, or make the environment with uv or virtualenv, which write those scripts:

```console
$ uv venv --python "$(command -v orochi)" .venv
$ .venv/bin/python -m ensurepip --default-pip
```

pip installs, builds and uninstalls as usual: `pip install -e .` and `pip wheel` work with setuptools and hatchling.

On macOS, the system checks the certificates of PyPI for pip, with the certificate authorities of your keychain, as it does with CPython.

??? note "Environment markers"
    `implementation_name` is `orochi`, while `platform_python_implementation` is `CPython`, as `platform.python_implementation()` returns.

## Pydantic and FastAPI

Pydantic's core, `pydantic-core`, is written in Rust, and orochi cannot load it. orochi brings its own, translated to Go, as a part of the executable, and pip sees it as installed:

```console
$ .venv/bin/pip install --only-binary pydantic-core fastapi
```

It is pydantic-core 2.50.5, the version that Pydantic 2.14.4 needs. The option `--only-binary pydantic-core` makes pip choose the newest Pydantic that fits it. Without the option, pip takes a newer Pydantic as soon as there is one, tries to build its core from source, and stops with an error.

- `pip install --target DIR` and `--force-reinstall` do not see the built-in package and stop with an error.
- `orochi.install` accepts a lock file with `pydantic-core==2.50.5`. For another version it stops and names the one that it has.
- A `pydantic_core` 2.50.5 that is installed for CPython in a directory of `sys.path` works too: orochi takes its Python files, and its own Go code in place of the compiled module.
- In a Go program, the import `_ "github.com/i2y/orochi/pydantic"` adds the package to the interpreters.

[Web applications](web.md) shows how to serve FastAPI applications.

## Compiled packages that work

These packages have compiled parts that orochi cannot load. It has the parts built in instead, translated to Go, and the packages' Python files with them. So `import` works without an installation, and pip sees the packages as installed:

| Package | Version | What it is for | Import in a Go program |
|---|---|---|---|
| `pydantic-core` | 2.50.5 | [Pydantic and FastAPI](#pydantic-and-fastapi) | `github.com/i2y/orochi/pydantic` |
| `asyncpg` | 0.32.0 | [PostgreSQL](databases.md#postgresql) with asyncio | `github.com/i2y/orochi/asyncpg` |
| `greenlet` | 3.5.6 | [SQLAlchemy](databases.md#sqlalchemy) with asyncio | `github.com/i2y/orochi/greenlet` |
| `cryptography` | 46.0.3, in part | Logins of the [MySQL](databases.md#mysql) drivers, RSA signatures of PyJWT, AES-GCM | `github.com/i2y/orochi/cryptography` |
| `rpds-py` | 2026.12.2 | jsonschema and referencing | `github.com/i2y/orochi/rpds` |

- The `orochi` command has all of them. A Go program that embeds orochi has those that it imports, as `_ "github.com/i2y/orochi/asyncpg"`.
- An executable of [orochi.bundle](bundle.md) has them all. [orochi-compile](compile.md) puts one into a binary when a file of the program imports it, or when a folder of `-path` has it. A program that names a driver only in the URL of a database (`postgresql+asyncpg://`) and has no such folder needs an `import asyncpg`.
- **cryptography** has the hashes, HMAC, HKDF, AES-GCM (the class `AESGCM`) and RSA (keys, signatures, encryption). Everything else raises `UnsupportedAlgorithm`, and `cryptography.x509` cannot be imported. RSA keys of fewer than 1024 bits do not work, and loading a private key does not check that its two factors are primes: load keys only from where you trust them.
- **asyncpg** works in full, but for Kerberos (`gsslib`), which needs the package `gssapi`.
- **greenlet** works in full. gevent does not run, because it is a C extension itself.
- **rpds-py**, whose module is `rpds`, works in full. The entries of its maps and sets come in another order than elsewhere, which rpds-py does not define.
- **MCP SDK.** Servers and clients that are written with the official Python SDK of the Model Context Protocol run: `pip install mcp` (tested with 2.4.1) needs nothing that orochi lacks, as `cryptography`, `rpds-py` and `pydantic-core` are there. Client and server talk over standard input and output, over HTTP or over SSE, with OAuth if the server asks for it. A server that you do not trust can run [in a sandbox](command.md#run-a-program-in-a-sandbox): with `python --sandbox server.py` as its command, it reaches only the files, hosts and variables that you allow. orochi's own server for MCP clients is [another thing](mcp.md).
- **httpx2.** The HTTP client works (tested with 2.18.4), with HTTP/2, proxies, event streams and WebSockets when their packages are installed. On macOS, the system checks the certificates of servers, as with CPython: httpx2 uses truststore for this, which calls the system through `ctypes`, and orochi has that part of truststore built in. Two optional packages do not work: brotli, which has compiled parts, so httpx2 asks servers for gzip, deflate or zstd, and trio, which needs `ctypes`, so `AsyncClient` runs on asyncio only.

## Projects with uv: `orochi.sync`

[uv](https://docs.astral.sh/uv/) manages the dependencies of a project and locks them, and orochi installs them. [Develop a project](../start/project.md) shows all steps, from an empty directory to an executable. In the directory of a project:

```console
$ uv add --no-sync httpx
$ orochi -m orochi.sync
$ uv run --no-sync app.py
```

`orochi -m orochi.sync` does for orochi what `uv sync` does for the interpreters that uv installs packages for:

1. uv brings `uv.lock` up to date.
2. uv makes the environment `.venv` with orochi, if there is none. An environment of another interpreter is left as it is, and the command stops.
3. orochi installs the packages of the lock file that are missing, with the code of [`orochi.install`](#the-built-in-installer-orochiinstall).
4. The project itself is installed, if it is a package: editable, by pip.
5. Packages that the lock file does not have are removed, except pip, setuptools and wheel. If one of the steps before fails, nothing is removed.

`--no-sync` keeps uv from installing, which it does not do for orochi: `uv sync` and `uv pip install` stop with `Unknown implementation: orochi`. With the environment variable `UV_NO_SYNC=1` the option is not needed.

uv locks best with a CPython, which `orochi.sync` finds on the computer. It downloads none. Without one, uv locks with orochi: it resolves the dependencies again each time, and prints a warning that says `Unknown implementation`. `uv add` and `uv remove` print it too when `.venv` is orochi's.

| Option | Meaning |
|---|---|
| `--project DIR` | The project, if it is not the current directory |
| `--locked` | Fail if `uv.lock` is not up to date |
| `--frozen` | Use `uv.lock` as it is |
| `--extra NAME`, `--all-extras` | Install extras of the project |
| `--group NAME`, `--no-group NAME`, `--only-group NAME`, `--all-groups`, `--no-dev` | Choose the dependency groups |
| `--inexact` | Remove nothing |
| `--no-install-project` | Leave out the project itself |
| `--no-editable` | Install a copy of the project |
| `--allow-sdist` | Let pip build packages that have no wheel |
| `--dry-run` | Print the plan only |
| `--offline` | Use only the caches |
| `-v`, `-q` | More output, or only errors |

`UV_PROJECT_ENVIRONMENT` names another environment than `.venv`, and `UV` another uv than the one on `PATH`.

- **Packages that orochi has built in** have one version. If the lock file has another one, `orochi.sync` stops and prints the line for `pyproject.toml` that repairs it. For Pydantic:

    ```toml
    [tool.uv]
    constraint-dependencies = ["pydantic-core==2.50.5"]
    ```

    greenlet and rpds-py need no such line: orochi's takes the place of any version.

- **cffi** cannot run on orochi. `orochi.sync` leaves it out when only cryptography needs it, because orochi's cryptography does not. When another package of the project needs cffi too, the command stops.
- **An editable project** is built again when its `pyproject.toml`, `setup.py` or `setup.cfg` changes. pip downloads what the build needs, from PyPI or the index that pip is configured for, not from those under `[tool.uv]`.
- **Not supported**: members of a workspace, and dependencies on local directories or on repositories. The command stops and names them.

## The built-in installer: `orochi.install`

`orochi.install` installs the packages of a `pylock.toml` lock file ([PEP 751](https://peps.python.org/pep-0751/)). It comes with the `orochi` binary, so it needs neither pip nor a network once its cache has the files. With the locks we timed, it took 27% to 54% of pip's time.

- It picks packages as packaging's `Pylock.select` does: by markers, by the lock's environments, and by this interpreter's wheel tags. `--extras`, `--group` and `--only-group` choose the extras and dependency groups.
- It installs wheels only, and checks the SHA-256 of every file.
- A lock file does not say which package needs which, so it does not leave out cffi as `orochi.sync` does. If only cryptography needs it, export the lock file with `uv export --format pylock.toml --no-emit-package cffi`.
- It downloads several files at once into a cache, so a second install needs no network. `--offline` uses the cache only.
- Installed packages look exactly as if pip had installed them, so `pip list`, `pip check` and `pip uninstall` work afterwards.
- Nothing of a package is in place until all of it is: a failure leaves the packages as they were.

```console
$ orochi -m venv .venv
$ .venv/bin/python -m orochi.install pylock.toml
```

For a project of uv, [`orochi.sync`](#projects-with-uv-orochisync) does this and the steps around it. `uv export --format pylock.toml --no-emit-project -o pylock.toml` writes the lock file on its own, for a computer without uv.

| Option | Meaning |
|---|---|
| `--target DIR` | Install into a directory instead of the environment |
| `--dry-run` | Print the plan only |
| `--offline` | Use only the cache |
| `--cache-dir DIR`, `--no-cache` | Choose the cache, or skip it |
| `--no-compile` | Do not write `.pyc` files |
| `--allow-sdist` | Let the environment's pip build packages that have no wheel |
| `-v`, `-q` | More output, or only errors |

It does not resolve dependencies (the lock file is the list), and it does not install from VCS or from local directories.

## Tools that work

| Tool | How |
|---|---|
| pytest | `.venv/bin/pip install pytest && .venv/bin/pytest`. Assertion rewriting works. |
| ty | `uvx ty check --python .venv` |
| pipx | `pipx install --python "$(command -v orochi)" black` |
| virtualenv | `virtualenv -p "$(command -v orochi)" .venv` |
| nox, tox | Give the path of `orochi` as the Python to use |
| uv | `uv add --no-sync`, `uv lock`, `uv venv` and `uv run --no-sync`, with [`orochi.sync`](#projects-with-uv-orochisync) to install. |
