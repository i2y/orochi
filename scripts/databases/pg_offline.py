"""pg8000, scramp and dateutil before there is a connection: conversions, placeholders, the exchange of SCRAM, dates."""
import datetime
import decimal
import enum
import inspect
import ipaddress
import os
import pickle
import uuid

import asn1crypto.pem
import asn1crypto.x509
import dateutil.parser
import dateutil.relativedelta
import dateutil.rrule
import dateutil.tz
import pg8000
import pg8000.dbapi
import pg8000.legacy
import pg8000.native
import scramp
from pg8000 import converters, core
from pg8000.native import PGInterval, Range
from scramp import core as scram

from common import attempt, show, title


class Color(enum.Enum):
    RED = 'red'


class Level(enum.IntEnum):
    LOW = 1


title('modules')
print(pg8000.__version__, scramp.__version__)
for module in (pg8000, pg8000.dbapi, pg8000.legacy, pg8000.native):
    print(module.__name__, sorted(module.__all__) if hasattr(module, '__all__') else None)
    for name, value in sorted(vars(module).items()):
        if inspect.isclass(value) and value.__module__ == module.__name__:
            print('  ', name, [c.__name__ for c in value.__mro__], [(k, show(inspect.signature(m))) for k, m in sorted(vars(value).items()) if inspect.isfunction(m)])
        elif inspect.isfunction(value) and value.__module__ == module.__name__:
            print('  ', name, show(inspect.signature(value)))

title('to the server')
values = [
    None, True, False, 0, -5, 2**70, 1.5, -0.0, 1e300, float('inf'), float('nan'), '', 'plain', "it's", 'a"b\\c', 'NULL', 'null', 'a b', '{x,y}', '日本語', b'', b'\x00\xff', bytearray(b'ab'), memoryview(b'x'), datetime.date(2026, 1, 2), datetime.datetime(2026, 1, 2, 3, 4, 5, 60),
    datetime.datetime(2026, 1, 2, 3, 4, 5, tzinfo=datetime.timezone(datetime.timedelta(hours=9))), datetime.time(1, 2, 3, 4), datetime.time(1, tzinfo=datetime.UTC), datetime.timedelta(days=-3, seconds=7, microseconds=5), decimal.Decimal('1.50'), decimal.Decimal('1E+20'),
    decimal.Decimal('NaN'), uuid.UUID(int=5), Color.RED, Level.LOW, ipaddress.ip_address('10.0.0.1'), ipaddress.ip_network('::1/128'), PGInterval(years=2, days=3), Range(1, 5), Range(None, decimal.Decimal('2.5'), '(]'), Range(is_empty=True), Range(datetime.date(2026, 1, 2), None),
    {'a': [1, None, 'é"']}, [], [1, 2, None], [[1.5, 2], [3, 4]], ['a', '', 'NULL', 'with space', 'q"', 'b\\s', None, 'é,'], [b'\x01'], [{'a': 1}], [(1, 'a b', None), (2, 'c')], (1, 'x', None, (2, 'y z')), [True, False], [datetime.date(2026, 1, 2)], [Range(1, 2)], object, 3 + 4j,
]
for value in values:
    attempt(show(value), converters.make_param, converters.PY_TYPES, value)
    attempt('  literal', converters.literal, value)
for name in ('plain', 'With "quotes"', '', 'zero\0', 5, 'é'):
    attempt(f'identifier {name!r}', converters.identifier, name)
print(sorted((k.__name__, v) for k, v in converters.PY_PG.items()))

