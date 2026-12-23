"""pg8000 with a real PostgreSQL server: its two interfaces, types, COPY, notifications, locks, limits, lost connections and threads. Errors are printed by number."""
import datetime
import decimal
import hashlib
import io
import ipaddress
import sys
import threading
import time
import uuid

import pg8000.dbapi
import pg8000.native
from pg8000.native import identifier, literal

from common import database, number, real, show, title, tried

UTC = datetime.timezone.utc
VALUES = [
    ('smallint', [-32768, 0]), ('integer', [2147483647, -1]), ('bigint', [-9223372036854775808, 5]), ('numeric(30, 10)', [decimal.Decimal('12345678901234567890.123456789'), decimal.Decimal('-0.5')]), ('numeric', [decimal.Decimal('NaN'), decimal.Decimal('1E+5')]), ('real', [1.5, float('inf')]),
    ('double precision', [0.1, -1.7976931348623157e308]), ('boolean', [True, False]), ('text', ["it's \\ \"é\" 日本語 😀\n%s :x", '']), ('varchar(5)', ['ab', 'é']), ('char(5)', ['ab', '']), ('bytea', [bytes(range(256)), b'']), ('date', [datetime.date(2026, 1, 2), datetime.date(1, 1, 1)]),
    ('time', [datetime.time(1, 2, 3, 4), datetime.time(0, 0)]), ('timestamp', [datetime.datetime(2026, 1, 2, 3, 4, 5, 6), datetime.datetime(1900, 1, 1)]), ('timestamptz', [datetime.datetime(2026, 1, 2, 3, 4, 5, tzinfo=UTC), datetime.datetime(2026, 7, 1, 12, tzinfo=datetime.timezone(datetime.timedelta(hours=9)))]),
    ('interval', [datetime.timedelta(days=400, seconds=5, microseconds=7), datetime.timedelta(0)]), ('uuid', [uuid.UUID(int=5), uuid.UUID(int=2**128 - 1)]), ('json', [{'a': [1, 2.5, None, 'é']}, {}]), ('jsonb', [{'b': 1, 'a': {'c': []}}, {'x': 'y'}]), ('inet', [ipaddress.ip_address('10.0.0.1'), ipaddress.ip_address('::1')]),
    ('cidr', [ipaddress.ip_network('10.0.0.0/8'), ipaddress.ip_network('::/0')]), ('integer[]', [[1, None, 3], []]), ('text[]', [['a', None, 'b"c', 'd,e', '{}', 'NULL', ''], ['é']]), ('integer[][]', [[[1, 2], [3, 4]], [[5]]]), ('numeric[]', [[decimal.Decimal('1.5')], []]), ('boolean[]', [[True, None], [False]]),
    ('int4range', [pg8000.native.Range(1, 5), pg8000.native.Range(is_empty=True)]), ('mood', ['sad', 'happy']), ('point', ['(1,2)', '(0.5,-1)']),
]


def native(place, **options):
    return pg8000.native.Connection(place.user, **{'host': place.host, 'port': place.port, 'password': place.password, 'database': place.database or 'postgres', 'timeout': 60} | options)


def dbapi(place, **options):
    return pg8000.dbapi.connect(place.user, **{'host': place.host, 'port': place.port, 'password': place.password, 'database': place.database or 'postgres', 'timeout': 60} | options)


def once(place):
    def run(statement):
        with native(place) as c:
            c.run(statement)
    return run


