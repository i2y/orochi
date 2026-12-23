# Arrays, ranges, multiranges, composites, enums, domains and the codecs that a
# program registers.

import asyncio
import collections
import datetime as dt
import decimal
import struct

import asyncpg
from asyncpg import BitString, Range
from asyncpg.protocol import protocol

from wire import Group, Link, describe, print, rng, show

OID = dict(protocol.BUILTIN_TYPE_NAME_MAP)
OID['_text'] = OID['text[]']
OID.update(int2vector=22, oidvector=30)  # asyncpg has no codec for these
inf, nan = float('inf'), float('nan')


def ints(fmt, *values):
    return struct.pack('!' + fmt, *values)


def el(data):
    return ints('i', -1) if data is None else ints('i', len(data)) + data


def array(dims, *values, flags=0, oid=23):
    return ints('iii', len(dims), flags, oid) + b''.join(ints('ii', d, 1) for d in dims) + b''.join(map(el, values))


def i4(n):
    return ints('i', n)


def typ(oid, name, kind, **kw):
    out = dict(oid=oid, ns='public', name=name, kind=kind, basetype=None, elemtype=None, elemdelim=',', range_subtype=None, attrtypoids=None, attrnames=None,
               depth=0, basetype_name=None, elemtype_name=None, range_subtype_name=None)
    out.update(kw)
    return out


TYPES = [
    typ(20001, 'mood', b'e'),
    typ(20002, '_mood', b'b', elemtype=20001),
    typ(20003, 'pair', b'c', attrtypoids=[23, 25], attrnames=['a', 'b']),
    typ(20004, '_pair', b'b', elemtype=20003),
    typ(20005, 'textpair', b'c', attrtypoids=[23, 20001], attrnames=['a', 'b']),
    typ(20006, 'posint', b'd', basetype=23, basetype_name='int4'),
    typ(20007, 'floatrange', b'r', range_subtype=701, range_subtype_name='float8'),
    typ(20008, 'floatmulti', b'm', range_subtype=701, range_subtype_name='float8'),
    typ(20009, '_box', b'b', elemtype=603, elemdelim=';'),
    typ(20010, 'strange', b'b'),
    typ(20011, '_strange', b'b', elemtype=20010, elemtype_name='strange'),
    typ(20012, 'nested', b'c', attrtypoids=[20003, 20004, 1700], attrnames=['p', 'ps', 'n']),
    typ(20013, '_floatrange', b'b', elemtype=20007),
    typ(20014, 'twice', b'c', attrtypoids=[23, 23], attrnames=['a', 'a']),
    typ(20015, 'moodrange', b'r', range_subtype=20001, range_subtype_name='mood'),
    typ(20016, '_semi', b'b', elemtype=20010, elemtype_name='strange', elemdelim=b';'),
    typ(20017, '_void', b'b', elemtype=2278),
]
# Types of PostgreSQL that asyncpg asks the server about.
for oid, name, sub in ((3904, 'int4range', 23), (3906, 'numrange', 1700), (3912, 'daterange', 1082), (3908, 'tsrange', 1114)):
    TYPES.append(typ(oid, name, b'r', ns='pg_catalog', range_subtype=sub))
TYPES.append(typ(4451, 'int4multirange', b'm', ns='pg_catalog', range_subtype=23))
for oid, name, elem in ((1007, '_int4', 23), (1022, '_float8', 701), (1231, '_numeric', 1700), (199, '_json', 114), (1001, '_bytea', 17), (1115, '_timestamp', 1114),
                        (2287, '_record', 2249), (1041, '_inet', 869), (1014, '_bpchar', 1042), (2951, '_uuid', 2950), (1015, '_varchar', 1043), (1005, '_int2', 21), (3905, '_int4range', 3904), (6150, '_int4multirange', 4451)):
    TYPES.append(typ(oid, name, b'b', ns='pg_catalog', elemtype=elem))


class Sized:
    def __init__(self, *items): self.items = items
    def __len__(self): return len(self.items)
    def __iter__(self): return iter(self.items)
    def __repr__(self): return 'Sized%r' % (self.items,)