title('from the server')
texts = {
    'bool': ['t', 'f', ''], 'bytes': ['\\x', '\\x00ff', '\\x0', 'xx'], 'numeric': ['1.50', 'NaN', 'Infinity', '-Infinity', '1e5', 'x'], 'int': ['5', '-0', 'x', ''],
    'date': ['2026-01-02', '0044-03-15 BC', '294276-12-31', 'infinity', '-infinity', '2026-13-01', '01/02/2026'],
    'time': ['03:04:05', '03:04:05.5', '24:00:00', '03:04:05.123456', '03:04', '03:04:60'],
    'timestamp': ['2026-01-02 03:04:05', '2026-01-02 03:04:05.000007', 'infinity', '0044-03-15 12:00:00 BC', '294276-12-31 23:59:59.999999', '2026-01-02', 'Fri Jan 02 03:04:05 2026', '10000-01-01 00:00:00', 'random'],
    'timestamptz': ['2026-01-02 03:04:05+00', '2026-01-02 03:04:05.5+09', '2026-01-02 03:04:05-03:30', '2026-01-02 03:04:05.123456-12', '-infinity', '10000-01-01 00:00:00+00', '0001-01-01 00:00:00+00:19:32', 'random'],
    'interval': ['1 day', '-1 days +02:03:04', '1 year 2 mons 3 days 04:05:06.789', '00:00:01', '-00:00:01.5', '@ 1 day 2 hours ago', 'P1Y2M3DT4H5M6.7S', 'PT-1S', '1-2', '3 4:05:06', '-1-2 +3 -4:05:06', '-1-2 3 -4:05:06', '1 century', '2 weeks', 'strange', '', '5 lightyears'],
    'inet': ['10.0.0.1', '10.0.0.1/8', '::1', '::ffff:1.2.3.4/128', 'x', '1.2.3.4/33'], 'json': ['{"a": [1, 2.5, null, "\\u00e9"]}', '5', '"x"', '{', 'NaN'], 'point': ['(1.5,2)', '(1e300,-0)', '(1)', ''], 'vector': ['1 2 3', '', 'x'],
    'uuid': ['00000000-0000-0000-0000-000000000005', '5'], 'record': ['(1,"a b",)', '()', '("a""b","c\\\\d")', '(,,)', '((1,2))'],
    'int4range': ['[1,5)', '(,5]', 'empty', '[1,)', '[a,b)'], 'daterange': ['[2026-01-02,2026-02-03)'], 'numrange': ['[1.5,2.5]'], 'tsrange': ['["2026-01-02 03:04:05","2026-01-03 00:00:00")', '[,)'], 'tstzrange': ['["2026-01-02 03:04:05+00",)'],
    'int4multirange': ['{[1,5),[7,9)}', '{}'], 'tsmultirange': ['{["2026-01-02 03:04:05","2026-01-03 00:00:00")}'],
    'int_array': ['{1,2,NULL}', '{{1,2},{3,4}}', '{}', '{{},{}}', '{', '', '[0:1]={1,2}'], 'string_array': ['{a,"b c","d\\"e","NULL",NULL,"",é}', '{"{x}",","}', '{{a},{"b"}}'], 'bool_array': ['{t,f,NULL}'], 'bytes_array': ['{"\\\\x00ff"}'],
    'date_array': ['{2026-01-02,infinity}'], 'timestamp_array': ['{"2026-01-02 03:04:05",NULL}'], 'json_array': ['{"{\\"a\\": 1}"}'], 'interval_array': ['{"1 day",01:00:00}'], 'numeric_array': ['{1.50,NaN}'], 'uuid_array': ['{00000000-0000-0000-0000-000000000005}'], 'int4range_array': ['{"[1,5)",empty}'],
    'cidr_array': ['{10.0.0.0/8,::1}'], 'daterange_array': ['{"[2026-01-02,2026-02-03)"}'], 'float_array': ['{1.5,NaN,Infinity,-0}'], 'time_array': ['{03:04:05}'], 'int4multirange_array': ['{"{[1,5)}"}'],
}
for kind, items in texts.items():
    for text in items:
        attempt(f'{kind} {text!r}', getattr(converters, kind + '_in'), text)
        if kind.endswith('interval'):
            attempt('  kept', converters.pg_interval_in, text)
a = PGInterval(years=1, months=2, weeks=1, days=3, hours=4, minutes=5, seconds=6.5, microseconds=7)
print(a, repr(a), a.normalize(), a == PGInterval(months=14, days=10, seconds=14706.500007), a == 5, PGInterval() == PGInterval(days=0), PGInterval(days=1, hours=2).to_timedelta())
attempt('too long', a.to_timedelta)
print(Range(1, 2) == Range(1, 2), Range(1, 2) != Range(1, 3), Range(is_empty=True) == Range(is_empty=True), Range(1, 2) == 5, str(Range(1)), repr(Range('a', 'b', '[]')))
print(converters.PG_PY_ENCODINGS)
for encoding in sorted(set(converters.PG_PY_ENCODINGS.values()) - {None}):
    attempt(encoding, 'aé'.encode, encoding, 'replace')

