"""aiomysql with the server of mysqlserver.py: connections, cursors, the pool, cancellation, and its layer for SQLAlchemy."""
import asyncio
import datetime
import decimal
import logging
import os
import ssl
import threading
import warnings

import aiomysql
from aiomysql.cursors import Cursor, DeserializationCursor, DictCursor, SSCursor, SSDictCursor
from pymysql.constants import CLIENT

from common import clean, describe, show, title
from mysqlanswers import ANSWERS
from mysqlserver import CONNECT_ATTRS, PLUGIN_AUTH, PLUGIN_AUTH_LENENC, Server

KEY = os.environ.get('TEST_KEY')
KINDS = (Cursor, DictCursor, SSCursor, SSDictCursor, DeserializationCursor)


async def attempt(name, f, /, *args, **kwargs):
    """common.attempt for a function that may give something to wait for."""
    with warnings.catch_warnings(record=True) as seen:
        warnings.simplefilter('always')
        try:
            result = f(*args, **kwargs)
            if hasattr(result, '__await__'):
                result = await result
            text = show(result)
        except (Exception, asyncio.CancelledError) as e:
            result = None
            text = '! ' + describe(e)
    print(f'  {name}: {text}')
    for w in seen:
        if w.category is not ResourceWarning:
            print(f'      warning {w.category.__name__}: {clean(str(w.message))}')
    return result


def options(server, **more):
    return {'host': '127.0.0.1', 'port': server.port, 'user': 'app', 'password': server.password} | more


def log(server):
    for entry in sorted(server.take_log(), key=lambda entry: entry[0]):
        print('      >', *map(show, entry))


async def login(name, server, **more):
    async def go():
        async with aiomysql.connect(**options(server, **more)) as c, c.cursor() as cursor:
            await cursor.execute('SELECT 2 rows')
            return c.get_server_info(), c.get_host_info(), c.get_proto_info(), c.thread_id(), c.server_status, c.host, c.port == more.get('port', server.port), c.user, c.db, c.charset, c.encoding, c.echo, c._auth_plugin_used, c._secure, await cursor.fetchall()
    await attempt(name, go)
    log(server)


async def logins():
    title('login')
    for plugin in ('mysql_native_password', 'caching_sha2_password', 'sha256_password', ''):
        for password in ('', 'secret', 'pässword'):
            with Server(password=password, plugin=plugin or 'mysql_native_password', without=0 if plugin else PLUGIN_AUTH, answers=ANSWERS) as server:
                await login(f'{plugin} {password}', server)
                await login(f'{plugin} {password} wrong', server, password='wrong')
    for switch in ('mysql_native_password', 'caching_sha2_password', 'sha256_password', 'mysql_clear_password', 'dialog', 'mysql_old_password', 'old'):
        with Server(password='secret', switch=switch, answers=ANSWERS) as server:
            await login(f'switch to {switch}', server)
    with Server(password='secret', plugin='mysql_clear_password', answers=ANSWERS) as server:
        await login('own choice', server, auth_plugin='mysql_clear_password')
    with Server(password='secret', plugin='caching_sha2_password', unix='mysql.sock', answers=ANSWERS) as server:
        await login('Unix socket', server, unix_socket='mysql.sock')
        await login('Unix socket, cached', server, unix_socket='mysql.sock')
    for without in (0, PLUGIN_AUTH_LENENC, CONNECT_ATTRS, PLUGIN_AUTH | CONNECT_ATTRS):
        with Server(without=without, answers=ANSWERS) as server:
            await login(f'without {without:#x}', server, db='shop', program_name='name', charset='latin1' if without else 'utf8mb4', init_command='SELECT 1 rows', sql_mode='"ANSI"', autocommit=None, connect_timeout=5)
    if KEY:
        loose = ssl._create_unverified_context()
        strict = ssl.create_default_context(cafile=KEY)
        for plugin in ('mysql_native_password', 'caching_sha2_password', 'sha256_password'):
            with Server(password='secret', plugin=plugin, certificate=KEY, answers=ANSWERS) as server:
                await login(f'TLS {plugin}', server, ssl=loose)
                await login(f'TLS {plugin} again', server, ssl=loose)
        with Server(password='secret', certificate=KEY, answers=ANSWERS) as server:
            await login('TLS localhost', server, ssl=strict, host='localhost')
            await login('TLS 127.0.0.1', server, ssl=strict)
        from pymysql import _auth
        if _auth._have_cryptography:
            for plugin in ('caching_sha2_password', 'sha256_password'):
                with Server(password='secret', plugin=plugin, key=KEY, answers=ANSWERS) as server:
                    await login(f'RSA {plugin}', server)


