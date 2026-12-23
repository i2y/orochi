"""PyMySQL with the server of mysqlserver.py: what the client sends, what it makes of the answers, and what it does when the server fails."""
import datetime
import decimal
import hashlib
import os
import ssl
import threading
import warnings

import pymysql
from pymysql.constants import CLIENT
from pymysql.cursors import Cursor, DictCursor, SSCursor, SSDictCursor

from common import attempt, show, title
from mysqlanswers import ANSWERS
from mysqlserver import CONNECT_ATTRS, PLUGIN_AUTH, PLUGIN_AUTH_LENENC, Server

KEY = os.environ.get('TEST_KEY')
KINDS = (Cursor, DictCursor, SSCursor, SSDictCursor)


def connect(server, **options):
    options = {'host': '127.0.0.1', 'port': server.port, 'user': 'app', 'password': server.password} | options
    return pymysql.connect(**options)


def log(server):
    for entry in sorted(server.take_log(), key=lambda entry: entry[0]):
        print('      >', *map(show, entry))


def login(name, server, **options):
    """Connects, asks something and closes."""
    def go():
        with connect(server, **options) as c:
            with c.cursor() as cursor:
                cursor.execute('SELECT 2 rows')
                return c.get_server_info(), c.get_host_info(), c.get_proto_info(), c.thread_id(), c.server_status, c.server_charset, c._secure, cursor.fetchall()
    attempt(name, go)
    log(server)


title('login')
for plugin in ('mysql_native_password', 'caching_sha2_password', 'sha256_password', ''):
    for password in ('', 'secret', 'pässword'):
        with Server(password=password, plugin=plugin or 'mysql_native_password', without=0 if plugin else PLUGIN_AUTH, answers=ANSWERS) as server:
            login(f'{plugin} {password}', server)
            login(f'{plugin} {password} wrong', server, password='wrong')
for switch in ('mysql_native_password', 'caching_sha2_password', 'sha256_password', 'mysql_clear_password', 'dialog', 'mysql_old_password', 'unknown_plugin', 'client_ed25519', 'old'):
    for password in ('', 'secret'):
        with Server(password=password, switch=switch, answers=ANSWERS) as server:
            login(f'switch to {switch} {password}', server)


class Dialog:
    def __init__(self, connection):
        self.connection = connection

    def prompt(self, echo, prompt):
        print('      asked', echo, prompt)
        return b'blue'


class Silent(Dialog):
    def prompt(self, echo, prompt):
        return None


class Clear:
    def __init__(self, connection):
        self.connection = connection

    def authenticate(self, packet):
        self.connection.write_packet(self.connection.password + b'\0')
        return self.connection._read_packet()


for plugin, questions in ((Dialog, [(2, b'Color? ', b'blue')]), (Dialog, [(2, b'Color? ', b'red')]), (Silent, [(3, b'Color? ', b'blue')]), (Clear, []), (object, []), (int, [])):
    with Server(password='secret', switch='dialog', questions=questions, answers=ANSWERS) as server:
        login(f'dialog {plugin.__name__}', server, auth_plugin_map={b'dialog': plugin})
with Server(password='secret', switch='mysql_clear_password', answers=ANSWERS) as server:
    login('own method', server, auth_plugin_map={'mysql_clear_password': Clear})
    login('own method', server, auth_plugin_map={'mysql_clear_password': Dialog})
with Server(password='secret', plugin='caching_sha2_password', unix='mysql.sock', answers=ANSWERS) as server:
    login('Unix socket', server, unix_socket='mysql.sock')
    login('Unix socket, cached', server, unix_socket='mysql.sock')
