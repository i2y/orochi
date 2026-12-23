"""asyncpg against a real PostgreSQL. The program prints what it sees, without anything that changes from one run to the next, so that

    orochi scripts/asyncpg/real.py --password-file FILE postgresql://user@127.0.0.1:port/database > a
    python3.12 scripts/asyncpg/real.py --password-file FILE postgresql://... > b

can be compared (the second with the asyncpg 0.32.0 of PyPI). It makes the
database if it is not there, and in it a schema orochi_test, which it drops at
the end; use a database of its own.
With --speed it measures instead: rows and queries per second.
"""
import argparse
import asyncio
import datetime as dt
import decimal
import ipaddress
import json
import random
import re
import time
import urllib.parse
import uuid
import zlib

import asyncpg

parser = argparse.ArgumentParser()
parser.add_argument('dsn', help='without a password')
parser.add_argument('--password-file')
parser.add_argument('--speed', action='store_true')
options = parser.parse_args()
WHERE = {'dsn': options.dsn}
if options.password_file:
    with open(options.password_file) as f:
        WHERE['password'] = f.read().strip()
write = print


def print(*args):
    write(*[re.sub(r'\bat 0x[0-9a-fA-F]+', 'at 0x', str(a)) for a in args], flush=True)


D = decimal.Decimal
utc = dt.timezone.utc


def text(e):
    out = '%s: %s' % (type(e).__name__, e)
    for name in ('sqlstate', 'detail', 'hint', 'position', 'constraint_name', 'column_name'):
        if getattr(e, name, None):
            out += ' %s=%s' % (name, getattr(e, name))
    return out


async def attempt(coro):
    try:
        return repr(await (coro() if callable(coro) else coro))
    except asyncio.CancelledError:
        return 'cancelled'
    except Exception as e:
        return text(e)


async def fresh(con):
    con.add_log_listener(lambda c, m: None)
    await con.execute('DROP SCHEMA IF EXISTS orochi_test CASCADE; CREATE SCHEMA orochi_test; SET search_path TO orochi_test')
    con._log_listeners.clear()


VALUES = {
    'bool': [True, False], 'int2': [0, -32768, 32767], 'int4': [2**31 - 1, -2**31], 'int8': [2**63 - 1, -2**63], 'float4': [1.5, 0.1, float('inf'), float('nan')], 'float8': [0.1, -1e300, float('-inf')],
    'numeric': [D('0'), D('1.10'), D('-12345678901234567890.123456789'), D('1e-20'), D('1e50'), D('NaN')], 'text': ['', 'abc', '\u3042\U0001f600', "it's"], 'varchar(5)': ['abc'], 'char(5)': ['abc'], 'name': ['n'], '"char"': [b'a'],
    'bytea': [b'', b'\0\xff'], 'date': [dt.date(2024, 2, 29), dt.date(1, 1, 1), dt.date(9999, 12, 31)], 'time': [dt.time(1, 2, 3, 4), dt.time(23, 59, 59, 999999)], 'timetz': [dt.time(1, 2, tzinfo=dt.timezone(dt.timedelta(hours=9))), dt.time(1, 2, tzinfo=dt.timezone(dt.timedelta(hours=-3, minutes=-30)))],
    'timestamp': [dt.datetime(2024, 1, 2, 3, 4, 5, 6), dt.datetime(1, 1, 1), dt.datetime(9999, 12, 31, 23, 59, 59, 999999)], 'timestamptz': [dt.datetime(2024, 1, 2, tzinfo=utc), dt.datetime(1900, 1, 1, tzinfo=dt.timezone(dt.timedelta(hours=5)))],
    'interval': [dt.timedelta(0), dt.timedelta(-1, 5, 7), dt.timedelta(400, 1)], 'uuid': [uuid.UUID(int=5), '12345678123456781234567812345678'], 'json': ['{"a": [1, 2]}'], 'jsonb': ['{"b": 1, "a": 2}'], 'jsonpath': ['$.a[*]'],
    'inet': ['1.2.3.4', '10.0.0.1/8', '::1', ipaddress.ip_interface('2001:db8::1/64')], 'cidr': ['10.0.0.0/8', '2001:db8::/32'], 'macaddr': ['08:00:2b:01:02:03'], 'point': [(1, 2.5)], 'box': [((1, 2), (3, 4))], 'lseg': [((1, 2), (3, 4))],
    'line': [(1, 2, 3)], 'path': [[(1, 2), (3, 4)], asyncpg.Path((1, 2), (3, 4), is_closed=True)], 'polygon': [[(1, 2), (3, 4), (5, 0)]], 'circle': [((1, 2), 3)], 'bit(5)': [asyncpg.BitString('10101')], 'varbit': [asyncpg.BitString('1010 1')],
    'int4range': [(1, 5), (), asyncpg.Range(1, None), asyncpg.Range(empty=True)], 'numrange': [asyncpg.Range(D('1.5'), D('2.5'), upper_inc=True)], 'daterange': [(dt.date(2024, 1, 1), dt.date(2024, 2, 1))], 'tstzrange': [(dt.datetime(2024, 1, 1, tzinfo=utc), None)], 'int4multirange': [[(1, 3), (5, 9)], []],
    'int4[]': [[], [1, None, 3], [[1, 2], [3, 4]]], 'text[]': [['a', 'b,c', '"', None, '']], 'numeric[]': [[D('1.5'), None]], 'uuid[]': [[uuid.UUID(int=1)]], 'int4range[]': [[asyncpg.Range(1, 2), None]], 'bool[]': [[True, False]], 'oid': [5], 'tid': [(1, 2)], 'money': ['$1.50'], 'tsvector': ["'a' 'b'"], 'xid8': [2**40], 'pg_lsn': [2**33],
}