class Lying(Sized):
    def __init__(self, n, *items): self.n, self.items = n, items
    def __len__(self): return self.n
    def __repr__(self): return 'Lying'


class Growing:
    # Another length and other items each time.
    def __init__(self): self.n = 0
    def __len__(self): self.n += 1; return self.n
    def __iter__(self): self.n += 1; return iter([1] * self.n)
    def __repr__(self): return 'Growing'


deep = [1]
for _ in range(6):
    deep = [deep]
endless = []
endless.append(endless)

ARRAYS = [[], [1], [1, None, 3], (1, 2), {5}, {1: 2}, 'abc', b'ab', 5, None, [[1, 2], [3, 4]], [[1, 2], [3]], [[1], 2], [1, [2]], [[]], [[], []], [[1, None], [None, 4]], [(1, 2)], ['x'], [1.5], [2**40],
          range(3), iter([1]), Sized(1, 2), Lying(5, 1), Lying(1, 1, 2, 3), Lying(-1, 1), Lying(1000, 1), Growing(), deep, deep[0], collections.deque([1, 2]), {1: 2}.keys(), [Sized(1), Sized(2)], ['1', 2], [True], bytearray(b'ab'), memoryview(b'ab')]
WORDS = [[], [''], ['a'], ['null'], ['NULL'], ['Null', None], ['nullx'], ['a b'], ['a,b', 'c;d'], ['"', '\\', '{', '}'], ['\t', '\v', '\n', '\u00a0', '\u3042'], [['a', 'b'], ['c', None]], [5], ['a\0b'], ['\udc80'], ['x' * 50, 'y'], [None], [None, None], [' '], ['a"b\\c']]
RANGES = [(1, 5), [1, 5], (1,), (), (None, 5), (1, None), (None, None), (1, 2, 3), Range(1, 5), Range(1, 5, lower_inc=False, upper_inc=True), Range(empty=True), Range(), Range(lower=3), Range(upper=3, upper_inc=True), 5, None, 'ab', ('a', 1), {1: 2}, {0: 1, 1: 2}, (2**40, 1), Range('x', 'y')]
MULTI = [[], [(1, 5)], [(1, 5), Range(7, 9)], ((1, 2),), [None], 5, None, 'ab', '', [5], {1: 2}, [(), ()], collections.deque([(1, 2)]), {(1, 2)}, [(1, 2, 3)]]
PAIRS = [(1, 'x'), [1, 'x'], (None, None), (1,), (1, 'x', 2), ('a', 1), {'a': 1, 'b': 'y'}, {'a': 1}, {'z': 1}, {}, 5, None, 'ab', (1, 5), collections.OrderedDict(b='q', a=9), (2**40, 'x')]

ENCODE = [
    ('_int4', ARRAYS), ('_text', WORDS), ('_mood', WORDS), ('_semi', WORDS), ('_float8', [[1, 2.5, nan], ['a']]), ('_numeric', [[1, decimal.Decimal('2.50'), 'x'], [1, '2.5']]), ('_json', [['{}'], [5]]), ('_bytea', [[b'a', b''], ['a']]),
    ('_timestamp', [[dt.datetime(2024, 1, 2)]]), ('_box', [[((1, 2), (3, 4))]]),
    ('int4range', RANGES), ('numrange', [(1, '2.5')]), ('daterange', [(dt.date(2024, 1, 1), None)]), ('tsrange', [(dt.datetime(2024, 1, 1), dt.datetime(2024, 1, 2))]), ('_int4range', [[(1, 2)], [Range(1, 2)], [[1, 2]], [Range(empty=True), None]]),
    ('int4multirange', MULTI), ('_int4multirange', [[((1, 2),)], [[(1, 2)]]]), ('floatrange', [(1.5, 2)]), ('_floatrange', [[Range(1, 2)]]), ('moodrange', [('a', 'b')]),
    ('pair', PAIRS), ('_pair', [[(1, 'x'), None], [(1, 'x'), (1,)], [[1, 'x']]]), ('textpair', PAIRS[:4]), ('nested', [((1, 'a'), [(2, 'b')], 5), ((1, 'a'), [(2, 5)], 5), ((1,), None, None)]), ('twice', [(1, 2), {'a': 3}]),
    ('mood', ['happy', 5, None]), ('posint', [5, 'x', -1]), ('strange', ['x', 5]), ('_strange', [['x', None, 'null']]),
    ('int2vector', ['1 2', [1]]), ('oidvector', ['1 2', [1, 2]]), ('_void', [[None]]), ('_int2', [[1, 40000]]), ('_uuid', [['1' * 32]]), ('_inet', [['1.2.3.4', 5]]), ('_varchar', [['a']]), ('_bpchar', [['a']]),
]

