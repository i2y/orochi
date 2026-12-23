"""pg8000 with the server of pgserver.py: its three interfaces (DB-API, native, legacy), what they send, and what they do when the server fails."""
import datetime
import decimal
import io
import os
import ssl
import threading
import uuid

import pg8000.dbapi
import pg8000.legacy
import pg8000.native

import pgserver as pg
from common import attempt, show, title
from pgserver import Broken, CopyIn, CopyOut, Done, Error, Rows, Server

KEY = os.environ.get('TEST_KEY')


def log(server):
    for entry in sorted(server.take_log(), key=lambda entry: entry[0]):
        print('      >', *map(show, entry))


TYPES = [
    ('b', pg.BOOL, ['t', 'f', None]), ('i2', pg.INT2, ['32767', '-1', None]), ('i4', pg.INT4, ['-2147483648', '7', None]), ('i8', pg.INT8, ['9223372036854775807', '0', None]), ('f4', pg.FLOAT4, ['1.5', 'NaN', None]),
    ('f8', pg.FLOAT8, ['0.1', '-Infinity', None]), ('n', pg.NUMERIC, ['1234567890.123456789000', 'NaN', None]), ('t', pg.TEXT, ['日本語 😀', '', None]), ('vc', pg.VARCHAR, ["it's", 'x', None]), ('c', pg.BPCHAR, ['ab  ', '', None]),
    ('by', pg.BYTEA, ['\\x' + bytes(range(256)).hex(), '\\x', None]), ('d', pg.DATE, ['2026-01-02', 'infinity', None]), ('ti', pg.TIME, ['03:04:05.000006', '24:00:00', None]), ('ts', pg.TIMESTAMP, ['2026-01-02 03:04:05', '0044-03-15 12:00:00 BC', None]),
    ('tz', pg.TIMESTAMPTZ, ['2026-01-02 03:04:05.5+09', 'infinity', None]), ('iv', pg.INTERVAL, ['1 day 02:03:04.5', '1 year 2 mons', None]), ('u', pg.UUID, [str(uuid.UUID(int=5)), str(uuid.UUID(int=6)), None]), ('j', pg.JSON, ['{"a": [1, null]}', '"x"', None]),
    ('jb', pg.JSONB, ['[]', 'null', None]), ('ia', 1007, ['{1,2,NULL}', '{}', None]), ('ta', 1009, ['{a,"b c",NULL}', '{{x},{y}}', None]), ('inet', 869, ['10.0.0.1', '::1/64', None]), ('r', 3904, ['[1,5)', 'empty', None]), ('mr', 4451, ['{[1,5),[7,9)}', '{}', None]),
    ('p', 600, ['(1.5,2)', '(0,0)', None]), ('v', 22, ['1 2 3', '', None]), ('x', 99999, ['anything', '', None]),
]


def many(session, m, values):
    return Rows([('n', pg.INT4), ('name', pg.TEXT)], [[str(i), f'row {i}'] for i in range(int(m[1]))])


def latin(session, m, values):
    session.server.encoding = 'latin-1'
    return Done('SET', [(b'S', b'client_encoding\0LATIN1\0')])


NOTICE = (b'N', Error('00000', 'something to know', 'NOTICE').data())
ANSWERS = [
    ('select types.*', Rows([(n, t) for n, t, _ in TYPES], [[v[i] for _, _, v in TYPES] for i in range(3)])),
    (r'select (\d+) rows', many),
    (r'select (\d+) characters', lambda s, m, v: Rows([('text', pg.TEXT)], [['x' * int(m[1])]])),
    ('select echo .*', lambda s, m, v: Rows([('n', pg.TEXT), ('v', pg.TEXT)], [[str(i), x if x is None or len(x) < 1000 else str(len(x))] for i, x in enumerate(v)])),
    ('notice', Done('NOTICE', [NOTICE, (b'A', b'\0\0\0\7channel\0payload\0'), (b'S', b'TimeZone\0Asia/Tokyo\0')])),
    ('latin', latin),
    ('copy .* from stdin', CopyIn()),
    ('copy .* to stdout', CopyOut([b'1\ta\n', '2\té\n'.encode()])),
    ('copy .* to binary', CopyOut([b'\0\1'], 1)),
    ('call .*', Rows([('out', pg.INT4)], [['5']], 'CALL')),
    ('fail (\\w+)', lambda s, m, v: Error(m[1], 'failure ' + m[1], H='a hint', W='somewhere')),
    ('fail later', Rows([('a', pg.INT4)], [['1'], Error('57014', 'canceling statement due to user request')])),
    ('die', Broken()), ('die inside', Broken(b'T\0\0\0\x20abc')), ('die later', Rows([('a', pg.INT4)], [['1'], Broken()])), ('die strange', Broken(b'?\0\0\0\4')), ('die zero', Broken(b'Z\0\0\0\0')),
    ('sleep', lambda s, m, v: s.server.release.wait(20) and Done('SELECT')),
    ('select gid.*', lambda s, m, v: Rows([('gid', pg.TEXT)], [[g] for g in s.server.prepared])), ("prepare transaction '(.*)';", lambda s, m, v: (s.server.prepared.append(m[1]), Done('PREPARE TRANSACTION'))[1]),
    ('(commit|rollback) prepared .*', Done('COMMIT PREPARED')),
]