for without in (0, PLUGIN_AUTH_LENENC, CONNECT_ATTRS, PLUGIN_AUTH | CONNECT_ATTRS):
    for version in ('8.0.36', '5.5.5-10.11.6-MariaDB', '4.1'):
        with Server(version=version, without=without, charset=8 if without else 255, answers=ANSWERS) as server:
            login(f'{version} without {without:#x}', server, database='shop', program_name='name', charset='latin1' if without else 'utf8mb4', collation=None if without else 'utf8mb4_bin', init_command='SELECT 1 rows', sql_mode='ANSI', autocommit=None)
if KEY:
    context = ssl.create_default_context(cafile=KEY)
    context.verify_flags &= ~ssl.VERIFY_X509_STRICT
    loose = ssl._create_unverified_context()
    for plugin in ('mysql_native_password', 'caching_sha2_password', 'sha256_password'):
        with Server(password='secret', plugin=plugin, certificate=KEY, answers=ANSWERS) as server:
            login(f'TLS {plugin}', server, ssl={'verify_mode': 'none'})
            login(f'TLS {plugin} again', server, ssl=loose)
            login(f'TLS {plugin} with ca', server, ssl_ca=KEY, ssl_verify_cert=True)
            login(f'TLS {plugin} not wanted', server, ssl_disabled=True)
    for options in ({'ssl_ca': KEY, 'ssl_verify_identity': True, 'ssl_verify_cert': True}, {'ssl_ca': KEY, 'ssl_verify_identity': True, 'ssl_verify_cert': True, 'host': 'localhost'}, {'ssl': context, 'host': 'localhost'}):
        with Server(password='secret', certificate=KEY, answers=ANSWERS) as server:
            login(f'TLS {sorted(options)} {options.get("host")}', server, **options)
    with Server(password='secret', answers=ANSWERS) as server:
        login('TLS that the server does not have', server, ssl={'verify_mode': 'none'})
    from pymysql import _auth
    if _auth._have_cryptography:
        for plugin in ('caching_sha2_password', 'sha256_password'):
            for switch in (None, plugin):
                with Server(password='secret', plugin='mysql_native_password' if switch else plugin, switch=switch, key=KEY, answers=ANSWERS) as server:
                    login(f'RSA {plugin} {switch}', server)

title('types')
with Server(answers=ANSWERS) as server:
    for options in ({}, {'use_unicode': False}, {'conv': {}}, {'conv': pymysql.converters.conversions | {pymysql.FIELD_TYPE.TIME: pymysql.converters.convert_time, pymysql.FIELD_TYPE.BIT: lambda b: int.from_bytes(b, 'big'), str: lambda s, m: '<' + s + '>'}}):
        for kind in KINDS:
            # A connection for each: a converter that fails leaves the rest of the result unread.
            with connect(server, **options) as c:
                with c.cursor(kind) as cursor:
                    attempt(kind.__name__, cursor.execute, 'SELECT types')
                    print('   ', cursor.rowcount)
                    for d in cursor.description or ():
                        print('   ', d)
                    for _ in range(4):
                        attempt('row', cursor.fetchone)
                    print("   ", cursor.rowcount, cursor.rownumber)
                    for query in ('SELECT same', 'SELECT nobody'):
                        attempt(query, cursor.execute, query)
                        attempt('rows', lambda: (cursor.fetchall(), cursor.fetchall(), cursor.fetchmany(), cursor.rowcount))
                        if not c.open:
                            break
                attempt('literal', c.literal, ['a', b'b', 1])
    log(server)

