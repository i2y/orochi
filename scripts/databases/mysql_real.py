"""PyMySQL and aiomysql with a real MySQL server: types, results, transactions, locks, limits, lost connections and threads. Errors are printed by number."""
import asyncio
import datetime
import decimal
import hashlib
import ssl
import sys
import threading

import aiomysql
import pymysql
from pymysql.constants import CLIENT, FIELD_TYPE
from pymysql.cursors import Cursor, DictCursor, SSCursor, SSDictCursor

from common import database, number, real, show, title, tried

COLUMNS = [
    ('tiny', 'TINYINT', [1, -128, None]), ('small', 'SMALLINT UNSIGNED', [65535, 0, None]), ('medium', 'MEDIUMINT', [8388607, -1, None]), ('whole', 'INT', [-2147483648, 7, None]), ('big', 'BIGINT UNSIGNED', [18446744073709551615, 1, None]),
    ('single', 'FLOAT', [1.5, -0.25, None]), ('twice', 'DOUBLE', [0.1, -1.7976931348623157e308, None]), ('number', 'DECIMAL(30, 12)', [decimal.Decimal('1234567890.123456789'), decimal.Decimal('-0.5'), None]), ('day', 'DATE', [datetime.date(2026, 1, 2), datetime.date(1000, 1, 1), None]),
    ('moment', 'DATETIME(6)', [datetime.datetime(2026, 1, 2, 3, 4, 5, 6), datetime.datetime(9999, 12, 31), None]), ('stamp', 'TIMESTAMP NULL', [datetime.datetime(2026, 1, 2, 3, 4, 5), datetime.datetime(1970, 1, 2), None]),
    ('length', 'TIME(3)', [datetime.timedelta(hours=838, minutes=59), -datetime.timedelta(milliseconds=500), None]), ('y', 'YEAR', [2026, 1901, None]), ('bits', 'BIT(10)', [b'\x03\xff', b'\0\1', None]), ('word', 'VARCHAR(50)', ["it's \\ \"é\" 日本語 😀\n\0%s", '', None]),
    ('fixed', 'CHAR(5)', ['ab', '', None]), ('choice', "ENUM('red', 'blue')", ['red', 'blue', None]), ('several', "SET('a', 'b')", ['a,b', '', None]), ('doc', 'JSON', ['{"a": [1, 2.5, null, "é"]}', '[]', None]), ('raw', 'BLOB', [bytes(range(256)), b'', None]),
    ('fix', 'BINARY(4)', [b'\0\xff', b'abcd', None]), ('longer', 'LONGTEXT', ['x' * 70000, 'é', None]),
]


def connect(place, **options):
    # A password that the server has not seen since its start needs TLS (or RSA, which needs another package).
    return pymysql.connect(**{'host': place.host, 'port': place.port, 'user': place.user, 'password': place.password, 'database': place.database or None, 'ssl': {'verify_mode': 'none'}, 'connect_timeout': 20} | options)


def once(place):
    def run(statement):
        with connect(place, database=None) as c, c.cursor() as cursor:
            cursor.execute(statement)
    return run


def short(row):
    return [f'{len(v)} long' if isinstance(v, (str, bytes)) and len(v) > 1000 else show(v) for v in (row.values() if isinstance(row, dict) else row)]