def connect(server, module=pg8000.dbapi, **options):
    options = {'user': 'app', 'host': '127.0.0.1', 'port': server.port, 'password': server.password} | options
    return (module.Connection if module is pg8000.native else module.connect)(**options)


title('login')


def login(name, server, **options):
    def go():
        with connect(server, pg8000.native, **options) as c:
            return c.parameter_statuses, c._backend_key_data, c._transaction_status, c.channel_binding is None, c.run('select 2 rows')
    attempt(name, go)
    log(server)


for method in (None, 'password', 'md5', 'scram', 7, 9, 42):
    for password in ('secret', 'pässwörd'):
        with Server(password=password, method=method, answers=ANSWERS) as server:
            login(f'{method} {password}', server, database='shop', application_name='name')
            login(f'{method} {password} wrong', server, password='wrong')
            login(f'{method} {password} none', server, password=None, startup_params={'options': '-c x=1'})
with Server(unix='pg.sock', password='secret', method='scram', answers=ANSWERS) as server:
    login('Unix socket', server, unix_sock='pg.sock')
with Server(answers=ANSWERS) as server:
    login('TLS that the server does not have', server, ssl_context=True)
    login('TLS if there is', server)
    login('no TLS', server, ssl_context=False)
if KEY:
    strict = ssl.create_default_context(cafile=KEY)
    for method in (None, 'scram', 'md5'):
        with Server(password='secret', method=method, certificate=KEY, answers=ANSWERS) as server:
            login(f'TLS {method}', server)
            login(f'TLS {method} True', server, ssl_context=True)
            login(f'TLS {method} localhost', server, ssl_context=strict, host='localhost')
            login(f'TLS {method} address', server, ssl_context=strict)
            login(f'TLS {method} not wanted', server, ssl_context=False)

title('native')
with Server(answers=ANSWERS) as server, connect(server, pg8000.native) as c:
    for query, more in (('select types', {}), ('select types :a', {'a': 1})):
        for row in c.run(query, **more):
            print('   ', show(row))
        print('   ', c.columns, c.row_count)
    everything = [None, True, 5, 1.5, decimal.Decimal('1.50'), 'é', b'\x00\xff', datetime.date(2026, 1, 2), datetime.datetime(2026, 1, 2, 3, 4, 5, 6), datetime.timedelta(days=1), uuid.UUID(int=1), {'a': 1}, [1, None], ['a b', ''], pg8000.native.Range(1, 2)]
    names = [f'p{i}' for i in range(len(everything))]
    attempt('echo', c.run, 'select echo ' + ', '.join(':' + n for n in names), **dict(zip(names, everything)))
    attempt('types', c.run, 'select echo :a, :b', a=1, b='x', types={'a': pg8000.native.BIGINT})
    attempt('missing', c.run, 'select echo :a, :b', a=1)
    attempt('notice', c.run, 'notice')
    print('   ', c.notices, c.notifications, c.parameter_statuses)
    for query in ('fail 23505', 'fail later', '', 'select 1 as a; select 2 as b, 3 as c', 'selec 1', 'select * from nothing', 'select 1 rows'):
        attempt(repr(query), c.run, query)
        print('   ', c.columns, c.row_count)
    statement = c.prepare('select echo :a, :b, :a')
    for a, b in ((1, 'x'), (None, 'é')):
        attempt('prepared', statement.run, a=a, b=b)
        print('   ', statement.columns)
    attempt('missing', statement.run, a=1)
    attempt('close', statement.close)
    attempt('close', statement.close)
    c.register_in_adapter(pg.INT4, lambda s: f'<{s}>')
    c.register_out_adapter(int, lambda i: f'0{i}')
    attempt('adapters', lambda: (c.run('select 2 rows'), c.run('select echo :a', a=5)))
    for stream in (io.BytesIO(b'1\ta\n2\tb\n'), io.StringIO('1\té\n'), [b'1\ta\n', '2\té\n'], (f'{i}\n' for i in range(3)), io.BytesIO(b'x' * 100_000)):
        attempt('copy in', c.run, 'copy t from stdin', stream=stream)
        print('   ', c.row_count)
    log(server)
