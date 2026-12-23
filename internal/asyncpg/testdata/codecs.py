# The codecs of the scalar types: what goes to the server for a value, and the
# value of what comes from it.

import asyncio
import datetime as dt
import decimal
import fractions
import ipaddress
import struct
import uuid

import asyncpg
from asyncpg import BitString, Box, Circle, Line, LineSegment, Path, Point, Polygon
from asyncpg.pgproto import pgproto
from asyncpg.protocol import protocol

from wire import Group, Link, describe, print, rng, show

D = decimal.Decimal
OID = protocol.BUILTIN_TYPE_NAME_MAP
utc = dt.timezone.utc
inf, nan = float('inf'), float('nan')


class Index:
    def __init__(self, n): self.n = n
    def __index__(self): return self.n
    def __repr__(self): return 'Index %s' % self.n


class Int:
    def __init__(self, n): self.n = n
    def __int__(self): return self.n
    def __repr__(self): return 'Int %s' % self.n


class Float:
    def __float__(self): return 1.5
    def __repr__(self): return 'Float'


class Bad:
    def __int__(self): raise KeyError('int')
    def __index__(self): raise KeyError('index')
    def __float__(self): raise KeyError('float')
    def __str__(self): raise KeyError('str')
    def __len__(self): raise KeyError('len')
    def __repr__(self): return '<Bad>'


class Str(str): pass


class Zone(dt.tzinfo):
    def __init__(self, delta): self.delta = delta
    def utcoffset(self, d): return self.delta
    def dst(self, d): return None
    def tzname(self, d): return 'zone'
    def __repr__(self): return 'Zone'


class Duck:
    def __init__(self, **kw): self.__dict__.update(kw)
    def __repr__(self): return 'Duck'


def moved(**kw):
    return dt.timezone(dt.timedelta(**kw))


INTS = [0, 1, -1, True, 127, 32767, 32768, -32768, -32769, 2**31 - 1, 2**31, -2**31, -2**31 - 1, 2**32 - 1, 2**32,
        2**63 - 1, 2**63, -2**63, -2**63 - 1, 2**64 - 1, 2**64, 10**40, -10**40, 1.5, inf, nan, '5', b'5', None, D('7.9'), D('1e30'), fractions.Fraction(7, 2),
        Index(5), Int(6), Index(2**70), Int(2**70), Bad(), object, [], (1,)]
FLOATS = [0.0, -0.0, 1.5, 1e300, -1e300, 3.4028234e38, 3.4028236e38, 1e-46, inf, -inf, nan, 5, 10**400, '1.5', Index(3), Int(3), Float(), Bad(), D('1.25'), None]
TEXTS = ['', 'abc', '\u3042\U0001f600', 'a\0b', '\udc80', 'x' * 300, Str('sub'), b'abc', 5, None, Bad()]
BUFFERS = [b'', b'abc', bytearray(b'xy'), memoryview(b'abcdef'), memoryview(b'abcdef')[::2], memoryview(bytearray(b'ab')), 'abc', 5, None, [1]]
DATES = [dt.date(2000, 1, 1), dt.date(1, 1, 1), dt.date(1, 1, 2), dt.date(9999, 12, 31), dt.date(9999, 12, 30), dt.date(2024, 2, 29),
         dt.date(1900, 3, 1), dt.datetime(2024, 5, 6, 7, 8), '2024-01-01', 5, None, Duck(toordinal=lambda: 730121), Duck(toordinal=lambda: 2**40), Duck(toordinal=lambda: 'x')]
STAMPS = [dt.datetime(2000, 1, 1), dt.datetime(1, 1, 1), dt.datetime(1, 1, 1, 0, 0, 0, 1), dt.datetime(9999, 12, 31, 23, 59, 59, 999999),
          dt.datetime(9999, 12, 31, 23, 59, 59, 999998), dt.datetime(1999, 12, 31, 23, 59, 59, 999999), dt.datetime(2024, 2, 29, 12, 30, 45, 123456),
          dt.datetime(2024, 1, 1, tzinfo=utc), dt.datetime(2024, 1, 1, tzinfo=moved(hours=9)), dt.datetime(2024, 1, 1, tzinfo=Zone(dt.timedelta(hours=-3, seconds=1))),
          dt.datetime(2024, 1, 1, tzinfo=Zone(None)), dt.datetime(2024, 1, 1, tzinfo=Zone(5)), dt.datetime(9999, 12, 31, 23, 59, 59, 999999, tzinfo=utc), dt.datetime(1, 1, 1, tzinfo=utc),
          dt.datetime(1, 1, 1, tzinfo=moved(hours=3)), dt.datetime(2024, 7, 1, 10, fold=1), dt.date(2024, 7, 1), dt.date(1, 1, 1), dt.time(1), 'now', 5, None]
