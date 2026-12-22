"""What the drivers of orochi's web servers (_asgi, _wsgi) share."""

import importlib
import traceback


def load(name, factory):
    """Import the application "module:attribute"; one that is there already
    stays as it is."""
    if not isinstance(name, str):
        return name
    module_name, _, attributes = name.partition(":")
    if not module_name or not attributes:
        raise ValueError(
            f'the application must be "<module>:<attribute>", not {name!r}')
    app = importlib.import_module(module_name)
    for attribute in attributes.split("."):
        app = getattr(app, attribute)
    if factory:
        app = app()
    if not callable(app):
        raise TypeError(f"the application {name!r} is not callable")
    return app


def text(exc):
    """The traceback of an exception."""
    return "".join(traceback.format_exception(exc)).rstrip()


def line(exc):
    """The last line of its traceback."""
    return traceback.format_exception_only(exc)[-1].rstrip()
