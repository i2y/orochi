from enum import Enum, Flag, IntEnum, IntFlag, StrEnum

from oraclelib import *


class Color(Enum):
    red = 'r'
    blue = 'b'


class N(IntEnum):
    one = 1
    two = 2


class S(StrEnum):
    a = 'A'
    b = 'B'


class F(float, Enum):
    half = 0.5
    one = 1.0


class Mixed(Enum):
    i = 1
    s = '1'
    t = (1, 2)
    n = None
    b = False


class Bits(IntFlag):
    x = 1
    y = 2


class Str(str):
    pass


check('literal of ints', cs.literal_schema([1, 2]), [1, 2, 3, True, 1.0, '1', 2.0, None, N.one, [], 10**30], ['1', '3', '1.0', '"1"', 'true', '[]'], ['1', '3', 'x'])
check('literal of strings', cs.literal_schema(['a', 'b']), ['a', 'c', Str('a'), S.a, b'a', 1, None, [1]], ['"a"', '"c"', '1', 'null'], ['a', 'c'])
check('literal of bools', cs.literal_schema([True]), [True, False, 1, 1.0, 'true'], ['true', 'false', '1', '"true"'], ['true', '1'])
check('mixed literal', cs.literal_schema([1, 'x', None, True, 1.5, b'y', Color.red, (1, 2)]), [1, 'x', None, True, 1.5, b'y', Color.red, 'r', (1, 2), [1, 2], False, 2], ['1', '"x"', 'null', 'true', '1.5', '"y"', '"r"', '[1, 2]', '2'], ['x', '1', 'null', 'r'])
check('literal of enum members', cs.literal_schema([Color.red, N.one, S.b]), [Color.red, 'r', Color.blue, N.one, 1, S.b, 'B', 'b'], ['"r"', '1', '"B"', '"b"'], ['r', '1', 'B'])
for values in ['a'], ['a', 'b'], ['a', 'b', 'c'], ["it's", 'say "x"', 'a\nb', 'é'], [1.0, 2], [None], [b'x'], [list]:
    one(f'the message for {show(values)}', cs.literal_schema(values), ['?'])
one('int before str of the same text', cs.literal_schema([1, '1']), [1, '1', True], ['1', '"1"'], ['1'])
one('huge int', cs.literal_schema([10**30]), [10**30, 10**30 + 1], [str(10**30)])

py = [Color.red, 'r', 'x', None, 1, Color, N.one, Str('r')]
check('enum', cs.enum_schema(Color, list(Color)), py, ['"r"', '"x"', '1', 'null'], ['r', 'x'])
check('int enum', cs.enum_schema(N, list(N), sub_type='int'), [N.one, 1, 2.0, '1', ' 2', '1.0', True, 3, 1.5, 'x', None, Color.red], ['1', '2.0', '"1"', '3', 'true', '"x"'], ['1', '3'])
check('int enum without sub_type', cs.enum_schema(N, list(N)), [N.one, 1, 2.0, '1', True, 3], ['1', '2.0', '"1"', '3'], ['1', '3'])
check('str enum', cs.enum_schema(S, list(S), sub_type='str'), [S.a, 'A', 'a', b'A', Str('B'), 1, None], ['"A"', '"a"', '1'], ['A', 'a'])
check('float enum', cs.enum_schema(F, list(F), sub_type='float'), [F.half, 0.5, '0.5', 1, True, 'x', 2.5], ['0.5', '"0.5"', '1', '2.5'], ['0.5', '1', '3'])
check('mixed enum', cs.enum_schema(Mixed, list(Mixed)), [1, '1', (1, 2), [1, 2], None, False, 0, True, 1.0, 2, Mixed.t], ['1', '"1"', '[1, 2]', 'null', 'false', '0', '2'], ['1', 'x'])
one('strict in the schema', cs.enum_schema(Color, list(Color), strict=True), [Color.red, 'r'], ['"r"'], ['r'])
one('enum of some members', cs.enum_schema(Color, [Color.red]), [Color.red, 'r', Color.blue, 'b'])
one('one member, two, three', cs.enum_schema(N, [N.one]), [5])


def missing(v):
    if v == 'none':
        return None
    if v == 'wrong':
        return 5
    if v == 'raise':
        raise RuntimeError('from missing')
    if v == 'value':
        raise ValueError('from missing')
    return Color.blue


one('missing', {**cs.enum_schema(Color, list(Color)), 'missing': missing}, ['r', 'zz', 'none', 'wrong', 'raise', 'value', None], ['"zz"', '"none"'], ['zz'])


class WithMissing(Enum):
    a = 1

    @classmethod
    def _missing_(cls, v):
        return cls.a if v == 'first' else None


one('_missing_ given as missing', {**cs.enum_schema(WithMissing, list(WithMissing)), 'missing': WithMissing._missing_}, ['first', 'second', 1])
one('_missing_ not given', cs.enum_schema(WithMissing, list(WithMissing)), ['first', 1])
one('flag', {**cs.enum_schema(Bits, list(Bits), sub_type='int'), 'missing': Bits._missing_}, [1, 3, 0, 8, Bits.x | Bits.y, 'x'])


class List(Enum):
    a = [1]
    b = {'k': 1}


one('values that have no hash', cs.enum_schema(List, list(List)), [[1], {'k': 1}, [2], List.a], ['[1]', '{"k": 1}'])
schemas(
    'wrong schemas',
    {'type': 'literal'},
    {'type': 'literal', 'expected': []},
    {'type': 'literal', 'expected': 1},
    {'type': 'enum', 'cls': Color},
    {'type': 'enum', 'cls': Color, 'members': []},
    {'type': 'enum', 'cls': 1, 'members': [Color.red]},
    {'type': 'enum', 'cls': Color, 'members': [Color.red], 'sub_type': 'x'},
    {'type': 'enum', 'cls': Color, 'members': [1]},
)
