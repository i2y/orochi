"""PyMySQL and aiomysql before there is a connection: converters, escaping, packets, authentication, errors, options."""
import collections
import copy
import datetime
import decimal
import enum
import hashlib
import inspect
import io
import pickle
import random
import struct
import time
from contextlib import redirect_stdout
from pathlib import Path

import aiomysql
import pymysql
from pymysql import _auth, charset, connections, converters, cursors, err, optionfile, protocol, times
from pymysql.constants import CLIENT, COMMAND, CR, ER, FIELD_TYPE, FLAG, SERVER_STATUS

from common import attempt, show, title


class Color(enum.Enum):
    RED = 1


class Level(enum.IntEnum):
    LOW = 1


class Word(str):
    pass


class Pair(collections.namedtuple('Pair', 'a b')):
    pass


title('modules')
for module in (pymysql, aiomysql):
    print(module.__name__, sorted(module.__all__))
    for name in sorted(module.__all__):
        value = getattr(module, name)
        print('  ', name, show(value) if not inspect.isfunction(value) and not inspect.ismodule(value) else type(value))
for module in (connections, cursors, converters, protocol, _auth, err, times, charset, optionfile, aiomysql.connection, aiomysql.cursors, aiomysql.pool, aiomysql.utils):
    for name, value in sorted(vars(module).items()):
        if inspect.isclass(value) and value.__module__ == module.__name__:
            print(module.__name__, name, [c.__name__ for c in value.__mro__], (inspect.getdoc(value) or '').splitlines()[:1])
            for key, member in sorted(vars(value).items()):
                if inspect.isfunction(member):
                    print('    ', key, show(inspect.signature(member)), member.__code__.co_varnames[:4], member.__qualname__, inspect.iscoroutinefunction(member))
        elif inspect.isfunction(value) and value.__module__ == module.__name__:
            print(module.__name__, name, show(inspect.signature(value)), inspect.iscoroutinefunction(value))
for module in (CLIENT, COMMAND, CR, ER, FIELD_TYPE, FLAG, SERVER_STATUS):
    names = {k: v for k, v in vars(module).items() if k.isupper()}
    print(module.__name__, len(names), hashlib.sha256(repr(sorted(names.items())).encode()).hexdigest())

title('escaping')
values = [
    None, True, False, 0, -5, 2**70, 1.5, -0.0, 1e300, 1e-7, 1e16, 123456789012345678.0, float('inf'), float('-inf'), float('nan'), 'plain', "it's", 'a"b', 'back\\slash', 'new\nline\r\t\b\x1a\0', '日本語 😀',
    '\udce9', Word("sub'class"), b'', b'bytes\x00\xff\'"\\', bytearray(b"array'"), memoryview(b'view'), (), (1, 'a', None), [1.5, b'x'], [(1, 2), (3, 4)], {1}, frozenset(['q']), {'a': 1}, Pair(1, 'b'), range(3),
    datetime.date(2026, 1, 2), datetime.date(1, 1, 1), datetime.datetime(2026, 1, 2, 3, 4, 5), datetime.datetime(2026, 1, 2, 3, 4, 5, 60), datetime.datetime(9999, 12, 31, 23, 59, 59, 999999, datetime.timezone.utc),
    datetime.time(1, 2, 3), datetime.time(1, 2, 3, 4), datetime.timedelta(0), datetime.timedelta(days=3, hours=5, microseconds=7), datetime.timedelta(seconds=-1), datetime.timedelta(days=-3, seconds=7),
    time.struct_time((2026, 1, 2, 3, 4, 5, 6, 7, 0)), decimal.Decimal('1.50'), decimal.Decimal('1E+20'), decimal.Decimal('-0E-10'), decimal.Decimal('NaN'), decimal.Decimal('Infinity'), Color.RED, Level.LOW, object, 3 + 4j,
    Path('/a/b'),
]
for value in values:
    attempt(show(value), converters.escape_item, value, 'utf8mb4')
    attempt('  with all conversions', converters.escape_item, value, 'utf8mb4', mapping=converters.conversions)
attempt('no default', converters.escape_item, object(), 'utf8mb4', {int: converters.escape_int})
attempt('sets', converters.escape_set, {5}, 'utf8mb4')
attempt('prefixed', converters.escape_bytes_prefixed, bytes(range(256)))
attempt('all bytes', converters.escape_bytes, bytes(range(256)))
attempt('all characters', converters.escape_string, ''.join(map(chr, range(300))))
attempt('not a string', converters.escape_string, 5)
print(sorted((k.__name__, v.__name__) for k, v in converters.encoders.items()))
print(sorted((k, v.__name__) for k, v in converters.decoders.items()))