def main(place):
    title('login')
    tried('wrong password', native, place, password='wrong')
    tried('no password', native, place, password=None)
    tried('no such database', native, place, database='nothing_here')
    with native(place, application_name='compare', startup_params={'work_mem': '1MB'}) as c:
        print(' ', c.run('SHOW application_name'), c.run('SHOW work_mem'), c.parameter_statuses['client_encoding'], c.run('SELECT current_database()') == [[place.database]])

    title('types')
    with native(place) as c:
        c.run("CREATE TYPE mood AS ENUM ('sad', 'happy')")
        c.run(f"CREATE TABLE types (id integer PRIMARY KEY, {', '.join(f'c{i} {t}' for i, (t, _) in enumerate(VALUES))})")
        for i, (kind, values) in enumerate(VALUES):
            for value in values:
                def go():
                    c.run(f'INSERT INTO types (id, c{i}) VALUES (1, CAST(:v AS {kind})) ON CONFLICT (id) DO UPDATE SET c{i} = excluded.c{i}', v=value)
                    got = c.run(f'SELECT c{i} FROM types WHERE id = 1')[0][0]
                    return type(got).__name__, got == value, got if not isinstance(got, bytes) else len(got)
                tried(f'{kind} {show(value)[:60]}', go)
                tried('  as text', lambda: c.run(f'SELECT CAST(c{i} AS text) FROM types WHERE id = 1')[0][0][:80])
        c.run('INSERT INTO types (id) VALUES (2)')
        print(' ', c.run('SELECT * FROM types WHERE id = 2'), [(k['name'], k['type_oid'] if k['type_oid'] < 10000 else 'own') for k in c.columns], c.row_count)
        for query in ("SELECT CAST('infinity' AS timestamp)", "SELECT CAST('4713-01-01 BC' AS date)", "SELECT CAST('24:00' AS time)", "SELECT CAST('1 year -2 mons' AS interval)", "SELECT CAST('1.5' AS money)", "SELECT CAST('01:02:03+09' AS timetz)", 'SELECT ROW(1, NULL, \'a"b\')', "SELECT CAST('101' AS bit(3))",
                      "SELECT CAST('<a/>' AS xml)", "SELECT to_tsvector('english', 'cats run')", 'SELECT 1 / 3.0, 7 / 2, 2 ^ 10', "SELECT CAST('[1,5)' AS numrange), CAST('{[1,2],[5,6]}' AS int4multirange)", "SELECT CAST('08:00:2b:01:02:03' AS macaddr)"):
            tried(query[7:], c.run, query)
        for name, value in (('int', 2**40), ('str', 'x'), ('list', [1.5, 2]), ('none', None), ('dict', {'a': 1})):
            tried(f'untyped {name}', lambda: c.run('SELECT :v', v=value))
        print(' ', c.run('SELECT * FROM ' + identifier('types') + ' WHERE c8 = ' + literal("it's") + ' OR id = 2')[0][0])

    title('statements')
    with native(place) as c:
        c.run('CREATE TABLE t (id serial PRIMARY KEY, name varchar(10) UNIQUE, n integer CHECK (n < 1000), other integer REFERENCES t (id))')
        for i in range(30):
            c.run('INSERT INTO t (name, n) VALUES (:a, :n)', a=f'n{i}', n=i)
        for name, query in (('unique', "INSERT INTO t (name) VALUES ('n1')"), ('too long', "INSERT INTO t (name) VALUES ('12345678901')"), ('check', 'INSERT INTO t (n) VALUES (5000)'), ('foreign', 'INSERT INTO t (other) VALUES (99999)'), ('syntax', 'SELEC 1'), ('no table', 'SELECT * FROM nothing'), ('no column', 'SELECT nothing FROM t'),
                            ('type', "INSERT INTO t (n) VALUES ('x')"), ('empty', ''), ('no function', 'SELECT nothing()'), ('several rows', 'SELECT (SELECT 1 UNION SELECT 2)'), ('range', 'SELECT 9223372036854775807 + 1'), ('zero', 'SELECT 1 / 0'), ('raised', "DO $$ BEGIN RAISE EXCEPTION 'own' USING ERRCODE = 'AB123'; END $$")):
            tried(name, c.run, query)
        print(' ', c.run("INSERT INTO t (name, n) VALUES ('new', 5) RETURNING name, n"), c.row_count, c.run('UPDATE t SET n = n + 1 WHERE n < 5'), c.row_count, c.run('DELETE FROM t WHERE n > 25 RETURNING n'))
        c.run("DO $$ BEGIN RAISE NOTICE 'noticed'; END $$")
        print(' ', [n[b'M'] for n in c.notices])
        c.run('LISTEN ears')
        c.run("NOTIFY ears, 'é'")
        with native(place) as other:
            other.run("SELECT pg_notify('ears', 'other')")
        c.run('SELECT 1')
        time.sleep(0.2)
        c.run('SELECT 1')
        print(' ', [(channel, text) for _, channel, text in c.notifications])
        p = c.prepare('SELECT name FROM t WHERE n = :n ORDER BY id')
        print(' ', p.run(n=1), p.run(n=7), p.run(n=None), [k['name'] for k in p.columns])
        p.close()
        print(' ', c.run('SELECT unnest(CAST(:a AS integer[])) UNION ALL SELECT 9', a=[3, 1]), c.run('SELECT 1; SELECT 2'))

    title('COPY')
    with native(place) as c:
        c.run('CREATE TABLE copied (a integer, b text)')
        c.run('COPY copied FROM STDIN WITH (FORMAT csv)', stream=io.StringIO('1,"é, ""x"""\n2,\n'))
        c.run('COPY copied FROM STDIN', stream=['3\tthree\n', '4\t\\N\n'])
        c.run('COPY copied FROM STDIN', stream=io.BytesIO(b''.join(b'%d\tr\n' % i for i in range(10, 20000))))
        out = io.BytesIO()
        c.run('COPY (SELECT * FROM copied WHERE a < 10 ORDER BY a) TO STDOUT WITH (FORMAT csv)', stream=out)
        print(' ', c.run('SELECT count(*), sum(a) FROM copied'), out.getvalue())
        out = io.BytesIO()
        c.run('COPY copied TO STDOUT WITH (FORMAT binary)', stream=out)
        print(' ', len(out.getvalue()), out.getvalue()[:11])
        tried('wrong', c.run, 'COPY copied FROM STDIN', stream=io.StringIO('x\ty\n'))
        print(' ', c.run('SELECT 1'))

    title('dbapi')
    with dbapi(place) as c:
        cursor = c.cursor()
        cursor.execute('SELECT id, name, n FROM t ORDER BY id')
        print(' ', [d[0] for d in cursor.description], cursor.rowcount, cursor.fetchone(), cursor.fetchmany(2), len(cursor.fetchall()), cursor.fetchone())
        cursor.executemany('INSERT INTO t (name, n) VALUES (%s, %s)', [('m1', 1), ('m2', None)])
        print(' ', cursor.rowcount)
        tried('unique', cursor.execute, "INSERT INTO t (name) VALUES ('m1')")
        tried('after an error', cursor.execute, 'SELECT 1')
        c.rollback()
        cursor.execute("SELECT count(*) FROM t WHERE name LIKE 'm%%'")
        print(' ', cursor.fetchall())
        for style, query, args in (('qmark', 'SELECT ?, ?', (1, 'x')), ('numeric', 'SELECT :2, :1', (1, 'x')), ('named', 'SELECT :a, :b, :a', {'a': 1, 'b': 'x'}), ('format', "SELECT %s, '%%'", (1,)), ('pyformat', 'SELECT %(a)s', {'a': None})):
            cursor.paramstyle = style
            tried(style, lambda: (cursor.execute(query, args), cursor.fetchall())[1])
            c.rollback()

    title('transactions')
    with dbapi(place) as a, dbapi(place) as b:
        x, y = a.cursor(), b.cursor()
        x.execute("INSERT INTO t (name, n) VALUES ('tx', 1)")
        y.execute("SELECT count(*) FROM t WHERE name = 'tx'")
        print('  before', y.fetchone())
        a.commit()
        y.execute("SELECT count(*) FROM t WHERE name = 'tx'")
        print('  after', y.fetchone())
        b.rollback()
        x.execute("UPDATE t SET n = 2 WHERE name = 'tx'")
        y.execute("SET LOCAL lock_timeout = '200ms'")
        tried('locked', y.execute, "UPDATE t SET n = 3 WHERE name = 'tx'")
        b.rollback()
        tried('at once', y.execute, "SELECT n FROM t WHERE name = 'tx' FOR UPDATE NOWAIT")
        a.rollback()
        b.rollback()
        for cursor in (x, y):
            cursor.execute('SET TRANSACTION ISOLATION LEVEL SERIALIZABLE')
            cursor.execute('SELECT sum(n) FROM t')
        x.execute("INSERT INTO t (n) VALUES (1)")
        y.execute("INSERT INTO t (n) VALUES (2)")
        a.commit()
        tried('serializable', b.commit)
        b.rollback()

        def two_phase():
            xid = a.xid(5, place.database, 'branch')
            a.tpc_begin(xid)
            x.execute("INSERT INTO t (name) VALUES ('two')")
            a.tpc_prepare()
            a.tpc_commit()
        tried('two-phase', two_phase)

    title('sizes')
    with native(place) as c:
        for n in (0, 1000, 65536, 1 << 24):
            text, digest = c.run("SELECT repeat('x', :n), encode(sha256(CAST(repeat('x', :n) AS bytea)), 'hex')", n=n)[0]
            print(' ', n, len(text), hashlib.sha256(text.encode()).hexdigest() == digest, c.run("SELECT encode(sha256(:b), 'hex')", b=b'\xff' * n)[0][0] == hashlib.sha256(b'\xff' * n).hexdigest())
        rows = c.run('SELECT a, a * 2 FROM generate_series(1, 30000) a')
        print(' ', len(rows), sum(r[1] for r in rows))

    title('ends')
    with native(place) as c:
        c.run("SET statement_timeout = '100ms'")
        tried('time', c.run, 'SELECT pg_sleep(3)')
        print(' ', c.run('SELECT 1'))
    c = native(place, timeout=1)
    tried('client time', c.run, 'SELECT pg_sleep(4)')
    c = native(place)
    pid = c.run('SELECT pg_backend_pid()')[0][0]
    with native(place) as other:
        print(' ', other.run('SELECT pg_terminate_backend(:p)', p=pid))
    time.sleep(0.3)
    try:
        c.run('SELECT 1')
        print('  alive')
    except (pg8000.native.Error, OSError) as e:
        print('  ended', type(e).__name__ in ('DatabaseError', 'InterfaceError'))
    tried('closed twice', lambda: (c.close(), c.close()))

    title('threads')
    with native(place) as c:
        c.run('CREATE TABLE work (who integer, n integer)')
    failures = []

    def work(who):
        try:
            with dbapi(place) as c:
                cursor = c.cursor()
                for n in range(25):
                    cursor.execute('INSERT INTO work VALUES (%s, %s)', (who, n))
                    c.commit()
                    cursor.execute('SELECT n FROM work WHERE who = %s ORDER BY n', (who,))
                    assert [r[0] for r in cursor.fetchall()] == list(range(n + 1))
        except Exception as e:
            failures.append(number(e))
    threads = [threading.Thread(target=work, args=(i,)) for i in range(8)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    with native(place) as c:
        print(' ', c.run('SELECT who, count(*), sum(n) FROM work GROUP BY who ORDER BY who'), failures)


server = real('postgresql')
if server is None:
    sys.exit('this program needs compare.py --postgresql')
with database(server, once(server), ' WITH (FORCE)') as place:
    main(place)