async def values(con):
    await con.execute("SET timezone TO 'UTC'")
    for name, items in VALUES.items():
        for v in items:
            print(name, repr(v)[:60], '->', await attempt(con.fetchrow('SELECT $1::%s AS v, $1::%s::text AS t' % (name, name), v)))
        for v in (object(), 'x' * 5, 5, []):
            print('  ', type(v).__name__, (await attempt(con.fetchval('SELECT $1::%s' % name, v))).split(' at 0x')[0][:300])
    r = random.Random(1)
    for name, make in {'numeric': lambda: D(r.getrandbits(r.randrange(1, 180))).scaleb(r.randrange(-40, 20)) * r.choice((1, -1)), 'timestamptz': lambda: dt.datetime(1, 1, 2, tzinfo=utc) + dt.timedelta(r.randrange(3600000), r.randrange(86400), r.randrange(10**6)), 'float8': lambda: r.uniform(-1e200, 1e200),
                       'interval': lambda: dt.timedelta(r.randrange(-10**5, 10**5), r.randrange(86400), r.randrange(10**6)), 'inet': lambda: ipaddress.ip_address(r.getrandbits(128)), 'int8': lambda: r.getrandbits(64) - 2**63}.items():
        items = [make() for _ in range(500)]
        rows = await con.fetch('SELECT v, v::text AS t FROM unnest($1::%s[]) AS v' % name, items)
        print(name, len(rows), [x['v'] for x in rows] == items, zlib.crc32(' '.join(x['t'] for x in rows).encode()))
    print(await con.fetchrow("SELECT NULL AS a, ARRAY[ROW(1, 'a'), ROW(2, NULL)] AS b, ROW(1, ROW(2.5, '{1,2}'::int[])) AS c, '[2:3]={1,2}'::int[] AS d, 'infinity'::timestamptz AS e, '-infinity'::date AS f, '1 year 2 mons 3 days'::interval AS g"))