title('placeholders')
queries = [
    'SELECT :a, :b_1, :a', "SELECT ':a', \":b\", :c", "SELECT E'\\':a', :b", 'SELECT :a::int, x::text', 'SELECT 1 -- :a\n, :b', 'SELECT /* :a /* :b */ */ :c', 'SELECT $$ :a $$, :b', 'SELECT $t$ :a $$ :b $t$, :c', 'SELECT :é, :1', "SELECT 'it''s :a', :b", 'SELECT a[1:2], :c', 'SELECT :stream',
    'SELECT %s, %%, %s', "SELECT '%s', %s", 'SELECT %d', 'SELECT %(a)s, %(b)s, %(a)s', 'SELECT ?, "?", ?', 'SELECT :1, :2', 'SELECT 5 % 2', 'SELECT %s::int -- %s', '',
]
for query in queries:
    def native():
        statement, make = pg8000.native.to_statement(query)
        return statement, make({'a': 1, 'b': 2, 'c': 3, 'b_1': 4, 'é': 5})
    attempt(repr(query), native)

    def legacy():
        statement, make = pg8000.legacy.to_statement(query)
        return statement, make({'a': 1, 'b': 2, 'c': 3, 'b_1': 4, 'é': 5})
    attempt('  legacy', legacy)
    for style in ('format', 'qmark', 'numeric', 'named', 'pyformat'):
        attempt(f'  {style}', pg8000.dbapi.convert_paramstyle, style, query, {'a': 1, 'b': 2, 'c': 3, 'b_1': 4} if style in ('named', 'pyformat') else (1, 2))

title('errors')
for name in ('Warning', 'Error', 'InterfaceError', 'DatabaseError', 'DataError', 'OperationalError', 'IntegrityError', 'InternalError', 'ProgrammingError', 'NotSupportedError', 'ArrayContentNotSupportedError'):
    e = getattr(pg8000.dbapi, name)({'S': 'ERROR', 'M': 'é'})
    again = pickle.loads(pickle.dumps(e))
    print(' ', name, repr(e), str(e), type(again) is type(e), again.args == e.args)
attempt('no user', pg8000.dbapi.connect, None)
attempt('both', pg8000.dbapi.connect, 'u', database='x', startup_params={'database': 'y'})
attempt('type', pg8000.dbapi.connect, 'u', startup_params={'x': 5})
attempt('no socket', pg8000.dbapi.connect, 'u', unix_sock='missing.sock')
attempt('no address', pg8000.dbapi.connect, 'u', host=None)
for f in (lambda: pg8000.dbapi.Binary(b'a'), lambda: pg8000.dbapi.DateFromTicks(1e9), lambda: pg8000.dbapi.TimeFromTicks(1e9), lambda: pg8000.dbapi.TimestampFromTicks(1e9), lambda: pg8000.dbapi.Date(2026, 1, 2), lambda: pg8000.dbapi.Time(1, 2, 3), lambda: pg8000.dbapi.Timestamp(2026, 1, 2, 3, 4, 5)):
    attempt('type', f)
for chunks in ([b'a', b'b'], (c for c in 'xy'), 5):
    attempt('chunks', lambda: list(core._iter_chunks(chunks)))

title('SCRAM')
KEY = os.environ.get('TEST_KEY')
certificate = None
if KEY:
    text = open(KEY, encoding='ascii').read()
    certificate = text[text.index('-----BEGIN CERTIFICATE'):]


def exchange(name, password='pencil', other=None, binding=None, server_binding=None, change=None, mechanisms=None, user='user', iterations=None):
    """The messages of client and server up to an error."""
    mechanism = scramp.ScramMechanism(name)
    information = mechanism.make_auth_info(other or password, salt=b'0123456789abcdef', iteration_count=iterations)
    print('   ', [show(i) for i in information])
    client = scramp.ScramClient(mechanisms or [name], user, password, channel_binding=binding, c_nonce='rOprNGfwEbeRWgbNEkqO')
    print('   ', client.mechanism_name, client.gs2_header)
    server = mechanism.make_server(lambda u: information if u == user else None, channel_binding=server_binding, s_nonce='%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0')
    try:
        for give, take in ((client.get_client_first, server.set_client_first), (server.get_server_first, client.set_server_first), (client.get_client_final, server.set_client_final), (server.get_server_final, client.set_server_final)):
            message = give()
            print('    >', message)
            take(change(message) if change else message)
        return 'complete'
    except scramp.ScramException:
        print('    server', server.error, server.stage, client.stage)
        attempt('    final', server.get_server_final)
        raise


mechanisms = ('SCRAM-SHA-1', 'SCRAM-SHA-256', 'SCRAM-SHA-512', 'SCRAM-SHA3-512')
for name in mechanisms:
    attempt(name, exchange, name)
    attempt(name, exchange, name + '-PLUS', binding=('tls-unique', b'some bytes'), server_binding=('tls-unique', b'some bytes'))