async def cursors():
    title('cursors')
    with Server(answers=ANSWERS) as server:
        async with aiomysql.connect(**options(server, client_flag=CLIENT.MULTI_STATEMENTS)) as c:
            for kind in KINDS:
                async with c.cursor(kind) as cursor:
                    await attempt(kind.__name__, cursor.execute, 'SELECT types')
                    print('   ', cursor.rowcount, cursor.description and cursor.description[:3], cursor.connection is c, cursor.lastrowid, cursor.arraysize)
                    async for row in cursor:
                        print('   ', show(row))
                    await cursor.execute('SELECT same')
                    print('   ', await cursor.fetchall(), await cursor.fetchall())
                    print('  ', await cursor.execute('SELECT 10 rows'))
                    for step in (lambda: cursor.fetchone(), lambda: cursor.fetchmany(2), lambda: cursor.fetchmany(), lambda: cursor.scroll(2), lambda: cursor.fetchone(), lambda: cursor.scroll(-1), lambda: cursor.scroll(1, 'absolute'), lambda: cursor.scroll(8, 'absolute'),
                                 lambda: cursor.scroll(1, 'strange'), lambda: cursor.fetchmany(5), lambda: cursor.fetchone(), lambda: cursor.scroll(100), lambda: cursor.rownumber):
                        await attempt('step', step)
                    await cursor.execute('SELECT 3 rows')
                    await attempt('leaves rows', cursor.execute, 'SELECT 1 rows')
                    await attempt('rows', cursor.fetchall)
                    await attempt('several', cursor.execute, 'SELECT 1 rows; CALL several(1)')
                    while True:
                        print('   ', await cursor.fetchall(), cursor.rowcount, cursor.lastrowid)
                        if not await cursor.nextset():
                            break
                    await attempt('callproc', cursor.callproc, 'several', (1, 'x', None))
                    for query in ('SELECT warnings', 'UPDATE warnings', 'FAIL later', 'FAIL 1062', 'FAIL old', b'SELECT 1 rows', 5):
                        await attempt(show(query), cursor.execute, query)
                        await attempt('rows', cursor.fetchall)
                    await attempt('mogrify', cursor.mogrify, 'a %s %s', (1, "it's"))
                await attempt('closed', cursor.execute, 'SELECT 1 rows')
                print('   ', cursor.closed)
            await attempt('not a cursor', c.cursor, int)
            for f in (c.ping, c.begin, c.commit, c.rollback, lambda: c.select_db('other'), lambda: c.select_db('nowhere'), lambda: c.kill(3), lambda: c.set_charset('latin1'), lambda: c.set_charset('nothing'), c.show_warnings, c.get_autocommit,
                      lambda: c.autocommit(True), c.get_transaction_status, c.character_set_name, c.affected_rows, c.insert_id, lambda: c.escape("it's"), lambda: c.escape(b'\xff'), lambda: c.literal([1, None])):
                await attempt('connection', f)
        print(' ', c.closed)
        await attempt('closed', c.ping, False)
        await attempt('closed', c.commit)
        log(server)