async def user_types(con):
    await con.execute("""
        CREATE TYPE mood AS ENUM ('sad', 'ok', 'happy');
        CREATE TYPE pair AS (a int, b text);
        CREATE TYPE deep AS (p pair, ps pair[], m mood, n numeric);
        CREATE DOMAIN positive AS int CHECK (value > 0);
        CREATE DOMAIN moods AS mood[];
        CREATE TYPE floats AS RANGE (subtype = float8);
        CREATE TABLE things (id serial PRIMARY KEY, m mood, p pair, d deep, n positive, f floats, ms mood[], at timestamptz DEFAULT '2024-01-01Z');
    """)
    q = 'INSERT INTO things (m, p, d, n, f, ms) VALUES ($1, $2, $3, $4, $5, $6) RETURNING *'
    print(await con.fetchrow(q, 'ok', (1, 'x'), ((1, 'a'), [(2, 'b'), None], 'sad', D('1.5')), 5, (1.5, None), ['ok', None, 'sad']))
    print(await con.fetchrow(q, None, {'a': 1, 'b': None}, None, None, asyncpg.Range(empty=True), []))
    for args in ((('bad',) + (None,) * 5), (None, (1,), None, None, None, None), (None, None, None, -1, None, None), (5,) + (None,) * 5, (None, None, None, 'x', None, None)):
        print(await attempt(con.fetchrow(q, *args)))
    stmt = await con.prepare('SELECT * FROM things WHERE m = $1 AND p = $2')
    clean = lambda t: [str(x) for x in ([(a.name, a.type.name, a.type.kind, a.type.schema) for a in t] if t and hasattr(t[0], 'type') else [(a.name, a.kind, a.schema) for a in t])]
    print(clean(stmt.get_parameters()), clean(stmt.get_attributes()))
    await con.set_type_codec('jsonb', encoder=json.dumps, decoder=json.loads, schema='pg_catalog')
    await con.set_type_codec('mood', encoder=str.lower, decoder=str.upper, schema='orochi_test')
    await con.set_type_codec('interval', encoder=lambda v: (v[0], v[1], v[2]), decoder=lambda v: ('interval',) + tuple(v), schema='pg_catalog', format='tuple')
    await con.set_type_codec('pair', encoder=lambda v: (len(v), v), decoder=lambda v: '%s-%s' % (v[0], v[1]), schema='orochi_test', format='tuple')
    print(await con.fetchrow("SELECT $1::jsonb AS j, $2::mood AS m, $3::interval AS i, $4::pair AS p, ARRAY[$2::mood] AS ms", {'k': [1, None]}, 'SAD', (1, 2, 3), 'four'))
    for name, schema in (('jsonb', 'pg_catalog'), ('mood', 'orochi_test'), ('interval', 'pg_catalog'), ('pair', 'orochi_test')):
        await con.reset_type_codec(name, schema=schema)
    print(await con.fetchrow("SELECT '{}'::jsonb AS j, 'sad'::mood AS m, '1 day'::interval AS i"))
    print(await con.fetchrow("SELECT ARRAY[ROW(1, 'x'), NULL]::pair[] AS ps, ARRAY[1, 2]::positive[] AS ns, ARRAY['[1,2]', 'empty']::floats[] AS fs, '{[1,2), [5,)}'::floats_multirange AS fm, '{sad,ok}'::moods AS ms, ROW(ROW(1, 'x'), NULL, 'ok', 2.50)::deep AS d"))
    print(await attempt(con.fetchrow('SELECT $1::pair[] AS ps, $2::positive[] AS ns, $3::floats[] AS fs, $4::floats_multirange AS fm, $5::moods AS ms, $6::deep[] AS d',
                                     [(1, 'x'), None, (None, None)], [3, 4], [(1.5, 2), asyncpg.Range(empty=True)], [(1, 2), (5, None)], ['happy', None], [((1, 'a'), [], None, None)])))
    # A type that is made after others were looked up, one that changes, and the same name in another schema.
    await con.execute("CREATE TYPE late AS (x int, y mood[]); ALTER TYPE mood ADD VALUE 'furious'")
    print(await con.fetchrow("SELECT ROW(1, '{furious}')::late AS l, 'furious'::mood AS m"))
    print(await con.fetchval("SELECT ROW(1, '{ok}')::late"))
    await con.execute('ALTER TYPE late ADD ATTRIBUTE z text')
    print(await attempt(con.fetchval("SELECT ROW(1, '{ok}', 'new')::late")), await attempt(con.fetchval("SELECT ROW(1, '{ok}', 'new')::late")))
    await con.reload_schema_state()
    print(await attempt(con.fetchval("SELECT ROW(1, '{ok}', 'new')::late")))
    print(await attempt(con.set_type_codec('nothing', encoder=str, decoder=str)))