def synchronous(place):
    title('login')
    with connect(place) as c:
        print(' ', c._secure, c.open, c.get_proto_info(), c.server_charset, c.get_autocommit(), c.thread_id() > 0)
    tried('without TLS, known to the server now', lambda: connect(place, ssl=None, ssl_disabled=True).close())
    tried('wrong password', connect, place, password='wrong')
    tried('no such user', connect, place, user='nobody_here')
    tried('no such database', connect, place, database='nothing_here')
    for charset in ('utf8mb4', 'latin1', 'cp932'):
        with connect(place, charset=charset) as c, c.cursor() as cursor:
            cursor.execute('SELECT %s AS a, @@character_set_client', ('é' if charset != 'cp932' else '日本',))
            print(' ', cursor.fetchone())

    title('types')
    with connect(place) as c:
        with c.cursor() as cursor:
            cursor.execute(f"CREATE TABLE types (id INT PRIMARY KEY AUTO_INCREMENT, {', '.join(f'`{n}` {t}' for n, t, _ in COLUMNS)}) DEFAULT CHARSET=utf8mb4")
            rows = [[values[i] for _, _, values in COLUMNS] for i in range(3)]
            insert = f"INSERT INTO types ({', '.join(f'`{n}`' for n, _, _ in COLUMNS)}) VALUES ({', '.join(['%s'] * len(COLUMNS))})"
            print(' ', cursor.execute(insert, rows[0]), cursor.lastrowid, cursor.executemany(insert, rows[1:]), cursor.lastrowid)
            c.commit()
        for kind in (Cursor, DictCursor, SSCursor, SSDictCursor):
            with c.cursor(kind) as cursor:
                cursor.execute('SELECT * FROM types ORDER BY id')
                print(' ', kind.__name__, [d[:2] + d[6:] for d in cursor.description])
                for row in cursor:
                    print('   ', *short(row))
        with c.cursor() as cursor:
            cursor.execute('SELECT * FROM types ORDER BY id')
            got = [list(row[1:]) for row in cursor.fetchall()]
            print('  as sent:', [n for i, (n, _, _) in enumerate(COLUMNS) if any(a[i] != b[i] for a, b in zip(got, rows))], 'differ')
            for query in ("SELECT CAST('2026-02-30' AS CHAR), DATE('2026-01-02') + INTERVAL 1 DAY, TIMEDIFF('10:00:00', '12:30:00.5')", 'SELECT 1/3, 7 DIV 2, 1e0/3, TRUE, NULL', "SELECT ST_GeomFromText('POINT(1 2)')", "SELECT JSON_EXTRACT(doc, '$.a[1]') FROM types WHERE id = 1"):
                tried('query', lambda: (cursor.execute(query), cursor.fetchall()))
    with connect(place, conv={}) as c, c.cursor() as cursor:
        cursor.execute('SELECT * FROM types ORDER BY id LIMIT 1')
        print('  without converters', *short(cursor.fetchone()))
    with connect(place, conv=pymysql.converters.conversions | {FIELD_TYPE.BIT: lambda b: int.from_bytes(b, 'big')}) as c, c.cursor() as cursor:
        cursor.execute('SELECT bits FROM types ORDER BY id')
        print('  own converter', cursor.fetchall())

    title('statements')
    with connect(place, client_flag=CLIENT.MULTI_STATEMENTS) as c, c.cursor() as cursor:
        cursor.execute('CREATE TABLE t (id INT PRIMARY KEY AUTO_INCREMENT, name VARCHAR(10) UNIQUE, n INT CHECK (n < 1000), other INT, FOREIGN KEY (other) REFERENCES t (id))')
        print(' ', cursor.executemany('INSERT INTO t (name, n) VALUES (%s, %s)', [(f'n{i}', i) for i in range(500)]), cursor.rowcount, cursor.lastrowid)
        for name, query in (('unique', "INSERT INTO t (name) VALUES ('n1')"), ('too long', "INSERT INTO t (name) VALUES ('12345678901')"), ('check', "INSERT INTO t (n) VALUES (5000)"), ('foreign', 'INSERT INTO t (other) VALUES (99999)'), ('syntax', 'SELEC 1'), ('no table', 'SELECT * FROM nothing'), ('no column', 'SELECT nothing FROM t'),
                            ('type', "INSERT INTO t (n) VALUES ('x')"), ('empty', ''), ('no function', 'SELECT nothing()'), ('deep', 'SELECT (SELECT 1 UNION SELECT 2)'), ('range', 'SELECT 9223372036854775807 + 1')):
            tried(name, cursor.execute, query)
        print(' ', cursor.execute('UPDATE t SET n = n + 1 WHERE n < 10'), cursor.execute('UPDATE t SET n = n WHERE n < 10'), cursor.execute('DELETE FROM t WHERE n > 490'), cursor.execute("INSERT INTO t (name, n) VALUES ('n1', 5) ON DUPLICATE KEY UPDATE n = 77"))
        cursor.execute("SELECT 1; SELECT 2 AS b, 'x' UNION SELECT 3, 'y'; SET @a = 5; SELECT @a")
        while True:
            print('   ', cursor.fetchall(), cursor.rowcount)
            if not cursor.nextset():
                break
        cursor.execute('CREATE PROCEDURE several(IN a INT, OUT b INT) BEGIN SELECT a; SELECT name FROM t WHERE id <= a ORDER BY id; SET b = a * 2; END')
        print(' ', cursor.callproc('several', (2, 0)))
        while True:
            print('   ', cursor.fetchall())
            if not cursor.nextset():
                break
        cursor.execute('SELECT @_several_0, @_several_1')
        print(' ', cursor.fetchall())
        cursor.execute("CREATE PROCEDURE failing() SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'raised'")
        tried('raised', cursor.callproc, 'failing')
        cursor.execute("SET sql_mode = ''")
        cursor.execute("INSERT INTO t (name) VALUES ('12345678901')")
        print(' ', cursor.warning_count, [w[1] for w in c.show_warnings()])
        cursor.execute("SET sql_mode = 'NO_BACKSLASH_ESCAPES'")
        cursor.execute('SELECT %s, %s', ("it's \\n", b"\\'x"))
        print(' ', cursor.fetchall())
        c.rollback()

    title('transactions')
    with connect(place) as a, connect(place) as b:
        x, y = a.cursor(), b.cursor()
        x.execute("INSERT INTO t (name, n) VALUES ('tx', 1)")
        y.execute("SELECT count(*) FROM t WHERE name = 'tx'")
        print('  before', y.fetchone())
        a.commit()
        y.execute("SELECT count(*) FROM t WHERE name = 'tx'")
        print('  the same snapshot', y.fetchone())
        b.commit()
        y.execute("SELECT count(*) FROM t WHERE name = 'tx'")
        print('  after', y.fetchone())
        x.execute("UPDATE t SET n = 2 WHERE name = 'tx'")
        y.execute('SET innodb_lock_wait_timeout = 1')
        tried('locked', y.execute, "UPDATE t SET n = 3 WHERE name = 'tx'")
        tried('at once', y.execute, "SELECT n FROM t WHERE name = 'tx' FOR UPDATE NOWAIT")
        a.rollback()
        b.rollback()
        x.execute('SAVEPOINT s')
        x.execute('ROLLBACK TO s')
        tried('no savepoint', x.execute, 'ROLLBACK TO other')
        a.rollback()

    title('sizes')
    with connect(place) as c:
        for kind in (Cursor, SSCursor):
            with c.cursor(kind) as cursor:
                for n in (250, 251, 65535, 65536, (1 << 24) - 10, (1 << 24) + 5):
                    cursor.execute('SELECT REPEAT(%s, %s) AS a, SHA2(REPEAT(%s, %s), 256)', ('x', n, 'x', n))
                    text, digest = cursor.fetchone()
                    print(' ', n, len(text), hashlib.sha256(text.encode()).hexdigest() == digest, cursor.fetchone())
                    if n > 1 << 20:
                        cursor.execute('SELECT SHA2(%s, 256)', ('y' * n,))
                        print('   ', cursor.fetchone()[0] == hashlib.sha256(b'y' * n).hexdigest())
        with c.cursor(SSCursor) as cursor:
            cursor.execute('WITH RECURSIVE r AS (SELECT 1 AS n UNION ALL SELECT n + 1 FROM r WHERE n < 1000) SELECT a.n, b.n FROM r a, r b WHERE b.n <= 30')
            print(' ', sum(a * b for a, b in cursor))

    title('ends')
    with connect(place) as c, c.cursor() as cursor:
        tried('time', cursor.execute, 'SELECT /*+ MAX_EXECUTION_TIME(100) */ count(*) FROM information_schema.columns a, information_schema.columns b, information_schema.columns c')
    c = connect(place, read_timeout=1)
    tried('client time', c.cursor().execute, 'SELECT SLEEP(4)')
    print(' ', c.open)
    c = connect(place)
    with connect(place) as other:
        other.kill(c.thread_id())
    try:
        c.cursor().execute('SELECT 1')
        print('  alive')
    except pymysql.OperationalError as e:
        print('  killed', e.args[0] in (1927, 2006, 2013, 4031), c.open)
    c.ping()
    with c.cursor() as cursor:
        print('  again', cursor.execute('SELECT 1'), cursor.fetchall())
    c.close()

    title('threads')
    with connect(place, autocommit=True) as c, c.cursor() as cursor:
        cursor.execute('CREATE TABLE work (id INT PRIMARY KEY AUTO_INCREMENT, who INT, n INT)')
    failures = []

    def work(who):
        try:
            with connect(place) as c, c.cursor() as cursor:
                for n in range(25):
                    cursor.execute('INSERT INTO work (who, n) VALUES (%s, %s)', (who, n))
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
    with connect(place) as c, c.cursor() as cursor:
        cursor.execute('SELECT who, count(*), CAST(sum(n) AS SIGNED) FROM work GROUP BY who ORDER BY who')
        print(' ', cursor.fetchall(), failures)