one = i4(1)
COMPOSITE = ints('i', 2) + ints('I', 23) + el(one) + ints('I', 25) + el(b'x')
DECODE = [
    ('_int4', [array([]), array([2], one, None), array([0]), array([2, 2], one, one, None, one), array([2, 0]), array([1] * 6, one), array([1] * 7, one), array([2], one), array([1], b'\0'), array([1], b'\0' * 5), array([-1]), ints('iii', -1, 0, 23), b'', b'\0' * 11,
               ints('iiiii', 1, 0, 23, 1000, 1), array([1]) + ints('i', 100), array([1]) + ints('i', -2), array([30, 30]), array([1], one, one), array([2, 3], *map(i4, range(6))), array([3, 1, 2], *map(i4, range(6)))]),
    ('_text', [array([3], b'a', None, b'', oid=25), array([1], b'\xff', oid=25)]),
    ('_strange', [b'{}', b'{a}', b'{a,b}', b'{NULL}', b'{null,"NULL"}', b'{"a,b","c\\"d"}', b'{{a,b},{c,d}}', b'{{a},{b,c}}', b'[2:3]={a,b}', b'[2:3={a}', b'[1:2][0:0]={{a},{b}}', b'', b'{', b'}', b'a', b'{a', b'{a}}', b'{a}x', b'{"a}', b'{a,}', b'{,a}', b'{ a , b }', b' {a} ', b'{a b}', b'{\\a}', b'{a\\}', b'{a\\ }',
               b'{{{{{{{a}}}}}}}', b'{{{{{{a}}}}}}', b'{{}}', b'{{},{}}', b'{a,{b}}', b'{{a},b}', b'{"a"b}', '{\u3042,\U0001f600}'.encode(), b'{\xff}', b'{a\0b}', b'\0', b'[', b'[1:1]', b'[1:1]=', b'[x]={a}', b'{a;b}', b'{"a\\', b'{a,b', b'{a}\n', b'{\ta\n,\vb}', b'{{a,b}', b'{{a},{b}},{c}']),
    # No {""}: the original makes a list with a NULL and crashes.
    ('_semi', [b'{a;b}', b'{a,b}']), ('_box', [array([2], ints('dddd', 1, 2, 3, 4), None, oid=603)]),
    ('int4range', [b'\x02' + el(one) + el(i4(5)), b'\x01', b'\x00' + el(one) + el(one), b'\x18', b'\x08' + el(one), b'\x10' + el(one), b'\x06' + el(one) + el(one), b'', b'\x02', b'\x02' + el(None) + el(None), b'\x02' + el(one), b'\xff', b'\x02' + ints('i', -5), b'\x02' + el(b'x') + el(one), b'\x02' + el(one) + el(one) + b'x', b'\x80' + el(one) + el(one)]),
    ('int4multirange', [i4(0), i4(1) + el(b'\x01'), i4(2) + el(b'\x02' + el(one) + el(i4(5))) + el(b'\x18'), i4(-1), i4(1) + el(None), i4(1), i4(1000), b'', i4(1) + el(b'\x01x'), i4(1) + ints('i', -7)]),
    ('floatrange', [b'\x02' + el(ints('d', 1.5)) + el(ints('d', inf))]), ('moodrange', [b'[a,b)', b'\x02' + el(b'a') + el(b'b')]),
    ('pair', [COMPOSITE, ints('i', 2) + ints('Ii', 23, -1) + ints('Ii', 25, -1), ints('i', 1) + ints('I', 23) + el(one), ints('i', 3) + COMPOSITE[4:] + ints('Ii', 23, -1), ints('i', 2) + ints('I', 20) + el(b'\0' * 8) + ints('I', 25) + el(b'x'), b'', ints('i', 0), ints('i', -1), ints('i', 2), COMPOSITE[:-1], COMPOSITE + b'x', ints('i', 2) + ints('I', 23) + ints('i', -5)]),
    ('_pair', [array([2], COMPOSITE, None, oid=20003)]), ('textpair', [b'(1,x)', b'x']), ('twice', [ints('i', 2) + ints('I', 23) + el(one) + ints('I', 23) + el(i4(2))]),
    ('nested', [ints('i', 3) + ints('I', 20003) + el(COMPOSITE) + ints('I', 20004) + el(array([1], COMPOSITE, oid=20003)) + ints('I', 1700) + el(None)]),
    ('record', [ints('i', 0), ints('i', 2) + COMPOSITE[4:], ints('i', 1) + ints('I', 23) + el(None), ints('i', 1) + ints('I', 60000) + el(b'x'), ints('i', 1) + ints('I', 2249) + el(COMPOSITE), ints('i', 1) + ints('I', 1007) + el(array([1], one)), b'', ints('i', 5), ints('i', 1) + ints('I', 23), ints('i', 1000), COMPOSITE + b'x', ints('i', 1) + ints('I', 1) + el(b'x')]),
    ('_record', [array([1], COMPOSITE, oid=2249)]),
    ('mood', [b'happy']), ('posint', [one]), ('strange', [b'x', b'\xff']), ('int2vector', [b'1 2']), ('oidvector', [b'1 2']), ('_void', [array([1], b'')]), ('_numeric', [array([1], ints('hhHHh', 1, 0, 0, 0, 5), oid=1700)]), ('daterange', [b'\x02' + el(i4(0)) + el(i4(2**31 - 1))]),
]