async def statements(con):
    print(await con.execute('CREATE TABLE t (a int PRIMARY KEY, b text)'), await con.execute("INSERT INTO t VALUES (1, 'x'), (2, NULL)"), await con.execute('UPDATE t SET b = $1 WHERE a > $2', 'y', 0))
    print(await con.fetch('SELECT * FROM t ORDER BY a'), await con.fetchval('SELECT count(*) FROM t'), await con.fetchrow('SELECT * FROM t WHERE a = 100'))
    for q, *args in (('SELEC 1',), ('SELECT * FROM missing',), ('INSERT INTO t VALUES (1)',), ('SELECT 1/0',), ('SELECT $1::int', 2**40), ('SELECT $1::int',), ('SELECT 1', 5), ('SELECT nothing FROM t',), ("SELECT 'x'::int",), ('CREATE VIEW v AS SELECT $1::int', 5), ('SELECT 1; SELECT 2', ) + (), ('',)):
        print(q, await attempt(con.fetch(q, *args)))
    print(await con.executemany('INSERT INTO t VALUES ($1, $2)', [(n, 'v%d' % n) for n in range(10, 3000)]), await con.fetchval('SELECT sum(a) FROM t'))
    print(await attempt(con.executemany('INSERT INTO t VALUES ($1, $2)', [(5000, 'a'), (1, 'b')])), await con.fetchval('SELECT count(*) FROM t WHERE a = 5000'))
    print(await attempt(con.executemany('INSERT INTO t VALUES ($1, $2)', [(5000, 'a'), ('x', 'b')])), await con.fetchval('SELECT count(*) FROM t WHERE a = 5000'))
    print(await con.fetchmany('INSERT INTO t VALUES ($1, $2) RETURNING a', [(6000, 'a'), (6001, 'b')]))
    stmt = await con.prepare('SELECT a FROM t WHERE a < $1 ORDER BY a')
    print(await stmt.fetch(13), stmt.get_statusmsg(), await stmt.fetchrow(0), stmt.get_query(), 'Index' in str(await stmt.explain(10)) or 'Scan' in str(await stmt.explain(10)))
    async with con.transaction():
        print([r['a'] async for r in con.cursor('SELECT a FROM t ORDER BY a LIMIT 7', prefetch=3)])
        cur = await con.cursor('SELECT a FROM t ORDER BY a')
        print(await cur.fetch(2), await cur.forward(5), await cur.fetchrow())
        inner = con.transaction()
        await inner.start()
        print(await attempt(con.fetch('SELECT 1/0')), await attempt(con.fetch('SELECT 1')))
        await inner.rollback()
        print(await con.fetchval('SELECT 1'), con.is_in_transaction())
    for kw in ({'isolation': 'serializable'}, {'readonly': True}, {'isolation': 'repeatable_read', 'readonly': True}, {'isolation': 'serializable', 'readonly': True, 'deferrable': True}):
        async with con.transaction(**kw):
            print(kw, await con.fetchval('SHOW transaction_isolation'), await con.fetchval('SHOW transaction_read_only'))
    # A plan that changes under a cached statement.
    print(await con.fetch('SELECT * FROM t WHERE a = 1'))
    await con.execute('ALTER TABLE t ADD COLUMN c int DEFAULT 7')
    print(await attempt(con.fetch('SELECT * FROM t WHERE a = 1')), await attempt(con.fetch('SELECT * FROM t WHERE a = 1')))
    # The same with a statement that the program holds.
    held = await con.prepare('SELECT * FROM t WHERE a = $1')
    print(await held.fetch(1))
    await con.execute('ALTER TABLE t DROP COLUMN c')
    print(await attempt(held.fetch(1)), await attempt(held.fetch(1)))
    await con.execute('ALTER TABLE t ALTER COLUMN b TYPE bytea USING b::bytea')
    print(await attempt(con.fetch('SELECT * FROM t WHERE a = 1')), await attempt(con.fetchval('SELECT b FROM t WHERE a = $1', 1)))
    async with con.transaction():
        print(await con.fetch('SELECT * FROM t WHERE a = 1'))
        await con.execute('ALTER TABLE t ADD COLUMN e int')
        print(await attempt(con.fetch('SELECT * FROM t WHERE a = 1')))
    print(await attempt(con.fetch('SELECT * FROM t WHERE a = 1')))
    big = await con.fetch("SELECT n, 'row ' || n AS t, n * 1.5::float8 AS f FROM generate_series(1, 100000) AS n")
    print(len(big), big[0], big[-1], sum(r['n'] for r in big))
    print(len(await con.fetchval("SELECT repeat('x', 20000000)")), len(await con.fetchval('SELECT $1::bytea', bytes(20000000))))