title('cursors')
with Server(answers=ANSWERS) as server, connect(server) as c:
    for kind in KINDS:
        cursor = c.cursor(kind)
        print(' ', kind.__name__, cursor.execute('SELECT 10 rows'))
        for step in (lambda: cursor.fetchone(), lambda: cursor.fetchmany(2), lambda: cursor.fetchmany(), lambda: cursor.scroll(2), lambda: cursor.fetchone(), lambda: cursor.scroll(-1), lambda: cursor.scroll(1, 'absolute'), lambda: cursor.scroll(8, 'absolute'),
                     lambda: cursor.scroll(1, 'strange'), lambda: next(cursor), lambda: cursor.fetchmany(5), lambda: cursor.fetchone(), lambda: next(cursor), lambda: cursor.scroll(100), lambda: cursor.scroll(100, 'absolute'), lambda: cursor.rownumber):
            attempt('step', step)
        cursor.arraysize = 4
        cursor.execute('SELECT 9 rows')
        print('   ', [len(cursor.fetchmany()) for _ in range(4)])
        cursor.execute('SELECT 3 rows')
        attempt('leaves rows', cursor.execute, 'SELECT 1 rows')
        attempt('all', cursor.fetchall)
        cursor.execute('SELECT 3 rows')
        other = c.cursor()
        attempt('another cursor', other.execute, 'SELECT 1 rows')
        attempt('the first', cursor.fetchall)
        attempt('the other', other.fetchall)
        attempt('several', cursor.execute, 'CALL several(1)')
        while True:
            print('   ', cursor.fetchall(), cursor.rowcount, cursor.lastrowid, cursor.description and [d[0] for d in cursor.description])
            if not cursor.nextset():
                break
        attempt('callproc', cursor.callproc, 'several', (1, 'x', None))
        attempt('left', cursor.fetchone)
        attempt('callproc', cursor.callproc, 'several')
        attempt('failing', cursor.callproc, 'failing', [1])
        for query in ('SELECT warnings', 'UPDATE warnings', 'FAIL later'):
            attempt(query, cursor.execute, query)
            attempt('rows', cursor.fetchall)
            print('   ', cursor.warning_count, cursor.rowcount, cursor.lastrowid)
        print('   ', show(c.show_warnings()))
        attempt('type of the query', cursor.execute, b'SELECT 1 rows')
        attempt('type of the query', cursor.execute, 5)
        attempt('nothing', cursor.executemany, 'INSERT', [])
        cursor.close()
        cursor.close()
        attempt('closed', cursor.execute, 'SELECT 1 rows')
    log(server)

title('several statements')
with Server(answers=ANSWERS) as server:
    with connect(server, client_flag=CLIENT.MULTI_STATEMENTS) as c:
        for kind in KINDS:
            cursor = c.cursor(kind)
            for query in ("SELECT 1 rows; SELECT 2 rows; SET a = ';'", 'SELECT 1 rows; FAIL 1064; SELECT 1 rows', 'FAIL 1062; SELECT 1 rows', '', '  ;; '):
                attempt(repr(query), cursor.execute, query)
                for _ in range(3):
                    attempt('rows', cursor.fetchall)
                    attempt('next', cursor.nextset)
    with connect(server) as c:
        attempt('without the flag', c.cursor().execute, 'SELECT 1; SELECT 2')
        attempt('ping', c.ping, False)