async def show_encode(link, label, oid, values):
    try:
        state = await link.prepare([oid])
    except Exception as e:
        print('encode', label, 'prepare', describe(e))
        return
    for v in values:
        text = show(v)[:70]
        try:
            [(fmt, data)] = await link.encode(state, v)
            print('encode', label, text, '->', fmt, None if data is None else data if fmt == 0 else data.hex())
        except Exception as e:
            print('encode', label, text, '!!', describe(e))


async def show_decode(link, label, oid, values):
    try:
        state = await link.prepare([], [('c', oid)])
    except Exception as e:
        print('decode', label, 'prepare', describe(e))
        return
    for data in values:
        try:
            [[v]] = await link.decode(state, [data])
            print('decode', label, data.hex()[:80], '->', show(v), [tuple(r.items()) for r in [v] if isinstance(r, asyncpg.Record)])
        except Exception as e:
            print('decode', label, data.hex()[:80], '!!', describe(e, short=True))


async def main():
    link = Link()
    link.connect()
    settings = link.p.get_settings()
    settings.register_data_types(TYPES)
    oids = {**OID, **{t['name']: t['oid'] for t in TYPES}}
    assert not {n for n, _ in ENCODE + DECODE} - set(oids), {n for n, _ in ENCODE + DECODE} - set(oids)
    for name, values in ENCODE:
        await show_encode(link, name, oids[name], values)
    print('encode endless', end=' ')
    try:
        await link.encode(await link.prepare([1007]), endless)
    except Exception as e:
        print(type(e).__name__, type(e.__cause__).__name__, ascii(str(e.__cause__)))
    for name, values in DECODE:
        await show_decode(link, name, oids[name], values)
    for t in TYPES:
        codec = settings.get_data_codec(t['oid'])
        print(t['name'], repr(codec))
        state = await link.prepare([t['oid']], [('c', t['oid'])])
        print('  ', state._get_parameters(), state._get_attributes(), state._init_types())
    await registered(link, settings)
    bad_types(settings)
    await random_bytes(link)


class Boom(Exception): pass


def boom(*a): raise Boom('boom')