async def copy(con):
    await con.execute('CREATE TABLE c (a int, b text, d numeric)')
    print(await con.copy_records_to_table('c', records=[(n, 'v%d' % n, D(n) / 4) for n in range(20000)], schema_name='orochi_test'), await con.fetchrow('SELECT count(*), sum(a), sum(d) FROM c'))
    got = []

    async def sink(data): got.append(bytes(data))
    print(await con.copy_from_query('SELECT * FROM c WHERE a < $1 ORDER BY a', 3, output=sink, format='csv', header=True), b''.join(got))
    got.clear()
    print(await con.copy_from_table('c', output=sink, schema_name='orochi_test'), sum(map(len, got)))
    data = b''.join(got)

    async def source():
        for k in range(0, len(data), 100000):
            yield data[k:k + 100000]
    print(await con.copy_to_table('c', source=source(), schema_name='orochi_test'), await con.fetchval('SELECT count(*) FROM c'))

    async def broken():
        yield data[:1000]
        raise KeyError('source')
    print(await attempt(con.copy_to_table('c', source=broken(), schema_name='orochi_test')), await con.fetchval('SELECT count(*) FROM c'))
    print(await attempt(con.copy_records_to_table('c', records=[(1, 2, 3)], schema_name='orochi_test')), await attempt(con.copy_records_to_table('missing', records=[(1,)])), await con.fetchval('SELECT 1'))

    async def bad_sink(data): raise KeyError('sink')
    print(await attempt(con.copy_from_table('c', output=bad_sink, schema_name='orochi_test')), await con.fetchval('SELECT 1'))


async def signals(con):
    notes = []
    await con.add_listener('chan', lambda c, pid, chan, load: notes.append((chan, load, pid == c.get_server_pid())))
    con.add_log_listener(on_log := lambda c, m: notes.append(text(m)))
    await con.execute("NOTIFY chan, 'one'")
    await con.fetch("SELECT pg_notify('chan', $1)", 'two')
    await con.execute("DO $$ BEGIN RAISE NOTICE 'careful'; END $$")
    # From another connection, while this one waits.
    sender = await asyncpg.connect(**WHERE)
    await sender.execute("NOTIFY chan, 'three'")
    for _ in range(200):
        if len(notes) == 4:
            break
        await asyncio.sleep(0.01)
    print(notes)
    await sender.close()
    for level in ('DEBUG', 'INFO', 'WARNING'):
        await con.execute("SET client_min_messages TO debug; DO $$ BEGIN RAISE %s 'a %%', 5 USING HINT = 'h', DETAIL = 'd', ERRCODE = '01234'; END $$; RESET client_min_messages" % level)
    print(notes[4:])
    await con.remove_listener('chan', next(iter(con._listeners['chan'])).cb)
    con.remove_log_listener(on_log)
    loop = asyncio.get_running_loop()
    start = loop.time()
    print(await attempt(con.fetch('SELECT pg_sleep(20)', timeout=0.1)), await con.fetchval('SELECT 1'))
    task = asyncio.ensure_future(con.fetch('SELECT pg_sleep(20)'))
    await asyncio.sleep(0.1)
    print(await attempt(con.fetchval('SELECT 1')))
    task.cancel()
    print(await attempt(task), await con.fetchval('SELECT 2'), await attempt(con.execute('SELECT pg_sleep(20)', timeout=0.1)), await con.fetchval('SELECT 3'), loop.time() - start < 10)
    other = await asyncpg.connect(**WHERE)
    pid = other.get_server_pid()
    task = asyncio.ensure_future(other.fetch('SELECT pg_sleep(20)'))
    await asyncio.sleep(0.1)
    await con.fetchval('SELECT pg_terminate_backend($1)', pid)
    print(await attempt(task), other.is_closed())