title('data')
with Server(path=os.path.abspath('data.db'), answers=ANSWERS) as server:
    c = connect(server, autocommit=True)
    cursor = c.cursor()
    cursor.execute('CREATE TABLE `t` (`id` INTEGER NOT NULL AUTO_INCREMENT, name VARCHAR(50) UNIQUE, price NUMERIC(10, 2), at DATETIME, day DATE, length TIME, raw BLOB, note TEXT NOT NULL DEFAULT "", PRIMARY KEY (`id`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4')
    rows = [('first', decimal.Decimal('1.5'), datetime.datetime(2026, 1, 2, 3, 4, 5), datetime.date(2026, 1, 2), datetime.timedelta(hours=5), bytes(range(256)), "it's \\ \"x\" \n\0 %s"), ('日本語😀', None, None, None, None, None, ''),
            ('third', -7, datetime.datetime(1999, 12, 31, 23, 59, 59, 5), None, datetime.time(1, 2, 3), b'', '%')]
    insert = 'INSERT INTO t (name, price, at, day, length, raw, note) VALUES (%s, %s, %s, %s, %s, %s, %s)'
    print(' ', cursor.execute(insert, rows[0]), cursor.lastrowid, c.insert_id(), c.affected_rows())
    print(' ', cursor.executemany(insert, rows[1:]), cursor.lastrowid, cursor.rowcount)
    attempt('twice', cursor.execute, insert, rows[0])
    attempt('null', cursor.execute, 'INSERT INTO t (note) VALUES (%s)', None)
    attempt('null', cursor.execute, 'INSERT INTO t (note) VALUES (%s)', (None,))
    attempt('syntax', cursor.execute, 'SELEC 1')
    attempt('no table', cursor.execute, 'SELECT * FROM nothing')
    attempt('no column', cursor.execute, 'SELECT nothing FROM t')
    cursor.execute('SELECT * FROM t ORDER BY id')
    for row in cursor:
        print('   ', row)
    print(' ', cursor.execute('SELECT name, count(*) AS n FROM t WHERE name IN %s GROUP BY name ORDER BY name', (['first', 'third', 'none'],)), cursor.fetchall())
    print(' ', cursor.execute('SELECT %(a)s AS a, %(b)s AS b, %(a)s AS c', {'a': 'x%', 'b': 1.5}), cursor.fetchall())
    print(' ', cursor.execute('UPDATE t SET note = %s WHERE id > %s', ('changed', 1)), cursor.executemany('UPDATE t SET price = %s WHERE id = %s', [(1, 1), (2, 2), (3, 99)]), cursor.execute('DELETE FROM t WHERE id = 3'))
    cursor.max_stmt_length = 200
    server.take_log()
    print(' ', cursor.executemany('INSERT INTO t (name, note) VALUES (%(name)s, %(note)s) ON DUPLICATE KEY UPDATE note = VALUES(note)', [{'name': f'name {i % 9}', 'note': 'n' * i} for i in range(12)]))
    log(server)
    other = connect(server)
    look = other.cursor(DictCursor)
    c.autocommit(False)
    print(' ', c.get_autocommit(), other.get_autocommit())
    c.begin()
    cursor.execute('UPDATE t SET note = "new" WHERE id = 1')
    look.execute('SELECT note FROM t WHERE id = 1')
    other.commit()
    print(' ', look.fetchall())
    c.commit()
    look.execute('SELECT note FROM t WHERE id = 1')
    print(' ', look.fetchall())
    other.rollback()
    cursor.execute('DELETE FROM t')
    c.rollback()
    cursor.execute('SELECT count(*) FROM t')
    print(' ', cursor.fetchone())
    c.rollback()
    c.select_db('elsewhere')
    cursor.execute('SELECT database(), version(), connection_id()')
    print(' ', cursor.fetchall())
    attempt('select_db', c.select_db, 'nowhere')
    c.set_charset('latin1')
    c.set_character_set('utf8mb4', 'utf8mb4_bin')
    attempt('charset', c.set_character_set, 'nothing')
    c.kill(7)
    cursor.execute("SET sql_mode = 'NO_BACKSLASH_ESCAPES'")
    cursor.execute('SELECT %s AS a, %s AS b', ("it's \\n", b"\\'\xff"))
    print(' ', cursor.fetchall())
    cursor.close()
    c.close()
    other.close()
    log(server)