async def asynchronous(place):
    title('aiomysql')
    context = ssl.create_default_context()
    context.check_hostname, context.verify_mode = False, ssl.CERT_NONE
    options = {'ssl': context, 'host': place.host, 'port': place.port, 'user': place.user, 'password': place.password, 'db': place.database}

    async def tried(name, wait):
        try:
            print(f'  {name}: {show(await wait)}')
        except Exception as e:
            print(f'  {name}: ! {number(e)}')

    async with aiomysql.create_pool(minsize=1, maxsize=4, **options) as pool:
        async with pool.acquire() as c:
            for kind in (aiomysql.Cursor, aiomysql.DictCursor, aiomysql.SSCursor, aiomysql.SSDictCursor):
                async with c.cursor(kind) as cursor:
                    await cursor.execute('SELECT * FROM types ORDER BY id')
                    print(' ', kind.__name__)
                    async for row in cursor:
                        print('   ', *short(row))
            async with c.cursor() as cursor:
                await tried('syntax', cursor.execute('SELEC 1'))
                await tried('unique', cursor.execute("INSERT INTO t (name) VALUES ('n2')"))
                await tried('many', cursor.executemany('INSERT INTO t (name, n) VALUES (%s, %s)', [(f'a{i}', i) for i in range(20)]))
                await c.rollback()
                await tried('procedure', cursor.callproc('several', (1, 0)))
                print(' ', await cursor.fetchall(), await cursor.nextset(), await cursor.fetchall())

        async def work(who):
            total = 0
            for n in range(20):
                async with pool.acquire() as c, c.cursor() as cursor:
                    await cursor.execute('INSERT INTO work (who, n) VALUES (%s, %s)', (100 + who, n))
                    await c.commit()
                    await cursor.execute('SELECT count(*) FROM work WHERE who = %s', (100 + who,))
                    total += (await cursor.fetchone())[0]
            return total
        print(' ', await asyncio.gather(*map(work, range(10))), pool.size <= 4)
        try:
            async with asyncio.timeout(0.3), pool.acquire() as c, c.cursor() as cursor:
                await cursor.execute('SELECT SLEEP(3)')
        except TimeoutError:
            print('  timeout')
        async with pool.acquire() as c, c.cursor() as cursor:
            await cursor.execute('SELECT 1')
            print('  after it', await cursor.fetchall())
    await tried('wrong password', aiomysql.connect(**options | {'password': 'wrong'}))


server = real('mysql')
if server is None:
    sys.exit('this program needs compare.py --mysql')
with database(server, once(server)) as place:
    synchronous(place)
    asyncio.run(asynchronous(place))
