"""The part of the package hypothesis that the tests of pydantic-core use: every test gets values made from a fixed seed, edge cases first."""

import datetime
import functools
import inspect
import random
import sys
import types
import typing


class _Strategy:
    def __init__(self, make, edges=()):
        self.make, self.edges = make, edges

    def values(self, n, r):
        for i in range(n):
            yield self.edges[i] if i < len(self.edges) else self.make(r)


def _text(r):
    kinds = [(0x20, 0x7E), (0, 0xFF), (0x100, 0xD7FF), (0xE000, 0xFFFF), (0x10000, 0x10FFFF)]
    return ''.join(chr(r.randint(*r.choice(kinds))) for _ in range(r.randint(0, 20)))


def _of_type(t):
    if t is None or t is type(None):
        return lambda r: None
    if typing.get_origin(t) in (typing.Union, types.UnionType):
        choices = [_of_type(a) for a in typing.get_args(t)]
        return lambda r: r.choice(choices)(r)
    if hasattr(t, '__total__'):
        return lambda r: {k: _of_type(v)(r) for k, v in typing.get_type_hints(t, vars(sys.modules[t.__module__])).items()}
    raise NotImplementedError(f'values of {t!r}')


class strategies:
    @staticmethod
    def integers(min_value=-(2**70), max_value=2**70):
        edges = [x for x in (min_value, max_value, 0, 1, -1) if min_value <= x <= max_value]
        return _Strategy(lambda r: r.randint(min_value, max_value), edges)

    @staticmethod
    def binary():
        return _Strategy(lambda r: r.randbytes(r.randint(0, 20)), [b'', b'\x00', b'\xff'])

    @staticmethod
    def text():
        return _Strategy(_text, ['', '0', '\x00', '://', 'a:b', 'http://\u00e9'])

    @staticmethod
    def timedeltas():
        low, high = datetime.timedelta.min, datetime.timedelta.max
        us = datetime.timedelta(microseconds=1)
        return _Strategy(lambda r: us * r.randint(low // us, high // us), [us * 0, us, -us, low, high])

    @staticmethod
    def datetimes():
        low, high = datetime.datetime.min, datetime.datetime.max
        us = datetime.timedelta(microseconds=1)
        return _Strategy(lambda r: low + us * r.randint(0, (high - low) // us), [low, high, datetime.datetime(2000, 1, 1)])

    @staticmethod
    def from_type(t):
        return _Strategy(lambda r: _of_type(t)(r))


class settings:
    _profiles = {}
    max_examples = 100

    def __init__(self, **options):
        self.options = options

    def __call__(self, function):
        return function

    @classmethod
    def register_profile(cls, name, **options):
        cls._profiles[name] = options

    @classmethod
    def load_profile(cls, name):
        # The profile 'fast' has two examples: the made values are cheap, so there are at least 20.
        cls.max_examples = max(20, cls._profiles[name].get('max_examples', 100))


def given(*positional, **named):
    def decorate(function):
        parameters = list(inspect.signature(function).parameters.values())
        last = [p.name for p in parameters][len(parameters) - len(positional) :] if positional else []
        made = dict(zip(last, positional)) | named

        @functools.wraps(function)
        def test(**fixtures):
            r = random.Random(function.__name__)
            for values in zip(*(s.values(settings.max_examples, r) for s in made.values())):
                function(**fixtures, **dict(zip(made, values)))

        del test.__wrapped__
        test.__signature__ = inspect.Signature([p for p in parameters if p.name not in made])
        return test

    return decorate