title('large packets')
with Server(answers=ANSWERS) as server, connect(server) as c:
    for kind in (Cursor, SSCursor):
        with c.cursor(kind) as cursor:
            for n in (250, 251, 65535, 65536, (1 << 24) - 200, (1 << 24) - 1 - 69, (1 << 24) + 5, 2 * (1 << 24)):
                cursor.execute(f'SELECT {n} characters')
                text, digest = cursor.fetchone()
                print(' ', n, len(text), hashlib.sha256(text.encode()).hexdigest() == digest, cursor.fetchone())
    with c.cursor() as cursor:
        # The packet with the command and 15 bytes of the query has one byte less than the largest one, the same size, and more.
        for n in ((1 << 24) - 2 - 15, (1 << 24) - 1 - 15, (1 << 24) - 15, 2 * ((1 << 24) - 1) - 16):
            cursor.execute('SELECT length ' + 'é' * (n // 2) + 'e' * (n % 2) + 'x')
            print(' ', cursor.fetchall())
        cursor.execute('SELECT 20000 rows')
        rows = cursor.fetchall()
        print(' ', len(rows), rows[-1], sum(r[0] for r in rows))
    log(server)

title('files')
with open('data.csv', 'w', encoding='utf-8') as f:
    f.writelines(f'{i},é\n' for i in range(9000))
with Server(answers=ANSWERS) as server:
    for local in (True, False):
        for kind in (Cursor, SSCursor):
            c = connect(server, local_infile=local)
            cursor = c.cursor(kind)
            attempt('file', cursor.execute, 'LOAD data.csv')
            print(' ', cursor.rowcount, c._result and c._result.message)
            if local:
                attempt('no file', cursor.execute, 'LOAD missing.csv')
                attempt('after it', cursor.execute, 'SELECT 1 rows')
            log(server)
            c._force_close()

title('failures')
with Server(answers=ANSWERS) as server:
    for kind in (Cursor, SSCursor):
        for query in ('FAIL 1062', 'FAIL 1064', 'FAIL 1213', 'FAIL 1205', 'FAIL 500', 'FAIL old', 'DIE', 'DIE inside', 'DIE later', 'DIE sequence', 'DIE zero', 'DIE strange'):
            c = connect(server)
            cursor = c.cursor(kind)
            attempt(query, cursor.execute, query)
            attempt('rows', cursor.fetchall)
            print('   ', c.open)
            attempt('again', cursor.execute, 'SELECT 1 rows')
            attempt('ping', c.ping, False)
            if c._result is not None and c._result.unbuffered_active:
                # A new connection of PyMySQL would wait for the rest of the old result, and so would the end of the result.
                c._result.unbuffered_active = False
                continue
            attempt('ping with a new connection', c.ping)
            attempt('again', cursor.execute, 'SELECT 1 rows')
            attempt('close', cursor.close)
            attempt('close', c.close)
            attempt('close', c.close)
    server.release = threading.Event()
    c = connect(server, read_timeout=0.2)
    attempt('too slow', c.cursor().execute, 'SLEEP')
    print(' ', c.open)
    server.release.set()
    port = server.port
attempt('no server', pymysql.connect, host='127.0.0.1', port=port, user='u')
attempt('no socket', pymysql.connect, unix_socket='missing.sock', user='u')
try:
    pymysql.connect(host='127.0.0.1', port=port, user='u')
except pymysql.Error as e:
    print(' ', repr(e.original_exception), 'ConnectionRefusedError' in e.traceback, e.args[0])

title('threads')
with Server(path=os.path.abspath('threads.db'), answers=ANSWERS) as server:
    with connect(server, autocommit=True) as c, c.cursor() as cursor:
        cursor.execute('CREATE TABLE work (id INTEGER PRIMARY KEY AUTO_INCREMENT, who INTEGER, n INTEGER)')
    failures = []

    def work(who):
        try:
            with connect(server, autocommit=True) as c, c.cursor() as cursor:
                for n in range(20):
                    cursor.execute('INSERT INTO work (who, n) VALUES (%s, %s)', (who, n))
                    cursor.execute('SELECT 50 rows')
                    assert len(cursor.fetchall()) == 50
        except Exception as e:
            failures.append(repr(e))
    threads = [threading.Thread(target=work, args=(i,)) for i in range(8)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    with connect(server) as c, c.cursor() as cursor:
        cursor.execute('SELECT who, count(*), sum(n) FROM work GROUP BY who ORDER BY who')
        print(' ', cursor.fetchall(), failures)