with Server(answers=ANSWERS) as server:
    for stream in (io.BytesIO(), io.StringIO(), None):
        with connect(server, pg8000.native) as c:
            attempt('copy out', c.run, 'copy t to stdout', stream=stream)
            print('   ', stream and stream.getvalue())
            if stream is not None:
                attempt('copy binary', c.run, 'copy t to binary', stream=stream)
    for stream in (None, 5, [5]):
        # The server waits for data that never come.
        with connect(server, pg8000.native) as c:
            attempt('copy in', c.run, 'copy t from stdin', stream=stream)
    with connect(server, pg8000.native) as c:
        attempt('latin', c.run, 'latin')
        attempt('after it', c.run, 'select echo :a', a='é')
        log(server)
        # The client does not wait for the messages that it has sent before this error, so they are not in the output.
        attempt('after it', c.run, 'select echo :a', a='日')
    attempt('closed', c.run, 'select 1 rows')
    attempt('closed', c.run, 'select echo :a', a=1)
    attempt('closed', c.close)

title('DB-API')
for module in (pg8000.dbapi, pg8000.legacy):
    with Server(path=os.path.abspath(module.__name__ + '.db'), answers=ANSWERS) as server:
        server.prepared = []
        c = connect(server, module)
        cursor = c.cursor()
        attempt('not executed', cursor.fetchall)
        attempt('not executed', cursor.fetchone)
        print(' ', cursor.description, cursor.rowcount, cursor.arraysize)
        cursor.execute('CREATE TABLE t (id SERIAL PRIMARY KEY, name VARCHAR(50) UNIQUE, price NUMERIC(10, 2), at TIMESTAMP, day DATE, raw BYTEA, ok BOOLEAN, note TEXT NOT NULL DEFAULT \'\')')
        c.commit()
        rows = [('first', decimal.Decimal('1.5'), datetime.datetime(2026, 1, 2, 3, 4, 5), datetime.date(2026, 1, 2), bytes(range(256)), True, "it's \\ \"x\" \n %s"), ('日本語😀', None, None, None, None, None, ''), ('third', -7, datetime.datetime(1999, 12, 31, 23, 59, 59, 5), None, b'', False, '%')]
        insert = 'INSERT INTO t (name, price, at, day, raw, ok, note) VALUES (%s, %s::NUMERIC, %s::TIMESTAMP, %s::DATE, %s::BYTEA, %s::BOOLEAN, %s)'
        cursor.execute(insert + ' RETURNING t.id, t.at', rows[0])
        print(' ', cursor.fetchall(), cursor.description, cursor.rowcount)
        cursor.executemany(insert, rows[1:])
        print(' ', cursor.rowcount, cursor.description)
        attempt('twice', cursor.execute, insert, rows[0])
        attempt('failed transaction', cursor.execute, 'SELECT 1')
        c.rollback()
        cursor.executemany(insert, rows)
        c.commit()
        attempt('null', cursor.execute, 'INSERT INTO t (note) VALUES (%s)', (None,))
        attempt('commit of a failed one', c.commit)
        attempt('and rollback', c.rollback)
        cursor.execute('SELECT * FROM t ORDER BY id')
        print(' ', cursor.description)
        for row in cursor:
            print('   ', row)
        cursor.execute('SELECT id, name FROM t WHERE id > %s ORDER BY id', (0,))
        print(' ', cursor.fetchone(), cursor.fetchmany(1), cursor.fetchmany(5), cursor.fetchmany(), cursor.fetchone())
        for style, query, args in (('qmark', 'SELECT ?::INTEGER AS a, ?::TEXT AS b', (1, 'x')), ('numeric', 'SELECT :2::TEXT AS a, :1::INTEGER AS b', (1, 'x')), ('named', 'SELECT :a::TEXT AS a, :b::TEXT AS b, :a::TEXT AS c', {'a': 'x', 'b': 'y'}), ('pyformat', 'SELECT %(a)s::TEXT AS a', {'a': 'x'})):
            before, module.paramstyle = module.paramstyle, style
            attempt(style, cursor.execute, query, args)
            attempt('rows', cursor.fetchall)
            module.paramstyle = before
        attempt('number of parameters', cursor.execute, 'SELECT %s, %s', (1,))
        c.rollback()
        cursor.setinputsizes(pg.INT4, None, str)
        attempt('sizes', cursor.execute, 'select echo %s, %s, %s', (1, 2, 'x'))
        attempt('call', getattr(cursor, 'callproc', lambda *a: None), 'work', (1, 'x'))
        attempt('rows', cursor.fetchall)
        c.autocommit = True
        c.rollback()
        cursor.execute('DELETE FROM t WHERE id = 3')
        print(' ', cursor.rowcount, c._in_transaction)
        attempt('nothing', cursor.fetchall)
        c.autocommit = False
        for name in ('Error', 'Warning', 'IntegrityError'):
            attempt(name, getattr, c, name)
        attempt('connection', lambda: cursor.connection is c)
        xid = c.xid(0, 'name', '')
        for step in (lambda: c.tpc_begin(xid), lambda: cursor.execute('UPDATE t SET note = %s', ('new',)), c.tpc_prepare, c.tpc_recover, c.tpc_commit, c.tpc_commit, lambda: c.tpc_rollback(xid)):
            attempt('two phases', step)
        c.rollback()
        cursor.close()
        attempt('closed', cursor.execute, 'SELECT 1')
        c.close()
        attempt('closed', c.commit)
        attempt('closed', c.cursor().execute, 'SELECT 1')
        attempt('closed', c.close)
        log(server)