TIMES = [dt.time(0), dt.time(23, 59, 59, 999999), dt.time(12, 34, 56, 789), dt.time(1, 2, tzinfo=utc), dt.time(1, 2, tzinfo=moved(hours=-5, minutes=-30)),
         dt.time(1, 2, tzinfo=moved(seconds=3601)), dt.time(1, 2, tzinfo=Zone(None)), dt.datetime(2024, 1, 1, 3, 4, 5, 6), dt.datetime(2024, 1, 1, 3, tzinfo=moved(hours=1)),
         dt.timedelta(1), '10:00', None, Duck(hour=1, minute=2, second=3, microsecond=4, tzinfo=utc), Duck(hour='x')]
SPANS = [dt.timedelta(0), dt.timedelta(-1), dt.timedelta(5, 6, 7), dt.timedelta(microseconds=-1), dt.timedelta(999999999, 86399, 999999), dt.timedelta(-999999999),
         5, None, Duck(days=1, seconds=2**40, microseconds=3), Duck(days=2**70), Duck(days='x')]
DECIMALS = [D(0), D('-0'), D('0.00'), D('0E+10'), D('0E-10'), D(1), D('-1.5'), D('12345.6789'), D('10000'), D('100000000'), D('0.0001'), D('0.00001'),
            D('1e-16383'), D('1e-16384'), D('1e100'), D('1e131071'), D('1e262143'), D('1e262144'), D('1e999999'), D('NaN'), D('-NaN'), D('sNaN'), D('Infinity'), D('-Infinity'),
            D('9' * 60 + '.' + '1' * 45), 5, -7, 10**50, 1.5, 0.1, inf, nan, '3.14', ' 3.14 ', 'x', (0, (1, 2), -1), (1, (), 0), True, None, b'5', [1], fractions.Fraction(1, 2)]
ADDRESSES = ['127.0.0.1', '::1', '10.0.0.0/8', '10.1.2.3/8', '2001:db8::/32', '2001:db8::1/32', '1.2.3', '1.2.3.4/33', '', 5, 2**40, -1, None, b'\x01\x02\x03\x04', b'abc',
             ipaddress.ip_address('1.2.3.4'), ipaddress.ip_network('10.0.0.0/24'), ipaddress.ip_interface('10.0.0.5/24'), ipaddress.ip_interface('::5/64'), ('1.2.3.4', 24), 'fe80::1%eth0', [1]]
UUIDS = ['12345678-1234-5678-1234-567812345678', '12345678123456781234567812345678', '1234567-81234567812345678123456780', 'ABCDEFabcdef00001111222233334444',
         '1234', '1' * 37, 'g' * 32, '\u3042' * 11, '1' * 31 + '-', '1' * 33, '1' * 36, '-' * 32, uuid.UUID(int=5), pgproto.UUID('0' * 32), b'1' * 16, 5, None, Duck(bytes=b'123'), Duck(bytes='x'), Str('1' * 32)]
PAIRS = [Point(1, 2), (1, 2), [1.5, inf], (1,), (1, 2, 3), ('a', 'b'), 'ab', 5, None, {0: 1, 1: 2}, (Bad(), 1), (nan, -0.0)]
SEGMENTS = [((1, 2), (3, 4)), Box((1, 2), (3, 4)), LineSegment((1, 2), (3, 4)), ((1, 2),), (1, 2), 5, None, [[1, 2], [3, 4], [5, 6]], ((1, 2), (3,))]
PATHS = [(), [], [(1, 2)], ((1, 2), (3, 4)), Path((1, 2), (3, 4)), Path((1, 2), is_closed=True), Polygon((1, 2), (3, 4)), {(1, 2)}, [(1,)], [1], 5, None, 'ab', Duck(), {1: 2}]
SNAPSHOTS = [(1, 2, ()), [1, 2, [3, 4]], (2**64 - 1, 2**64 - 1, (2**64 - 1,)), (2**64, 1, ()), (-1, 1, ()), (1, 2, (-1,)), (1, 2, (2**64,)), (1, 2, ('x',)), (1.5, 2, ()), ('a', 2, ()), (1, 2), (1, 2, 3), 5, None, (Index(1), Int(2), ()), (1, 2, (Index(3),))]
TIDS = [(1, 2), [2**32 - 1, 65535], (2**32, 1), (1, 65536), (-1, 1), (1, -1), (2**70, 1), ('a', 1), (1.5, 1), (1,), (1, 2, 3), 5, None, (Index(1), 2)]
JSONS = ['{}', '', '[1]', 5, None, {'a': 1}, b'{}']
BITS = [BitString('1010'), BitString(''), BitString('1010 1111 1'), b'\xff', b'', bytearray(b'ab'), memoryview(b'abcd'), '1010', 5, None, BitString.frombytes(b'\xf0', 4)]

