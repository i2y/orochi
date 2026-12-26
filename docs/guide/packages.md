# Packages and tools

orochi runs **pure-Python packages**: those whose wheels are `py3-none-any`, as many packages on PyPI are. It cannot load C extensions, so NumPy, pandas, lxml and the like do not import:

```pycon
>>> import pandas
Traceback (most recent call last):
  File "<python-input-0>", line 1, in <module>
    import pandas
ModuleNotFoundError: No module named 'pandas'
```

A few compiled packages work all the same, because orochi [has them built in](#compiled-packages-that-work): Pydantic's core, asyncpg, greenlet and a part of cryptography. You can also [write extension modules in Go](extensions.md).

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

??? note "Messages you may see"
    - On macOS, pip prints `Disabling truststore`. truststore needs `ctypes`, which orochi does not have, so pip checks PyPI's certificates with its own bundle instead.
    - In environment markers, `implementation_name` is `orochi`, while `platform_python_implementation` is `CPython`, as `platform.python_implementation()` returns.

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
| `cryptography` | 46.0.3, in part | Logins of the [MySQL](databases.md#mysql) drivers, RSA signatures of PyJWT | `github.com/i2y/orochi/cryptography` |

- The `orochi` command has all of them. A Go program that embeds orochi has those that it imports, as `_ "github.com/i2y/orochi/asyncpg"`.
- [orochi-compile](compile.md) puts one into a binary when a file of the program imports it, or when a folder of `-path` has it. A program that names a driver only in the URL of a database (`postgresql+asyncpg://`) and has no such folder needs an `import asyncpg`.
- **cryptography** has the hashes, HMAC and RSA (keys, signatures, encryption). Everything else raises `UnsupportedAlgorithm`, and `cryptography.x509` cannot be imported. RSA keys of fewer than 1024 bits do not work, and loading a private key does not check that its two factors are primes: load keys only from where you trust them.
- **asyncpg** works in full, but for Kerberos (`gsslib`), which needs the package `gssapi`.
- **greenlet** works in full. gevent does not run, because it is a C extension itself.

## Lock files with uv

uv cannot install packages for orochi yet: `uv pip install`, `uv sync` and `uv add` stop with `Unknown implementation: orochi`. uv can still *lock* a project, running on CPython, and orochi installs the lock:

```console
$ uv lock
$ uv export --format pylock.toml --no-emit-project -o pylock.toml
$ orochi -m venv .venv
$ .venv/bin/python -m orochi.install pylock.toml
```

## The built-in installer: `orochi.install`

`orochi.install` installs the packages of a `pylock.toml` lock file ([PEP 751](https://peps.python.org/pep-0751/)). It comes with the `orochi` binary, so it needs neither pip nor a network once its cache has the files. With the locks we timed, it took 27% to 54% of pip's time.

- It picks packages as packaging's `Pylock.select` does: by markers, by the lock's environments, and by this interpreter's wheel tags. `--extras`, `--group` and `--only-group` choose the extras and dependency groups.
- It installs wheels only, and checks the SHA-256 of every file.
- It downloads several files at once into a cache, so a second install needs no network. `--offline` uses the cache only.
- Installed packages look exactly as if pip had installed them, so `pip list`, `pip check` and `pip uninstall` work afterwards.
- Nothing of a package is in place until all of it is: a failure leaves the packages as they were.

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
| uv | `uv venv` and `uv run --no-project` work. Installing does not work yet (see above). |