title('large messages')
with Server(answers=ANSWERS) as server, connect(server) as c:
    cursor = c.cursor()
    for n in (8191, 8192, 65536, 20_000_000):
        cursor.execute(f'select {n} characters')
        print(' ', n, len(cursor.fetchone()[0]))
        cursor.execute('select echo %s', ('é' * n,))
        print(' ', cursor.fetchall())
    cursor.execute('select 20000 rows')
    rows = cursor.fetchall()
    print(' ', len(rows), rows[-1], sum(r[0] for r in rows))

title('failures')
with Server(answers=ANSWERS) as server:
    for query in ('fail 23505', 'fail 40001', 'fail later', 'die', 'die inside', 'die later', 'die strange', 'die zero'):
        for args in ((), (1,)):
            c = connect(server)
            cursor = c.cursor()
            def go():
                try:
                    return cursor.execute(query, args)
                except pg8000.dbapi.InterfaceError as e:
                    return repr(e)  # without its cause: the end of the connection or a reset, as it happens
            attempt(f'{query} {args}', go)
            if 'fail' in query:
                attempt('again', cursor.execute, 'select 1 rows')
                attempt('rollback', c.rollback)
                attempt('again', cursor.execute, 'select 1 rows')
            try:
                c.close()
            except pg8000.dbapi.InterfaceError:
                pass  # if the socket takes the last message depends on when the server has closed it
    server.release = threading.Event()
    c = connect(server, timeout=0.2)
    attempt('too slow', c.cursor().execute, 'sleep')
    server.release.set()
    port = server.port
attempt('no server', pg8000.dbapi.connect, 'u', host='127.0.0.1', port=port)

title('threads')
with Server(path=os.path.abspath('threads.db'), answers=ANSWERS) as server:
    with connect(server, pg8000.native) as c:
        c.run('CREATE TABLE work (id SERIAL PRIMARY KEY, who INTEGER, n INTEGER)')
    failures = []

    def work(who):
        try:
            with connect(server, pg8000.native) as c:
                for n in range(20):
                    c.run('INSERT INTO work (who, n) VALUES (:who::INTEGER, :n::INTEGER)', who=who, n=n)
                    assert len(c.run('select 50 rows')) == 50
        except Exception as e:
            failures.append(repr(e))
    threads = [threading.Thread(target=work, args=(i,)) for i in range(8)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    with connect(server, pg8000.native) as c:
        print(' ', c.run('SELECT who, count(*), sum(n) FROM work GROUP BY who ORDER BY who'), failures)