async def data():
    title('data')
    with Server(path=os.path.abspath('data.db'), answers=ANSWERS) as server:
        async with aiomysql.connect(**options(server, autocommit=True)) as c, c.cursor() as cursor:
            await cursor.execute('CREATE TABLE t (id INTEGER NOT NULL AUTO_INCREMENT, name VARCHAR(50) UNIQUE, price NUMERIC(10, 2), at DATETIME, raw BLOB, PRIMARY KEY (id))')
            rows = [('first', decimal.Decimal('1.5'), datetime.datetime(2026, 1, 2, 3, 4, 5), bytes(range(256))), ("日本語'\\", None, None, None), ('third', 3, datetime.datetime(1999, 1, 1, 0, 0, 0, 7), b'')]
            print(' ', await cursor.execute('INSERT INTO t (name, price, at, raw) VALUES (%s, %s, %s, %s)', rows[0]), cursor.lastrowid)
            print(' ', await cursor.executemany('INSERT INTO t (name, price, at, raw) VALUES (%s, %s, %s, %s)', rows[1:]), cursor.lastrowid, cursor.rowcount)
            print(' ', await cursor.executemany('UPDATE t SET price = %s WHERE id = %s', [(1, 1), (2, 2)]))
            await attempt('twice', cursor.execute, 'INSERT INTO t (name) VALUES (%s)', 'first')
            await cursor.execute('SELECT * FROM t ORDER BY id')
            print(' ', await cursor.fetchall())
            await c.begin()
            await cursor.execute('DELETE FROM t')
            print(' ', c.get_transaction_status())
            await c.rollback()
            await cursor.execute('SELECT count(*) FROM t')
            print(' ', await cursor.fetchone(), c.get_transaction_status())
        async with aiomysql.connect(**options(server)) as c, c.cursor(SSCursor) as cursor:
            for n in (65536, (1 << 24) - 1, (1 << 24) + 5):
                await cursor.execute(f'SELECT {n} characters')
                print(' ', n, len((await cursor.fetchone())[0]))
            for n in ((1 << 24) - 17, (1 << 24) - 16, (1 << 24)):
                await cursor.execute('SELECT length ' + 'e' * n)
                print(' ', await cursor.fetchall())
        log(server)
        with open('data.csv', 'w', encoding='utf-8') as f:
            f.writelines(f'{i},é\n' for i in range(9000))
        for local in (True, False):
            async with aiomysql.connect(**options(server, local_infile=local)) as c:
                cursor = await c.cursor()
                await attempt('file', cursor.execute, 'LOAD data.csv')
                if local:
                    await attempt('no file', cursor.execute, 'LOAD missing.csv')
                c.close()


async def failures():
    title('failures')
    with Server(answers=ANSWERS) as server:
        for kind in (Cursor, SSCursor):
            for query in ('DIE', 'DIE inside', 'DIE later', 'DIE sequence', 'DIE zero', 'DIE strange'):
                c = await aiomysql.connect(**options(server))
                cursor = await c.cursor(kind)
                await attempt(query, cursor.execute, query)
                await attempt('rows', cursor.fetchall)
                print('   ', c.closed)
                await attempt('again', cursor.execute, 'SELECT 1 rows')
                await attempt('ping', c.ping, False)
                c.close()
                await attempt('closed', c.ensure_closed)
        server.release = threading.Event()
        c = await aiomysql.connect(**options(server))
        cursor = await c.cursor()
        await attempt('too slow', asyncio.wait_for, cursor.execute('SLEEP'), 0.1)
        print('   ', c.closed)
        await attempt('after it', cursor.execute, 'SELECT 1 rows')
        c = await aiomysql.connect(**options(server))
        cursor = await c.cursor()
        task = asyncio.create_task(cursor.execute('SLEEP'))
        await asyncio.sleep(0.05)
        task.cancel('enough')
        await attempt('cancelled', asyncio.wait_for, task, 5)
        print('   ', c.closed, task.cancelled())
        server.release.set()
        port = server.port
    await attempt('no server', aiomysql.connect, host='127.0.0.1', port=port, user='u')
    await attempt('no socket', aiomysql.connect, unix_socket='missing.sock', user='u')
    await attempt('no charset', aiomysql.connect, host='127.0.0.1', port=port, user='u', charset='nothing')


async def pools():
    title('pool')
    with Server(path=os.path.abspath('pool.db'), answers=ANSWERS) as server:
        async with aiomysql.create_pool(minsize=2, maxsize=4, autocommit=True, **options(server)) as pool:
            print(' ', pool.minsize, pool.maxsize, pool.size, pool.freesize, pool.closed)
            async with pool.acquire() as c, c.cursor() as cursor:
                await cursor.execute('CREATE TABLE work (id INTEGER PRIMARY KEY AUTO_INCREMENT, who INTEGER, n INTEGER)')
                print(' ', pool.size, pool.freesize)
            order = []

            async def work(who):
                for n in range(5):
                    async with pool.acquire() as c, c.cursor() as cursor:
                        await cursor.execute('INSERT INTO work (who, n) VALUES (%s, %s)', (who, n))
                        assert pool.size <= 4
                order.append(who)
            await asyncio.gather(*(work(i) for i in range(12)))
            print(' ', sorted(order), pool.size, pool.freesize)
            async with pool.acquire() as c, c.cursor() as cursor:
                await cursor.execute('SELECT who, count(*), sum(n) FROM work GROUP BY who ORDER BY who')
                print(' ', await cursor.fetchall())
            held = [await pool.acquire() for _ in range(4)]
            await attempt('no more', asyncio.wait_for, pool.acquire(), 0.05)
            waiter = asyncio.create_task(pool._acquire())
            await asyncio.sleep(0)
            await pool.release(held.pop())
            held.append(await waiter)
            await held[0].begin()
            async with held[0].cursor() as cursor:
                await cursor.execute('DELETE FROM work')
            await pool.release(held.pop(0))
            print(' ', pool.size, pool.freesize)
            held[0].close()
            for c in held:
                await pool.release(c)
            print(' ', pool.size, pool.freesize)
            await pool.clear()
            print(' ', pool.size, pool.freesize)

            async def old():
                with (await pool) as c:
                    return type(c).__name__
            await attempt('await pool', old)
            await attempt('with pool', lambda: pool.__enter__())
            c = await pool.acquire()
            await attempt('early', pool.wait_closed)
            pool.close()
            await attempt('closing', pool.acquire)
            pool.terminate()
            print(' ', c.closed, pool.size)
            await pool.release(c)
        print(' ', pool.closed, pool.size)
        await attempt('sizes', aiomysql.create_pool, minsize=-1)
        await attempt('sizes', aiomysql.create_pool, minsize=5, maxsize=2)
        pool = await aiomysql.create_pool(minsize=1, pool_recycle=0, echo=True, **options(server))
        await asyncio.sleep(0.02)
        c = await pool.acquire()
        print(' ', c.thread_id() > 1, c.echo)
        # The server ends a connection that is not in use: the pool must see it.
        cursor = await c.cursor()
        await attempt('die', cursor.execute, 'DIE')
        await pool.release(c)
        async with pool.acquire() as c:
            print(' ', c.closed)
        pool.close()
        await pool.wait_closed()