title('decoding')
texts = [
    '2026-01-02 03:04:05', '2026-01-02T03:04:05.6', '2026-01-02 03:04:05.123456', '2026-01-02 03:04:05.1234567', '2026-02-31 03:04:05', '0000-00-00 00:00:00', '2026-01-02', '2026-1-2', '26-01-02', '2026-13-01', '', 'random',
    '1:2:3', '03:04:05', '03:04:05.5', '-03:04:05.000001', '838:59:59', '-838:59:59.999999', '25:61:61', '99:99:99', '24:00:00', '٣-٤-٥', '٠٣:٠٤:٠٥', ' 03:04:05', '03:04:05 ', '2026-01-02 03:04', '1-2-3-4', '+1-2-3', '1_0-1_0-1_0',
]
for convert in (converters.convert_datetime, converters.convert_timedelta, converters.convert_time, converters.convert_date):
    for text in texts:
        attempt(f'{convert.__name__} {text!a}', convert, text)
        if text.isascii():
            attempt('  bytes', convert, text.encode())
    attempt('bytes not ascii', convert, b'\xff')
    attempt('None', convert, None)
for kind, converter in sorted(converters.decoders.items()):
    for text in ('12', '1.5', '-0', '1e5', 'x', ' 7 ', '1_000', 'nan'):
        attempt(f'{kind} {text!r}', converter, text)

title('mogrify')
connection = pymysql.connections.Connection(defer_connect=True, user='u', password='p')
connection.server_status = 0
cursor = connection.cursor()
queries = [
    ('SELECT 1', None), ('SELECT %s', 1), ('SELECT %s', 'x'), ('SELECT %s, %s', (1, "a'b")), ('SELECT %s', ([1, 2, 3],)), ('SELECT %(a)s, %(b)s, %(a)s', {'a': b'\xff', 'b': None}), ('SELECT %s', ()), ('SELECT %s', (1, 2)),
    ('SELECT 100%', None), ('SELECT 100%', ()), ('SELECT 100%%', ()), ('SELECT %d', (1,)), ('SELECT %s', ({'a': 1},)), ('SELECT %(x)s', {'a': 1}), ('SELECT %s', {'a': 1}), ('SELECT %s', {1, }), ('SELECT %(a)s', [1]),
    ('SELECT %s', (float('nan'),)), ('%s %%s %s', ('%s', '%')), ('SELECT %s', bytearray(b'x')), (b'SELECT %s', (1,)), ('IN %s', (('a', 'b'),)), ('IN %s', ((),)),
]
for status in (0, SERVER_STATUS.SERVER_STATUS_NO_BACKSLASH_ESCAPES):
    connection.server_status = status
    for prefix in (False, True):
        connection._binary_prefix = prefix
        for query, args in queries:
            attempt(f'{query!r} % {show(args)}', cursor.mogrify, query, args)
        attempt('escape', connection.escape, "a'b\\c")
        attempt('escape', connection.escape, b"a'b\\c\xe9")
        attempt('literal', connection.literal, [1, "a'b"])
for name in ('Error', 'Warning', 'Nothing'):
    attempt(name, getattr, cursor, name)
for f in (cursor.fetchone, cursor.fetchall, cursor.fetchmany, lambda: cursor.scroll(1), lambda: cursor.execute('SELECT 1'), lambda: cursor.executemany('INSERT INTO t (a) VALUES (%s)', [1]), lambda: next(cursor),
          lambda: connection.ping(False), connection.commit, connection.thread_id, lambda: connection.kill('x'), lambda: connection.cursor(cursors.SSDictCursor).fetchone(), connection.get_host_info, connection.character_set_name, connection.insert_id):
    attempt('without a connection', f)
print(cursor.description, cursor.rowcount, cursor.arraysize, cursor.rownumber, connection.open)
for query in ('INSERT INTO t VALUES (%s)', 'insert into t (a, b) values (%s, %s)', 'REPLACE t VALUE ( %s , %s ) ;', 'INSERT INTO t (a) VALUES (%(a)s) ON DUPLICATE KEY UPDATE a = VALUES(a)', 'INSERT INTO t VALUES (%s, NOW())',
              'INSERT INTO t SELECT %s', 'INSERT INTO `values` (a)\nVALUES\n(%s,\n%s)\n', 'INSERT INTO t VALUES (%s) -- end', 'UPDATE t SET a = %s', 'INSERT INTO t (`a%%b`) VALUES (%s)', 'INSERTS INTO t VALUES (%s)', 'İNSERT t VALUES (%s)'):
    m = cursors.RE_INSERT_VALUES.match(query)
    print(' ', repr(query), m and m.groups())

title('packets')
r = random.Random(5)


def read_all(data, calls):
    packet = protocol.MysqlPacket(data, 'utf-8')
    out = []
    for name, args in calls:
        try:
            out.append(getattr(packet, name)(*args))
        except Exception as e:
            out.append(f'{type(e).__name__}: {e}')
        out.append(packet._position)
    return out