async def pool():
    async with asyncpg.create_pool(**WHERE, min_size=2, max_size=5, command_timeout=20) as p:
        async def work(n):
            async with p.acquire() as con, con.transaction():
                await con.execute('SELECT pg_sleep(0.001)')
                return await con.fetchval('SELECT $1::int * 2', n)
        print(sum(await asyncio.gather(*map(work, range(200)))), p.get_size() <= 5)
        print(await p.fetchval('SELECT 5'), await attempt(p.fetch('SELECT 1/0')), await attempt(p.fetch('SELECT pg_sleep(9)', timeout=0.1)), await p.fetchrow('SELECT 1 AS a'))
        tasks = [asyncio.ensure_future(p.fetch('SELECT pg_sleep(9)')) for _ in range(10)]
        await asyncio.sleep(0.1)
        for t in tasks:
            t.cancel()
        print({await attempt(t) for t in tasks}, await p.fetchval('SELECT 6'))
        # Connections that the server ends: idle in the pool, and in use.
        async with p.acquire() as a, p.acquire() as b:
            pids = [a.get_server_pid(), b.get_server_pid()]
        killer = await asyncpg.connect(**WHERE)
        print(await killer.fetchval('SELECT count(pg_terminate_backend(p, 5000)) FROM unnest($1::int[]) AS p', pids))
        await asyncio.sleep(0.1)
        print(await asyncio.gather(*[attempt(p.fetchval('SELECT $1::int', n)) for n in range(8)]))
        async with p.acquire() as a:
            pid = a.get_server_pid()
            task = asyncio.ensure_future(a.fetch('SELECT pg_sleep(20)'))
            await asyncio.sleep(0.1)
            await killer.fetchval('SELECT pg_terminate_backend($1, 5000)', pid)
            print(await attempt(task), await attempt(lambda: a.fetchval('SELECT 1')))
        print(await p.fetchval('SELECT 7'), p.get_size() <= 5)
        await killer.close()


async def make_database():
    # CREATE DATABASE wants a connection to another one.
    parts = urllib.parse.urlsplit(options.dsn)
    con = await asyncpg.connect(**{**WHERE, 'dsn': parts._replace(path='/postgres').geturl()})
    name = parts.path[1:]
    if not await con.fetchval('SELECT 1 FROM pg_database WHERE datname = $1', name):
        await con.execute('CREATE DATABASE "%s"' % name.replace('"', '""'))
    await con.close()


async def speed(con):
    async def best(name, n, make):
        times = []
        for _ in range(5):
            start = time.perf_counter()
            await make()
            times.append(time.perf_counter() - start)
        print('%-44s %9.0f per second' % (name, n / min(times)))
    six = "SELECT n, 'row ' || n AS t, n * 1.5::float8 AS f, '2024-01-01Z'::timestamptz + n * '1 s'::interval AS at, n % 2 = 0 AS b, n::int8 AS k FROM generate_series(1, 10000) AS n"
    await best('rows of six columns, 10,000 at a time', 10000, lambda: con.fetch(six))
    await best('rows of one int, 10,000 at a time', 10000, lambda: con.fetch('SELECT n FROM generate_series(1, 10000) AS n'))

    async def one():
        for n in range(1000):
            await con.fetchrow('SELECT $1::int AS a, $2::text AS b', n, 'x')

    async def many():
        await con.executemany('SELECT $1::int, $2::text', [(n, 'x') for n in range(1000)])
    await best('queries of one row, one after the other', 1000, one)
    await best('executemany, 1,000 at a time', 1000, many)


async def main():
    await make_database()
    con = await asyncpg.connect(**WHERE)
    if options.speed:
        await speed(con)
        return await con.close()
    await fresh(con)
    for part in (values, user_types, statements, copy, signals):
        print('==', part.__name__)
        await part(con)
    print('==', 'pool')
    await pool()
    await con.execute('DROP SCHEMA orochi_test CASCADE')
    await con.close()
    print(con.is_closed(), await attempt(con.fetch('SELECT 1')))


asyncio.run(main())
