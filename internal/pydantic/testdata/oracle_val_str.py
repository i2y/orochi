import re
from decimal import Decimal
from enum import Enum
from fractions import Fraction

from oraclelib import *


class Sub(str):
    pass


class E(str, Enum):
    a = 'A'


class I(int, Enum):
    one = 1


class Str:
    def __str__(self):
        return 'from __str__'


py = ['', 'x', 'héllo', '😀', '\x00', 'a\ud800b', b'x', b'h\xc3\xa9', b'\xff', b'', bytearray(b'y'), bytearray(b'\xff'), Sub('s'), Sub(''), E.a, I.one, 1, 1.5, True, None, Decimal('1.50'), [], ['x'], {}, once('Str()', Str), memoryview(b'x'), str]
js = ['""', '"x"', '"h\\u00e9"', '"é"', '"\\ud83d\\ude00"', '"\\ud800"', '"\\n\\t\\"\\\\\\/"', '"\\x"', '"a\nb"', '1', '1.5', 'true', 'null', '[]', '{}', b'"\xff"', b'"h\xc3\xa9"', '"abc']
st = ['', 'x', 'é', Sub('s'), 1, b'x']
check('str', cs.str_schema(), py, js, st)
one('strict in the schema', cs.str_schema(strict=True), ['x', b'x', Sub('s'), E.a], ['"x"'], ['x'])
numbers = [1, 10**30, 1.5, 1.0, 1e300, float('nan'), float('inf'), True, False, Decimal('1.50'), Fraction(1, 2), 1j, I.one, None, b'1', 'x']
check('coerce_numbers_to_str', cs.str_schema(coerce_numbers_to_str=True), numbers, ['1', '1.50', '1e3', '1e400', '123456789012345678901234567890', 'NaN', 'true', 'null', '"x"'], ['1'])
one('coerce_numbers_to_str in the config', cs.str_schema(), numbers[:4] + [True], ['1', 'true'], config={'coerce_numbers_to_str': True})
one('coerce_numbers_to_str, schema wins', cs.str_schema(coerce_numbers_to_str=False), [1], ['1'], config={'coerce_numbers_to_str': True})

one('min_length=2', cs.str_schema(min_length=2), ['', 'a', 'ab', 'é', 'éé', '😀', b'a', 1], ['"a"', '"ab"'], ['a', 'ab'])
one('min_length=1', cs.str_schema(min_length=1), ['', 'a'])
one('max_length=2', cs.str_schema(max_length=2), ['', 'ab', 'abc', 'éé', '😀😀', '😀😀😀'], ['"abc"'], ['abc'])
one('max_length=1', cs.str_schema(max_length=1), ['ab'])
one('max_length=0', cs.str_schema(max_length=0), ['', 'a'])
one('strip_whitespace', cs.str_schema(strip_whitespace=True, min_length=2, max_length=3), [' ab ', '\t\n\x0b\x0c\r ab\x85\xa0\u2003\u3000', '\x1cab\x1f', '\u200bab', '   ', ' a ', ' abcd '], ['" ab "'], [' ab '])
one('to_lower', cs.str_schema(to_lower=True), ['ABC', 'ÀÉ', 'İ', 'ΑΣ', 'ΑΣΑ', 'ß', 'Ǆ', '\U00010400'], ['"AB"'], ['AB'])
one('to_upper', cs.str_schema(to_upper=True), ['abc', 'àé', 'ß', 'ŉ', 'ǆ', 'ﬁ', 'ı', '\U00010428', 'ΐ'], ['"ab"'], ['ab'])
one('to_lower and to_upper', cs.str_schema(to_lower=True, to_upper=True), ['aB'])
one('strip, lower, then the pattern', cs.str_schema(strip_whitespace=True, to_lower=True, pattern='^[a-z]+$'), [' ABC ', ' A1 '])
one('length before pattern', cs.str_schema(max_length=2, pattern='^x'), ['abc', 'ab', 'xb'])
one('lengths are of the text before the case is changed', cs.str_schema(to_upper=True, max_length=1), ['ß', 'a'])
one('ascii_only', cs.str_schema(ascii_only=True), ['', 'abc', 'é', '\x7f', '\x80', '😀', b'x', 1], ['"\\u0041"', '"\\u00e9"'], ['é'])
one('a subclass stays or not', cs.str_schema(to_lower=True), [Sub('S'), Sub('s'), E.a])
one('a subclass, no constraint', cs.str_schema(), [Sub('S'), E.a])

config = {'str_max_length': 3, 'str_min_length': 2, 'str_strip_whitespace': True, 'str_to_lower': True}
one('config', cs.str_schema(), [' ABC ', 'a', 'ABCD'], config=config)
one('config str_to_upper', cs.str_schema(), ['ab'], config={'str_to_upper': True})
one('schema wins over config', cs.str_schema(max_length=5, min_length=0, strip_whitespace=False, to_lower=False), [' AB ', ''], config=config)

title('pattern')
for engine in 'rust-regex', 'python-re':
    one(f'pattern, {engine}', cs.str_schema(pattern=r'^\d{2,3}$', regex_engine=engine), ['12', '1', '1234', '٣٣', '12\n', 'x12', b'12'], ['"12"', '"x"'], ['12', 'x'])
    one(f'pattern is searched, {engine}', cs.str_schema(pattern='b+', regex_engine=engine), ['abc', 'ac', ''])
one('pattern in the config', cs.str_schema(pattern=r'(?<=a)b'), ['ab', 'cb'], config={'regex_engine': 'python-re'})
one('a compiled pattern', cs.str_schema(pattern=re.compile('^AB', re.I)), ['abc', 'xab'])
one('a compiled pattern, rust-regex', cs.str_schema(pattern=re.compile('^ab', re.I), regex_engine='rust-regex'), ['ABC', 'abc'])
one('a compiled pattern of bytes', cs.str_schema(pattern=re.compile(b'x')), ['x'])
for p in r'(?<=a)b', '(', '[', r'(a)\1', 'a{1001}{1001}', '*', r'\p{Greek}+', '(?P<n>x)', '(?i)É', r'\w', '(?x) a b # c', r'\z', r'\Z', '', r'a(?!b)', '[[:alpha:]]', r'\bfoo\b', '\\':
    one(f'pattern {p!r}', cs.str_schema(pattern=p), ['ab', 'αβγ', 'é', 'foo', ''])
schemas(
    'wrong schemas',
    {'type': 'str', 'min_length': 'x'},
    {'type': 'str', 'min_length': -1},
    {'type': 'str', 'max_length': 1.5},
    {'type': 'str', 'max_length': 2**64},
    {'type': 'str', 'pattern': 1},
    {'type': 'str', 'pattern': 'x', 'regex_engine': 'pcre'},
    {'type': 'str', 'regex_engine': 'pcre'},
    {'type': 'str', 'strip_whitespace': 'x'},
    {'type': 'str', 'to_lower': 1},
)