async def registered(link, settings):
    calls = []

    def note(f):
        def g(*a):
            calls.append(a)
            return f(*a)
        return g
    add = settings.add_python_codec
    add(23, 'int4', 'pg_catalog', [], 'scalar', note(str), note(int), 'text')
    await show_encode(link, 'text int4', 23, [5, 'x', None, [1]])
    await show_decode(link, 'text int4', 23, [b'7', b'x', b'\xff'])
    await show_encode(link, 'text _int4', 1007, [[5]])
    print(settings.get_data_codec(23), settings.get_data_codec(23, ignore_custom_codec=True))
    state = await link.prepare([23], [('c', 23)], ignore_custom_codec=True)
    print(await link.encode(state, 5))
    settings.remove_python_codec(23, 'int4', 'pg_catalog')
    await show_encode(link, 'removed int4', 23, [5])
    add(23, 'int4', 'pg_catalog', [], 'scalar', note(lambda v: v.to_bytes(4, 'big') if v != 9 else 'str'), note(lambda b: b), 'binary')
    await show_encode(link, 'binary int4', 23, [5, 9])
    await show_decode(link, 'binary int4', 23, [b'abc'])
    for name in ('timestamp', 'timestamptz', 'date', 'time', 'timetz', 'interval', 'numeric', 'int4', 'uuid', 'bit', 'point'):
        try:
            add(OID[name], name, 'pg_catalog', [], 'scalar', note(lambda v: v), note(lambda v: v), 'tuple')
        except Exception as e:
            print('tuple', name, describe(e))
            continue
        await show_encode(link, 'tuple ' + name, OID[name], [(1,), (1, 2), (1, 2, 3), (1, 2, 3, 4), (), None, 5, [1], ('x', 'y', 'z'), (2**70, 2**70, 2**70)])
        await show_decode(link, 'tuple ' + name, OID[name], [ints('i', 8), ints('q', 2**40), ints('qi', 5, 6), ints('qii', 5, 6, 7), b''])
        settings.remove_python_codec(OID[name], name, 'pg_catalog')
    add(20003, 'pair', 'public', TYPES, 'composite', note(lambda v: (v[1], v[0])), note(lambda v: ('dec', v)), 'tuple')
    await show_encode(link, 'tuple pair', 20003, [('x', 1), 5, (1, 2)])
    await show_decode(link, 'tuple pair', 20003, [COMPOSITE, b''])
    add(20003, 'pair', 'public', TYPES, 'composite', boom, boom, 'text')
    await show_encode(link, 'boom', 20003, [5])
    await show_decode(link, 'boom', 20003, [b'x'])
    settings.remove_python_codec(20003, 'pair', 'public')
    print(len(calls), calls[:12], calls[-6:])
    settings.register_data_types(TYPES)
    for args in ((114, 'json', 'pg_catalog', 'scalar', 'pg_contrib.hstore', None), (30001, 'hstore', 'public', 'scalar', 'pg_contrib.hstore', None), (30002, 'mine', 'public', 'scalar', 'int', None), (30003, 'mine2', 'public', 'scalar', 'nothing', None),
                 (30003, 'mine2', 'public', 'scalar', 'nothing', 'text'), (30003, 'mine2', 'public', 'scalar', 'int4', 'text'), (30004, 'mine3', 'public', 'scalar', 'text', 'binary'), (30005, 'm', 'public', 'scalar', 'text', 'xml'), (30006, 'm6', 'public', 'scalar', 25, 'text')):
        try:
            settings.set_builtin_type_codec(*args)
            print(args, repr(settings.get_data_codec(args[0])))
        except Exception as e:
            print(args, describe(e))
    hs = lambda *kv: ints('i', len(kv)) + b''.join(el(k) + el(v) for k, v in kv)
    await show_encode(link, 'hstore', 30001, [{'a': 'b', 'c': None}, {}, {'a': 5}, {5: 'a'}, {None: 'a'}, 5, None, [('a', 'b')], 'ab', [1]])
    await show_decode(link, 'hstore', 30001, [hs(), hs((b'a', b'b'), (b'c', None)), hs((None, b'x')), ints('i', 5), b'', ints('i', 1) + el(b'a') + ints('i', -2), ints('i', 1) + el(b'a') + ints('i', 9), ints('i', 1) + ints('i', -3), hs((b'\xff', b'')), hs((b'a', b'1'), (b'a', b'2'))])
    for fmt in ('xml', None, 5):
        try:
            add(23, 'int4', 'pg_catalog', [], 'scalar', str, int, fmt)
        except Exception as e:
            print(fmt, describe(e))
    for args in ((-1, 'x', 'y', [], 'scalar', str, int, 'text'), (2**32, 'x', 'y', [], 'scalar', str, int, 'text'), (23, 'x', 'y', [], 'scalar', None, None, 'text')):
        try:
            add(*args)
            print(settings.get_data_codec(args[0]))
        except Exception as e:
            print(type(e).__name__)