ENCODE = {
    'bool': [True, False, None, 0, 1, 'x', Bad()],
    'int2': INTS, 'int4': INTS, 'int8': INTS, 'oid': INTS, 'xid8': INTS, 'pg_lsn': INTS[:22],
    'float4': FLOATS, 'float8': FLOATS,
    'text': TEXTS, 'varchar': TEXTS, 'xml': TEXTS[:3], 'json': JSONS, 'jsonb': JSONS, 'jsonpath': JSONS, 'regclass': TEXTS[:3], 'money': TEXTS[:3], 'cstring': TEXTS[:3], 'unknown': TEXTS[:3],
    'macaddr': TEXTS, 'bytea': BUFFERS, 'char': BUFFERS,
    'date': DATES, 'timestamp': STAMPS, 'timestamptz': STAMPS, 'time': TIMES, 'timetz': TIMES, 'interval': SPANS,
    'numeric': DECIMALS, 'inet': ADDRESSES, 'cidr': ADDRESSES, 'uuid': UUIDS,
    'point': PAIRS, 'box': SEGMENTS, 'lseg': SEGMENTS, 'line': [(1, 2, 3), Line(1, 2, 3), (1, 2), 'abc', None, 5], 'path': PATHS, 'polygon': PATHS,
    'circle': [((1, 2), 3), Circle((1, 2), 3), (1, 2), ((1,), 2), ((1, 2),), 5, None],
    'txid_snapshot': SNAPSHOTS, 'tid': TIDS, 'bit': BITS, 'varbit': BITS, 'void': [None, 5, 'x'], 'record': [(1,), None],
    'aclitem': TEXTS[:3], 'tsvector': TEXTS[:3],
}

# Types without an encoder, or without any codec.
NONE = ['any', 'internal', 'pg_node_tree', 'anyenum', 'gtsvector', 'pg_brin_bloom_summary']


def ints(fmt, *values):
    return struct.pack('!' + fmt, *values)


def numeric(weight, sign, dscale, *digits):
    return ints('hhHH', len(digits), weight, sign, dscale) + ints('%dh' % len(digits), *digits)


def stamp(n):
    return ints('q', n)


