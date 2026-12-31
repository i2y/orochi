# Develop a project

![The gopher holds a laptop](../images/gopher-laptop.svg#only-light){ align=right width="130" }
![The gopher holds a laptop](../images/gopher-laptop-dark.svg#only-dark){ align=right width="130" }

This tutorial develops a small command-line program with orochi and [uv](https://docs.astral.sh/uv/): from an empty directory over dependencies and tests to one executable. uv manages the project and locks its dependencies. orochi installs them and runs the program.

You need the `orochi` command ([Install and run](install.md)), uv, and a CPython 3.15, with which uv checks its lock file.

## 1. Create the project

```console
$ export UV_NO_SYNC=1
$ uv init --package --build-backend hatch --python 3.15 pagetitle
$ cd pagetitle
```

`UV_NO_SYNC=1` keeps uv from installing packages itself, which it does not do for orochi. Put the line into your shell's start-up file, or give `uv add`, `uv remove` and `uv run` the option `--no-sync`.

## 2. Add dependencies

```console
$ uv add httpx
$ uv add --dev pytest
$ orochi -m orochi.sync
```

`uv add` writes the dependencies to `pyproject.toml` and `uv.lock`. `orochi.sync` makes the environment `.venv` with orochi and installs the locked packages and the project into it.

Only pure-Python packages work, and [some compiled ones](../guide/packages.md#compiled-packages-that-work) that orochi has built in, such as Pydantic's core.

## 3. Write and run

```python title="src/pagetitle/__init__.py"
"""Print the title of a web page."""

import re
import sys

import httpx


def title_of(html: str) -> str:
    found = re.search(r"<title>(.*?)</title>", html, re.DOTALL | re.IGNORECASE)
    return found[1].strip() if found else "(no title)"


def main() -> None:
    page = httpx.get(sys.argv[1], follow_redirects=True)
    print(title_of(page.text))
```

```console
$ uv run pagetitle https://example.com
Example Domain
```

The project is installed in place (editable), so the next `uv run` runs what you have changed. Run `orochi -m orochi.sync` again after you change `pyproject.toml`, and after a `git pull` that changes `uv.lock`. With nothing to do, it takes a fraction of a second.

## 4. Test and check

```python title="tests/test_title.py"
from pagetitle import title_of


def test_title():
    assert title_of("<html><title> Hello </title></html>") == "Hello"


def test_no_title():
    assert title_of("<p>text</p>") == "(no title)"
```

```console
$ uv run pytest
$ uvx ty check --python .venv
```

pytest runs in orochi. ty checks the types, with the packages of `.venv`.

## 5. Check in CI

Commit `pyproject.toml`, `uv.lock` and `.python-version`. The `.gitignore` that uv writes leaves out `.venv`. On the CI machine, which needs Go, uv and a CPython 3.15 too:

```console
$ go install github.com/i2y/orochi/cmd/orochi@latest
$ orochi -m orochi.sync --locked
$ uv run pytest
```

With `--locked` the command fails if `uv.lock` does not fit `pyproject.toml`. Set `UV_NO_SYNC=1` here as well.

## 6. Build an executable

[`orochi.bundle`](../guide/bundle.md) makes one file of the program, its packages and orochi. It starts from a script:

```python title="src/app.py"
from pagetitle import main

main()
```

An environment of its own keeps pytest and the other development tools out of the executable:

```console
$ UV_PROJECT_ENVIRONMENT=build/env orochi -m orochi.sync --no-dev --no-install-project
$ build/env/bin/python -m orochi.bundle -o build/pagetitle src/app.py
$ build/pagetitle https://example.com
Example Domain
```

The computer that runs `build/pagetitle` needs neither Python nor orochi nor the packages.

For a program that computes much, [`orochi-compile`](../guide/compile.md) builds an executable in which the program's functions are translated to Go.

## Next steps

- [All options of `orochi.sync`, and what it does not support](../guide/packages.md#projects-with-uv-orochisync)
- [Work with pip instead of uv](../guide/packages.md#a-virtual-environment-with-pip)
- [Web applications](../guide/web.md) and [databases](../guide/databases.md)
- [Permissions and other systems for the executable](../guide/bundle.md)
- [What compiles, and how fast it is](../guide/compile.md)