def bad_types(settings):
    for t in (typ(9998, 'new', b'b'), typ(40001, '_new', b'b', elemtype=9997, elemtype_name='new'), typ(40002, 'c', b'c'), typ(40003, 'c', b'c', attrtypoids=[49999], attrnames=['a']), typ(40004, 'd', b'd'), typ(40005, 'r', b'r'), typ(40006, 'm', b'm'),
              typ(40007, 'dd', b'd', basetype=48000, basetype_name='far'), typ(40008, 'rr', b'r', range_subtype=48001, range_subtype_name='far'), typ(40009, 'mm', b'm', range_subtype=48001, range_subtype_name='far')):
        try:
            settings.register_data_types([t])
            print(t['name'], repr(settings.get_data_codec(t['oid'])))
        except Exception as e:
            print(t['name'], describe(e))


def sane(name, data):
    # Whether all lengths in data are 1,000 at most, where the decoder reads
    # them. The counts are those of the values in DECODE.
    def lengths(data, at, inner=None):
        while at + 4 <= len(data):
            n = struct.unpack('!i', data[at:at + 4])[0]
            at += 4
            if not -1 <= n <= 1000 or inner and n > 0 and not inner(data[at:at + n]):
                return False
            at += max(n, 0)
        return True
    if name in TEXTS:
        return b'""' not in data
    if name == 'int4multirange':
        return lengths(data, 4, lambda b: lengths(b, 1))
    if name in ('int4range', 'floatrange', 'daterange'):
        return lengths(data, 1)
    return lengths(data, 12 + 8 * struct.unpack('!i', data[:4])[0])


TEXTS = ('_strange', '_semi')


async def random_bytes(link):
    r = rng('containers')
    link.p.get_settings().remove_python_codec(23, 'int4', 'pg_catalog')
    link.p.get_settings().register_data_types(TYPES)
    text = b'{}{}{},,"\\ ab\0[]:=1NULL;'
    # No record in a value: a broken length in one moves the place where the
    # next count is read.
    for name in ('_int4', '_text', '_strange', '_semi', '_box', 'int4range', 'int4multirange', 'floatrange', '_void', '_numeric', 'daterange'):
        values = [v for v in dict(DECODE)[name] if name in TEXTS or len(v) >= 4 and (name[0] != '_' or len(v) > 20 and 0 < struct.unpack('!i', v[:4])[0] < 4)]
        oid = {**OID, **{t['name']: t['oid'] for t in TYPES}}[name]
        with Group('bytes ' + name) as g:
            state = await link.prepare([], [('c', oid)])
            for _ in range(300):
                data = bytearray(r.choice(values))
                head = 0 if name in TEXTS else 1 if 'range' in name else 12 + 8 * struct.unpack('!i', data[:4])[0]
                if name == 'int4multirange':
                    head = 4
                for _ in range(r.randrange(1, 4)):
                    if name in TEXTS:
                        data.insert(r.randrange(len(data) + 1), r.choice(text))
                    elif len(data) > head:
                        data[r.randrange(head, len(data))] = r.choice((0, 1, 2, 3, 255))
                if not sane(name, data):
                    continue
                try:
                    [[v]] = await link.decode(state, [bytes(data)])
                    g.add('%s -> %s' % (data.hex(), show(v)))
                except Exception as e:
                    g.add('%s !! %s' % (data.hex(), describe(e, short=True)))


asyncio.run(main())
