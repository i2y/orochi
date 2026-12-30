import os
import sys

from ._client import _binary


def orochi() -> None:
    """The orochi command."""
    path = _binary()
    os.execv(path, [path, *sys.argv[1:]])


def sandbox() -> None:
    """The orochi command with --sandbox. orochi --mcp has a sandbox of its own."""
    path = _binary()
    args = sys.argv[1:]
    if "--mcp" not in args[:1]:
        args = ["--sandbox", *args]
    os.execv(path, [path, *args])


if __name__ == "__main__":
    sandbox()
