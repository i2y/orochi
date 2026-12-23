"""What the programs of this directory share: they print each result, or the exception with its causes, in a form that is the same in every run."""
import re
import sys
import warnings

sys.stdout.reconfigure(encoding='utf-8', errors='backslashreplace')
# When an object without references ends differs: CPython counts them, orochi's collector finds it later. So nothing about __del__ is printed.
sys.unraisablehook = lambda unraisable: None


def clean(text):
    """Without addresses in memory and without ports."""
    text = re.sub(r'0x[0-9a-f]{6,}', '0xN', text)
    text = re.sub(r'\bport \d+', 'port N', text)
    text = re.sub(r"\('127\.0\.0\.1', \d+\)", "('127.0.0.1', N)", text)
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