methods = [('read', (3,)), ('read', (0,)), ('advance', (2,)), ('advance', (-1,)), ('rewind', ()), ('rewind', (4,)), ('get_bytes', (2, 3)), ('get_bytes', (1,)), ('read_uint8', ()), ('read_uint16', ()), ('read_uint24', ()),
           ('read_uint32', ()), ('read_uint64', ()), ('read_string', ()), ('read_length_encoded_integer', ()), ('read_length_coded_string', ()), ('read_struct', ('<xHI',)), ('is_ok_packet', ()), ('is_eof_packet', ()), ('is_auth_switch_request', ()),
           ('is_extra_auth_data', ()), ('is_resultset_packet', ()), ('is_load_local_packet', ()), ('is_error_packet', ()), ('check_error', ())]
for size in (0, 1, 2, 5, 9, 20, 300):
    for first in (0, 1, 250, 251, 252, 253, 254, 255):
        data = (bytes([first]) + r.randbytes(size))[:size]
        print(' ', size, first, read_all(data, r.sample(methods, len(methods)) + [('read_all', ()), ('read_uint8', ()), ('read', (1,))]))
for n in (0, 250, 251, 65535, 65536, (1 << 24) - 1, 1 << 24, (1 << 64) - 1, 1 << 64, -1):
    encoded = attempt(f'lenenc {n}', connections._lenenc_int, n)
    if encoded:
        print('   ', protocol.MysqlPacket(encoded, 'utf-8').read_length_encoded_integer())


def field(name, type_code, flags=0, charsetnr=45, length=80, scale=0):
    def text(s):
        return bytes([len(s.encode())]) + s.encode()
    return text('def') + text('db') + text('tbl') + text('org') + text(name) + text(name) + b'\x0c' + struct.pack('<HIBHBxx', charsetnr, length, type_code, flags, scale)


for f in (field('id', FIELD_TYPE.LONG, 0x4203), field('名前', FIELD_TYPE.VAR_STRING), field('b', FIELD_TYPE.BLOB, 144, 63), field('d', FIELD_TYPE.NEWDECIMAL, 0, 63, 12, 2), field('old', FIELD_TYPE.VAR_STRING, 0, 8), field('x', FIELD_TYPE.VAR_STRING, 0, 999)):
    p = protocol.FieldDescriptorPacket(f, 'utf-8')
    print(' ', p, p.description(), p.__dict__, p.get_column_length())
attempt('short field', protocol.FieldDescriptorPacket, field('id', FIELD_TYPE.LONG)[:-5], 'utf-8')
attempt('field ascii', protocol.FieldDescriptorPacket, field('名前', FIELD_TYPE.LONG), 'ascii')
for wrapper, data in ((protocol.OKPacketWrapper, b'\0\xfc\x10\x27\x05\x0a\x00\x01\x00message'), (protocol.EOFPacketWrapper, b'\xfe\x02\x00\x0a\x00'), (protocol.LoadLocalPacketWrapper, b'\xfb/some/file'),
                      (protocol.OKPacketWrapper, b'\xfe\0\0'), (protocol.EOFPacketWrapper, b'\0'), (protocol.LoadLocalPacketWrapper, b'\0')):
    w = attempt(wrapper.__name__, lambda: wrapper(protocol.MysqlPacket(data, 'utf-8')))
    if w is not None:
        print('   ', {k: v for k, v in vars(w).items() if k != 'packet'}, w.get_all_data())
        attempt('missing', getattr, w, 'nothing')
out = io.StringIO()
with redirect_stdout(out):
    protocol.dump_packet(bytes(range(60)))
print('\n'.join(line for line in out.getvalue().splitlines() if not line.startswith('call[')))

title('errors')
for number in sorted(err.error_map) + [999, 1000, 1205, 2013, 65000]:
    for state in (b'#HY000', b''):
        attempt(str(number), err.raise_mysql_exception, b'\xff' + struct.pack('<H', number) + state + 'Fehler für ihn'.encode() + b'\xff')
for name in ('Warning', 'Error', 'InterfaceError', 'DatabaseError', 'DataError', 'OperationalError', 'IntegrityError', 'InternalError', 'ProgrammingError', 'NotSupportedError'):
    e = getattr(err, name)(1234, 'text')
    for level in range(pickle.HIGHEST_PROTOCOL + 1):
        again = pickle.loads(pickle.dumps(e, level))
        assert type(again) is type(e) and again.args == e.args
    print(' ', name, repr(e), str(e), repr(copy.copy(e)), getattr(connections.Connection, name) is getattr(err, name), getattr(aiomysql.connection, name, None) is getattr(err, name))