DAY = 86400 * 10**6
DECODE = {
    'bool': [b'\0', b'\1', b'\2', b'', b'\1\1'],
    'int2': [ints('h', -5), b'', b'\0', b'\0\0\0'], 'int4': [ints('i', -2**31), b'abc', b'\0' * 8], 'int8': [ints('q', -2**63), b'\0' * 4],
    'oid': [b'\xff' * 4], 'xid8': [b'\xff' * 8, b'\x7f' + b'\xff' * 7],
    'float4': [ints('f', x) for x in (1.5, 0.1, inf, nan, -0.0)] + [b'\0'], 'float8': [ints('d', x) for x in (1.5, 0.1, -inf, nan, -0.0)] + [b'\0'],
    'text': [b'', b'abc', '\u3042\U0001f600'.encode(), b'\xff', b'a\0b', b'\xed\xa0\x80', b'\xe3\x81'],
    'json': [b'{"a": 1}'], 'jsonb': [b'\1{}', b'\2{}', b'', b'\1', b'\1\xff'], 'jsonpath': [b'\1$', b'\0$'],
    'bytea': [b'', b'\0\xff'], 'void': [b'', b'x'], 'regclass': [b'pg_class'], 'macaddr': [b'08:00:2b:01:02:03'],
    'date': [ints('i', x) for x in (0, -1, 2921939, 2921940, 2921941, -730119, -730120, -730121, 2**31 - 1, 2**31 - 2, -2**31, -2**31 + 1, 8824)] + [b'\0'],
    'timestamp': [stamp(x) for x in (0, 1, -1, 252455615999999999, 252455616000000000, -63082281600000000, -63082281600000001, 2**63 - 1, 2**63 - 2, -2**63, -2**63 + 1, 762000000123456, -DAY, -DAY - 1)] + [b'\0' * 7, b'\0' * 9],
    'time': [stamp(x) for x in (0, DAY - 1, DAY, -1, -60 * 10**6, -3600 * 10**6, 2**63 - 1, 2**63 - 2, -2**63, -2**63 + 1, 45296000789, 25 * 3600 * 10**6)],
    'timetz': [stamp(x) + ints('i', z) for x in (0, 45296000789, -1, 2**63 - 1) for z in (0, 3600, -19800, 59, -59, 86399, 86400, -86340, -86400, 2**31 - 1, -2**31)] + [stamp(0)],
    'interval': [stamp(x) + ints('ii', d, m) for x in (0, -1, DAY + 1, 2**63 - 1, 2**63 - 2, -2**63 + 1) for d, m in ((0, 0), (1, 2), (-1, -2), (5, 12), (5, -13), (2**31 - 1, 0), (0, 2**31 - 1), (0, -2**31), (-2**31, -2**31))],
    'numeric': [numeric(0, 0, 0), numeric(0, 0, 5), numeric(0, 0xC000, 0), numeric(0, 0xD000, 0), numeric(0, 0xF000, 0), numeric(0, 0, 0, 1), numeric(0, 0, 0, 9999), numeric(0, 0x4000, 2, 12, 5000),
                numeric(1, 0, 0, 1, 0), numeric(2, 0, 0, 1), numeric(-1, 0, 4, 1), numeric(-1, 0, 1, 5000), numeric(-2, 0, 8, 1), numeric(0, 0, 3, 123, 4560), numeric(0, 0, 9, 123, 4560), numeric(0, 0, 0, 10, 20), numeric(100, 0, 3, 7),
                numeric(-100, 0, 402, 7), numeric(0, 0, 4, 1, 2)[:-1], numeric(0, 0, 0, 1)[:-3], numeric(3, 0x4000, 7, 1, 22, 333, 4444, 5555, 6660), numeric(0, 0x1234, 0, 5), numeric(0, 0, 0, 0), numeric(0, 0, 2, 100)],
    'inet': [bytes([2, 32, 0, 4, 1, 2, 3, 4]), bytes([2, 24, 0, 4, 1, 2, 3, 4]), bytes([3, 128, 0, 16]) + bytes(15) + b'\1', bytes([3, 64, 0, 16]) + bytes(15) + b'\1', bytes([2, 33, 0, 4, 1, 2, 3, 4]),
             bytes([4, 32, 0, 4, 1, 2, 3, 4]), bytes([2, 32, 1, 4, 1, 2, 3, 4]), bytes([2, 32, 0, 5, 1, 2, 3, 4, 5]), bytes([2, 32, 0, 4, 1]), bytes([255, 32, 0, 4]), bytes([2, 32, 2, 4, 1, 2, 3, 4]), bytes([2, 32, 0, 255]), b''],
    'cidr': [bytes([2, 24, 1, 4, 1, 2, 3, 0]), bytes([2, 32, 1, 4, 1, 2, 3, 4]), bytes([2, 24, 1, 4, 1, 2, 3, 4]), bytes([2, 24, 0, 4, 1, 2, 3, 0]), bytes([3, 64, 1, 16]) + bytes(16), bytes([9, 64, 1, 16])],
    'uuid': [bytes(range(16)), b'', bytes(15), bytes(17)],
    'point': [ints('dd', 1, 2), ints('d', 1)], 'box': [ints('dddd', 3, 4, 1, 2)], 'lseg': [ints('dddd', 3, 4, 1, 2)], 'line': [ints('ddd', 1, 2, nan)], 'circle': [ints('ddd', 1, 2, 3)],
    'path': [b'\0' + ints('i', 0), b'\1' + ints('idd', 1, 2, 3), b'\0' + ints('idddd', 2, 1, 2, 3, 4), b'\0' + ints('idd', 2, 1, 2), b'\2' + ints('i', 0), b'\0' + ints('i', 1000)],
    'polygon': [ints('i', 0), ints('idddd', 2, 1, 2, 3, 4), b''],
    'txid_snapshot': [ints('iQQ', 0, 1, 2), ints('iQQQQ', 2, 1, 2**64 - 1, 3, 2**63), ints('iQQQ', 2, 1, 2, 3), ints('i', 1)],
    'tid': [ints('IH', 2**32 - 1, 65535), b'\0' * 5],
    'bit': [ints('i', 4) + b'\xa0', ints('i', 0), ints('i', 9) + b'\xa0', ints('i', 9) + b'\xa0\x80', ints('i', -1), ints('i', 100)],
    'any': [b'x'], 'pg_node_tree': [b'x'], 'pg_brin_bloom_summary': [b'x'],
}


