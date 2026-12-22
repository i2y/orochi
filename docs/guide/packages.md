# Packages and tools

orochi runs **pure-Python packages**: those whose wheels are `py3-none-any`, as many packages on PyPI are. It cannot load C extensions, so NumPy, pandas, lxml, cryptography and the like do not import:

```pycon
>>> import pandas
Traceback (most recent call last):
  File "<python-input-0>", line 1, in <module>
    import pandas
ModuleNotFoundError: No module named 'pandas'
```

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