attempt('wrong', exchange, 'SCRAM-SHA-256', other='pen')
attempt('other binding', exchange, 'SCRAM-SHA-256-PLUS', binding=('tls-unique', b'some bytes'), server_binding=('tls-unique', b'other bytes'))
attempt('needs binding', exchange, 'SCRAM-SHA-256-PLUS')
attempt('best', exchange, 'SCRAM-SHA-256', mechanisms=['SCRAM-SHA-1', 'SCRAM-SHA-256'])
attempt('iterations', exchange, 'SCRAM-SHA-256', iterations=5000)
attempt('few iterations', exchange, 'SCRAM-SHA-256', iterations=5)
attempt('user', exchange, 'SCRAM-SHA-256', user='a=b,c')
attempt('password', exchange, 'SCRAM-SHA-256', password='ⅸ pässwörd\u00a0')
attempt('unknown', exchange, 'SCRAM-MD5')
for old, new in (('n,,', 'y,,'), ('n,,', 'p=x,,'), ('n=user', 'n=us=er'), ('i=4096', 'i=0'), ('i=4096', 'i=x'), ('r=rOpr', 'r=xxxx'), ('p=', 'p=AA'), ('p=', 'p=!'), ('v=', 'e='), ('v=', 'v=AA'), ('c=biws', 'c=eSws'), (',', ''), ('s=', 't=')):
    attempt(f'{old} -> {new}', exchange, 'SCRAM-SHA-256', change=lambda m: m.replace(old, new, 1))
if certificate:
    der = asn1crypto.pem.unarmor(certificate.encode())[2]
    attempt('certificate', exchange, 'SCRAM-SHA-256-PLUS', server_binding=('tls-server-end-point', certificate), binding=('tls-server-end-point', bytes(scram.CBindData.from_der(der))))
    x = asn1crypto.x509.Certificate.load(der)
    print(' ', x.subject.native, x.issuer.human_friendly, x.not_valid_before, x.serial_number, x.signature_algo, x.hash_algo, x.valid_domains, x.sha256_fingerprint, x.public_key.byte_size, x.self_signed)
    print(' ', [(e['extn_id'].native, show(e['extn_value'].native)[:200]) for e in x['tbs_certificate']['extensions']], x.dump(True) == der)
for text in ('user', 'a\u00adb', '\u00aa', '\u2168', 'x\u0007', '\u0627\u0031', '\u06271\u0628', '', ' ', 'a\u00a0b', '\u0221', '\ue000', '\U000e0001', 'ß', 'Å', '\ufb01'):
    attempt(f'saslprep {text!a}', scramp.utils.saslprep, text)

title('dateutil')
default = datetime.datetime(2026, 1, 2)
for text in ('2026-01-02T03:04:05Z', '2026-01-02T03:04:05.123456789+09:00', '20260102T030405', 'Jan 5 1999 3pm', '5th of March 2020 at 10:30', '10/11/12', '2003-09-25 10:49:41,502', 'Thu, 25 Sep 2003 10:49:41 -0300', '99', 'today', '', '13:61', '2026-02-30', '12 h 5 m', "1996.July.10 AD 12:08 PM", 'UTC+3 2020-01-01',
             '294276-12-31', '0044-03-15 12:00:00 BC'):
    attempt(repr(text), lambda: dateutil.parser.parse(text, default=default))
    attempt('  iso', dateutil.parser.isoparse, text)
attempt('fuzzy', lambda: dateutil.parser.parse('It was on the 3rd of May 2001, at noon', fuzzy_with_tokens=True, default=default))
attempt('day first', lambda: (dateutil.parser.parse('10/11/12', dayfirst=True), dateutil.parser.parse('10/11/12', yearfirst=True)))
delta = dateutil.relativedelta.relativedelta(datetime.datetime(2026, 3, 1), datetime.datetime(2024, 2, 29, 5))
print(' ', delta, datetime.date(2024, 1, 31) + dateutil.relativedelta.relativedelta(months=1), delta * 2, -delta, bool(delta), delta.normalized())
print(' ', [str(d) for d in dateutil.rrule.rrule(dateutil.rrule.MONTHLY, count=5, byweekday=dateutil.rrule.FR(-1), dtstart=default)], str(dateutil.rrule.rrulestr('DTSTART:20260102T000000\nRRULE:FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE;COUNT=4')))
tz = dateutil.tz.tzstr('EST5EDT')
print(' ', tz, [datetime.datetime(2026, m, 1, tzinfo=tz).isoformat() for m in (1, 7)], dateutil.tz.tzoffset('X', 3600), dateutil.tz.UTC, dateutil.tz.tzutc() is dateutil.tz.tzutc())
from dateutil.zoneinfo import get_zonefile_instance  # noqa: E402
attempt('zones', lambda: [datetime.datetime(2026, m, 1, tzinfo=get_zonefile_instance().get('Europe/Berlin')).isoformat() for m in (1, 7)])