async def main():
    link = Link()
    link.connect()
    for name in ENCODE:
        try:
            state = await link.prepare([OID[name]])
        except Exception as e:
            print('encode', name, 'prepare', describe(e))
            continue
        for v in ENCODE[name]:
            if name in ('timestamptz', 'time') and isinstance(v, dt.datetime) and v.tzinfo is None and v.year in (1, 9999, 1999, 2000):
                continue  # the local time zone
            try:
                [(fmt, data)] = await link.encode(state, v)
                print('encode', name, show(v)[:60], '->', fmt, None if data is None else data.hex() if len(data) < 60 else (len(data), data[:20].hex()))
            except Exception as e:
                print('encode', name, show(v)[:60], '!!', describe(e))
    for name in NONE:
        try:
            await link.prepare([OID[name]])
            print('encode', name)
        except Exception as e:
            print('encode', name, '!!', describe(e))
    for name in DECODE:
        try:
            state = await link.prepare([], [('c', OID[name])])
        except Exception as e:
            print('decode', name, 'prepare', describe(e))
            continue
        for data in DECODE[name]:
            try:
                [[v]] = await link.decode(state, [data])
                print('decode', name, data.hex()[:60], '->', show(v))
            except Exception as e:
                print('decode', name, data.hex()[:60], '!!', describe(e))
    await random_values(link)


async def random_values(link):
    # Many values, of which the checksum is shown.
    r = rng('values')
    epoch = dt.datetime(2000, 1, 1)
    makers = {
        'date': lambda: dt.date.fromordinal(r.randint(1, 3652059)),
        'timestamp': lambda: dt.datetime.min + dt.timedelta(r.randrange(3652058), r.randrange(86400), r.randrange(10**6)),
        'timestamptz': lambda: (epoch + dt.timedelta(r.randrange(-700000, 2900000), r.randrange(86400), r.randrange(10**6))).replace(tzinfo=r.choice([utc, moved(minutes=r.randrange(-900, 900))])),
        'time': lambda: dt.time(r.randrange(24), r.randrange(60), r.randrange(60), r.randrange(10**6)),
        'interval': lambda: dt.timedelta(r.randrange(-10**6, 10**6), r.randrange(86400), r.randrange(10**6)),
        'numeric': lambda: D(('-' if r.random() < .5 else '') + str(r.getrandbits(r.randrange(1, 200)))).scaleb(r.randrange(-60, 60)),
        'float4': lambda: r.uniform(-1e30, 1e30), 'float8': lambda: r.uniform(-1e300, 1e300),
        'int8': lambda: r.getrandbits(64) - 2**63, 'uuid': lambda: uuid.UUID(int=r.getrandbits(128)),
        'inet': lambda: ipaddress.ip_address(r.getrandbits(32)),
    }
    for name, make in makers.items():
        with Group('values ' + name) as g:
            state = await link.prepare([OID[name]], [('c', OID[name])])
            for _ in range(300):
                v = make()
                [(_, data)] = await link.encode(state, v)
                state2 = await link.prepare([], [('c', OID[name])])
                [[w]] = await link.decode(state2, [data])
                g.add('%s %s %s' % (show(v), data.hex(), show(w)))
    # Random bytes for each decoder.
    for name in DECODE:
        if name in ('any', 'interval'):
            continue
        sizes = sorted({len(d) for d in DECODE[name]} | {4, 8, 12, 20})
        with Group('bytes ' + name) as g:
            state = await link.prepare([], [('c', OID[name])])
            for _ in range(300):
                data = bytearray(r.randbytes(r.choice(sizes)))
                if name == 'numeric':
                    # The original reads outside of its buffer when there are
                    # fewer digits than the scale takes away.
                    data[:8] = numeric(r.randrange(-3, 6), r.choice([0, 0x4000]), r.randrange(8, 40), *[0] * ((len(data) - 8) // 2))[:8]
                elif name in ('path', 'polygon', 'txid_snapshot') and len(data) >= 4:
                    # The original makes the room for any count before it reads an item.
                    data[:5 if name == 'path' else 4] = bytes(5 if name == 'path' else 4)
                elif name == 'bit' and len(data) >= 4:
                    data[:4] = ints('i', r.randrange(-3, 1000))
                try:
                    [[v]] = await link.decode(state, [bytes(data)])
                    g.add('%s -> %s' % (data.hex(), show(v)))
                except Exception as e:
                    g.add('%s !! %s' % (data.hex(), describe(e, short=True)))


asyncio.run(main())
