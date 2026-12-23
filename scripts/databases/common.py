"""What the programs of this directory share: they print each result, or the exception with its causes, in a form that is the same in every run."""
import collections
import contextlib
import os
import re
import secrets
import sys
import urllib.parse
import warnings

sys.stdout.reconfigure(encoding='utf-8', errors='backslashreplace')
# When an object without references ends differs: CPython counts them, orochi's collector finds it later. So nothing about __del__ is printed.
sys.unraisablehook = lambda unraisable: None


HIDDEN = {}  # names of databases made for one run, and passwords
Place = collections.namedtuple('Place', 'host port user password database')


def clean(text):
    """Without addresses in memory and without ports."""
    text = re.sub(r'0x[0-9a-f]{6,}', '0xN', text)
    text = re.sub(r'\bport \d+', 'port N', text)
    text = re.sub(r"\('127\.0\.0\.1', \d+\)", "('127.0.0.1', N)", text)
    for word, mask in HIDDEN.items():
        text = text.replace(word, mask)
    return re.sub(r'\b(127\.0\.0\.1|localhost):\d+', r'\1:N', text)


def show(value):
    if isinstance(value, (set, frozenset)) and type(value).__repr__ in (set.__repr__, frozenset.__repr__):
        return type(value).__name__ + '(' + ', '.join(sorted(map(show, value))) + ')'
    return clean(repr(value))


def describe(e):
    text = clean(f'{type(e).__module__}.{type(e).__qualname__}: {e}')
    if e.__cause__ is not None:
        text += '\n      from ' + describe(e.__cause__)
    elif e.__context__ is not None and not e.__suppress_context__:
        text += '\n      during ' + describe(e.__context__)
    return text


def attempt(name, f, /, *args, **kwargs):
    """Prints what a call gives: its result or its exception, and its warnings. It returns the result."""
    with warnings.catch_warnings(record=True) as seen:
        warnings.simplefilter('always')
        try:
            result = f(*args, **kwargs)
            text = show(result)
        except Exception as e:
            result = None
            text = '! ' + describe(e)
    print(f'  {name}: {text}')
    for w in seen:
        if w.category is not ResourceWarning:
            print(f'      warning {w.category.__name__}: {clean(str(w.message))}')
    return result


def title(text):
    print('==', text)


def real(kind):
    """The real server of compare.py's --mysql or --postgresql, or None. The password is only in the file."""
    url = os.environ.get('TEST_' + kind.upper())
    if not url:
        return None
    parts = urllib.parse.urlsplit(url)
    if parts.password is not None:
        sys.exit('the password belongs into a file, not into the URL')
    path = os.environ.get(f'TEST_{kind.upper()}_PASSWORD')
    with open(path, encoding='utf-8') if path else contextlib.nullcontext() as f:
        password = f.read().rstrip('\r\n') if f else ''
    if len(password) > 3:
        HIDDEN[password] = 'PASSWORD'
    return Place(parts.hostname, parts.port, urllib.parse.unquote(parts.username or ''), password, parts.path[1:])


@contextlib.contextmanager
def database(place, run, more=''):
    """A database for one run, with a name of its own, which is dropped at the end. run sends one statement in a connection of its own. more ends the statement
    that drops it: PostgreSQL has WITH (FORCE), for a session that still sleeps there."""
    name = 'drivers_' + secrets.token_hex(6)
    HIDDEN[name] = 'DATABASE'
    run('CREATE DATABASE ' + name)
    try:
        yield place._replace(database=name)
    finally:
        run('DROP DATABASE ' + name + more)


def number(e):
    """The class of a server's error and its number, without the text, which changes with the server's version."""
    first = e.args[0] if e.args else None
    return f'{type(e).__module__}.{type(e).__qualname__} {first.get("C") if isinstance(first, dict) else first if isinstance(first, int) else ""}'.rstrip()


def tried(name, f, /, *args, **kwargs):
    """attempt for a real server: errors as numbers."""
    try:
        result = f(*args, **kwargs)
        print(f'  {name}: {show(result)}')
        return result
    except Exception as e:
        print(f'  {name}: ! {number(e)}')
