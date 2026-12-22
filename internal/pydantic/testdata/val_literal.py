"""Literals: how the lookups by type, by hash and by equality go together."""

import enum
import re
from decimal import Decimal as D

from oraclelib import *


class Odd:
    def __init__(self, name, equal=(), fails=False, h=1):
        self.name, self.equal, self.fails, self.h = name, equal, fails, h

    def __repr__(self):
        return self.name

    def __eq__(self, other):
        if self.fails:
            raise RuntimeError('from __eq__')
        return other in self.equal

    def __hash__(self):
        if self.h is None:
            raise RuntimeError('from __hash__')
        return self.h


class I(int):
    pass


class S(str):
    pass


class E(enum.IntEnum):
    one = 1


class SE(enum.StrEnum):
    a = 'a'


# One NaN for all: whether two NaN objects are the same one is a matter of the interpreter.
nan = float('nan')
values = [None, True, False, 0, 1, 2, -1, 1.0, 0.0, D(1), 1 + 0j, 2**63 - 1, 2**63, -(2**63), 2**100, '', 'a', '1', 'é', '日本', 'a\ud800', b'a', b'', I(1), S('a'), E.one, SE.a, (), (1,), (True,), [], [1], {}, {'a': 1}, frozenset([1]), {1}, nan, float('inf'), ..., int]
js = ['null', 'true', 'false', '0', '1', '2', '1.0', '0.0', '9223372036854775807', '9223372036854775808', '1267650600228229401496703205376', '""', '"a"', '"1"', '"\\u00e9"', '[]', '[1]', '[true]', '{}', '{"a": 1}', 'NaN', 'Infinity']
sets = [[1], [True], [False, 1], [1, True], [True, 0], ['a'], ['a', 1], [S('a')], [I(1)], [E.one, 1], [1, E.one], [SE.a, 'a'], [1.0], [1.0, True], [D(1)], [2**63], [2**100, 1], [None], [b'a', 'a'], [()], [(1,)], [[]], [[1]], [[], 'a', 1], [{}], [{'a': 1}], [{1}], [frozenset([1])], [...], [int], ['é', '日本'], ['a', 'a', 1, 1], [nan], [None, True, 2, 'x', 1.5, b'z', []]]
for expected in sets:
    title(show(expected))
    v = SchemaValidator({'type': 'literal', 'expected': expected})
    print(' ', v.title)
    for label, f, inputs in ('py', v.validate_python, values), ('json', v.validate_json, js), ('str', v.validate_strings, ['', 'a', '1', '0', 'true', 'True', 'é', 'None']):
        for x in inputs:
            r = outcome(f, x)
            if not r.startswith('! literal_error'):
                print(f'  {label} {show(x)} -> {r}')
    print('  ', outcome(v.validate_python, 'nothing'))

title('identity')
one_, l = E.one, [1]
v = SchemaValidator({'type': 'literal', 'expected': [one_, nan, l]})
print(v.validate_python(1) is one_, v.validate_python(nan) is nan, v.validate_python([1]) is l)

title('Python code')
for expected in [Odd('A', ['x'])], [Odd('F', fails=True)], [[Odd('L', ['x'])]], [[1], [2]], ['x'], [1]:
    v = SchemaValidator({'type': 'literal', 'expected': expected})
    for x in 'x', ['x'], 1, Odd('A2', ['x']), Odd('F2', fails=True), Odd('H', h=None), Odd('G', h=hash('x'), equal=['x']), Odd('O', h=1, equal=[1]):
        say(f'{expected} {x}', v.validate_python, x)


class BadRepr:
    def __repr__(self):
        raise RuntimeError('from __repr__')


schemas('wrong', {'type': 'literal', 'expected': (1, 2)}, {'type': 'literal', 'expected': None}, classes=[SchemaValidator])
say('bad repr', lambda: SchemaValidator({'type': 'literal', 'expected': [BadRepr()]}))
say('no hash', lambda: SchemaValidator({'type': 'literal', 'expected': [Odd('H', h=None)]}).title)
say('surrogate', lambda: SchemaValidator({'type': 'literal', 'expected': ['a\ud800']}))
say('surrogate in a subclass', lambda: SchemaValidator({'type': 'literal', 'expected': [S('a\ud800')]}).validate_python('a\ud800'))
print(re.sub(r'0x[0-9a-f]+', '0x..', repr(SchemaValidator({'type': 'literal', 'expected': [1, False, 'a"b', b'x', [], 1.5]}))))
