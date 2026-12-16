# The part of orochi-stdlib that runs in an interpreter before any other code:
# it imports only built-in modules, so that the modules it finds are those
# that the interpreter imported at start-up, or the program run after it.

import sys

_sep = '\\' if sys.platform == 'win32' else '/'

# With an empty Options.Path, the directory of the embedded standard library
# is the first entry of sys.path; the site module appends its own.
_prefix = sys.path[0].rstrip(_sep) + _sep


def library_files():
    """Return the files of the standard library that the modules of
    sys.modules came from, relative to its directory, with / separators.
    Frozen and built-in modules came from no file."""
    files = []
    for module in list(sys.modules.values()):
        try:
            origin = module.__spec__.origin
        except Exception:
            continue
        if isinstance(origin, str) and origin.startswith(_prefix):
            files.append(origin[len(_prefix):].replace(_sep, '/'))
    return files


def record_at_exit():
    """Pass library_files() to _orochi_stdlib.record when the interpreter
    exits: after the atexit functions that the program registers, which
    run first."""
    import atexit
    import _orochi_stdlib
    atexit.register(lambda: _orochi_stdlib.record(library_files()))


def exit_code(exc):
    """Return None if exc is not a SystemExit. Else return '' if the program
    exits with status 0, its code being None or 0, and the code as a warning
    names it if not: an int code, or the repr of another code, with which
    the program exits with status 1 (or of exc itself, without a code)."""
    if not isinstance(exc, SystemExit):
        return None
    code = getattr(exc, 'code', exc)
    if code is None:
        return ''
    if isinstance(code, int):
        return '' if code == 0 else '%d' % code
    return repr(code)