title('authentication')
for password in (b'', b'secret', 'pässword'.encode('latin-1'), bytes(range(1, 80))):
    for salt in (bytes(range(20)), b'abcdefgh'):
        attempt('native', _auth.scramble_native_password, password, salt)
        attempt('caching', _auth.scramble_caching_sha2, password, salt)
        attempt('xor', _auth._xor_password, password, salt)
        attempt('old', lambda: _auth.scramble_old_password(password, salt))
attempt('crypt', _auth._my_crypt, b'abc', b'xyz')
attempt('crypt', _auth._my_crypt, b'abc', b'x')
attempt('clamp', _auth._scalar_clamp, bytes(range(200, 232)))
attempt('ed25519', _auth.ed25519_password, b'secret', bytes(32))
_auth._have_cryptography = False  # orochi has the package built in, CPython where it is installed
attempt('rsa', _auth.sha2_rsa_encrypt, b'secret', bytes(range(20)), b'key')

title('character sets')
print([(c.id, c.name, c.collation, c.is_default, c.encoding, c.is_binary) for c in charset._charsets._by_id.values()])
for name in ('utf8mb4', 'UTF8MB4', 'latin1', 'cp932', 'koi8u', 'nothing', '', None):
    attempt(str(name), lambda: charset.charset_by_name(name))
for number in (1, 45, 63, 255, 1000):
    attempt(str(number), charset.charset_by_id, number)
for c in charset._charsets._by_id.values():
    if c.is_default:
        attempt(c.name, 'aé日ß'.encode, c.encoding, 'replace')

title('sets of types')
for a in ('STRING', 'BINARY', 'NUMBER', 'DATE', 'TIME', 'TIMESTAMP', 'ROWID'):
    s = getattr(pymysql, a)
    print(' ', a, show(s), [t for t in range(256) if t == s], [t for t in range(256) if not t != s][:3], s == pymysql.STRING, s != {1}, s == frozenset(s), hash(s) == hash(frozenset(s)), show(s | {500}))
attempt('ticks', lambda: (pymysql.DateFromTicks(1e9), pymysql.TimeFromTicks(1e9), pymysql.TimestampFromTicks(1e9), pymysql.Date(2026, 1, 2), pymysql.Time(1, 2), pymysql.Timestamp(2026, 1, 2)))
attempt('Binary', lambda: (pymysql.Binary(b'a'), pymysql.Binary([1, 2]), pymysql.Binary(3)))
attempt('Binary', pymysql.Binary, 'text')

title('options')
Path('my.cnf').write_text('[client]\nuser = "quoted"\npassword=\'it\'\nhost=db.example\nport=3307\nssl-ca=\ndefault_character-set=latin1\nskip\nbind-address=127.0.0.1\n[other]\nuser=%(x)s\n# comment\n', 'utf-8')
parser = optionfile.Parser()
parser.read('my.cnf')
for section, option in (('client', 'user'), ('client', 'password'), ('client', 'default-character-set'), ('client', 'skip'), ('other', 'user'), ('client', 'nothing'), ('nothing', 'user')):
    attempt(f'{section} {option}', parser.get, section, option)


def state(**options):
    c = connections.Connection(defer_connect=True, **options)
    hidden = ('encoders', 'decoders', '_connect_attrs', 'ctx')
    return {k: v for k, v in sorted(vars(c).items()) if k not in hidden}


for options in ({}, {'read_default_file': 'my.cnf'}, {'read_default_file': 'my.cnf', 'read_default_group': 'other', 'user': 'mine'}, {'read_default_file': 'missing.cnf'}, {'db': 'a', 'passwd': 'b'}, {'port': '3306'}, {'port': 5.0}, {'connect_timeout': 0},
                {'read_timeout': 0}, {'write_timeout': -1}, {'compress': True}, {'charset': 'nothing'}, {'password': '日本'}, {'local_infile': True, 'client_flag': CLIENT.MULTI_STATEMENTS}, {'nothing': 1}, {'ssl_ca': 'missing.pem'},
                {'ssl': {'verify_mode': 'optional', 'check_hostname': False}}, {'ssl_verify_cert': False}, {'ssl': {'cipher': 'NOTHING'}}, {'ssl_disabled': True, 'ssl': {'ca': 'x'}}):
    attempt(str(options), state, **options)
for sslp in ({}, {'verify_mode': 'required'}, {'verify_mode': True}, {'verify_mode': 'none'}, {'verify_mode': 'strange'}, {'verify_mode': 1}, {'check_hostname': True}):
    ctx = connections.Connection(defer_connect=True)._create_ssl_ctx(sslp)
    print(' ', sslp, ctx.verify_mode, ctx.check_hostname, ctx.verify_flags, ctx.minimum_version)