async def alchemy():
    title('aiomysql.sa')
    try:
        import sqlalchemy
        from aiomysql import sa
    except Exception as e:
        print('!', describe(e))
        return
    from sqlalchemy import Column, ForeignKey, Integer, MetaData, String, Table, func, select
    from sqlalchemy.schema import CreateTable
    meta = MetaData()
    user = Table('user', meta, Column('id', Integer, primary_key=True), Column('name', String(20), default='nobody'), Column('age', Integer, default=lambda c=None: 7))
    address = Table('address', meta, Column('id', Integer, primary_key=True), Column('user_id', ForeignKey('user.id')), Column('mail', String(50)))
    with Server(path=os.path.abspath('sa.db'), answers=ANSWERS) as server:
        async with sa.create_engine(**options(server)) as engine:
            print(' ', engine.name, engine.driver, engine.minsize, engine.maxsize, engine.size, engine.freesize)
            async with engine.acquire() as c:
                for step in (lambda: c.execute(CreateTable(user)), lambda: c.execute(CreateTable(address)), lambda: c.execute(user.insert().values(name='Ann', age=5)), lambda: c.execute(user.insert(), [{'name': 'Bob', 'age': 1}, {'name': 'Cid', 'age': 2}]),
                             lambda: c.execute(user.insert(), name='Dan', age=3), lambda: c.execute(user.insert()), lambda: c.scalar(select(func.count()).select_from(user)), lambda: c.execute(address.insert().values(user_id=1, mail='a@b')),
                             lambda: c.execute('SELECT * FROM user WHERE name = %s', 'Bob'), lambda: c.execute(5), lambda: c.execute(user.update().values(age=9).where(user.c.id == 2))):
                    result = await attempt('step', step)
                    if hasattr(result, 'rowcount'):
                        print('   ', result.rowcount, result.lastrowid, result.returns_rows, result.closed)
                for query in (select(user), select(user, address.c.mail).join(address), select(user.c.name.label('x')).where(user.c.name.in_(['Ann', 'Cid']))):
                    async def rows():
                        result = await c.execute(query)
                        return result.keys, [(tuple(row.values()), dict(row), row[0]) async for row in result]
                    await attempt('rows', rows)
                transaction = await c.begin()
                await attempt('delete', c.execute, 'DELETE FROM user WHERE id > 2')
                nested = await attempt('nested', c.begin_nested)
                if nested:
                    await c.execute('DELETE FROM address')
                    await nested.rollback()
                print('   ', transaction.is_active, c.in_transaction)
                await transaction.rollback()
                await attempt('left', c.scalar, 'SELECT count(*) FROM user')
            await attempt('closed', c.execute, 'SELECT 1')
        log(server)


async def main():
    loop = asyncio.get_running_loop()
    loop.set_exception_handler(lambda loop, context: print('  loop:', context['message'], show(context.get('exception'))))
    for part in (logins, cursors, data, failures, pools, alchemy):
        await part()


logging.basicConfig(level=logging.WARNING, format='%(name)s %(message)s')
asyncio.run(main())
