# asyncpg over a socket: connections, statements, transactions, cursors, COPY,
# listeners, cancellation, timeouts and the pool, with the server of server.py.

import asyncio

import asyncpg

from server import Server
from wire import case, describe, print, scram_server, show


async def attempt(call, *args, **kw):
    try:
        return show(await (call(*args, **kw) if callable(call) else call))
    except asyncio.CancelledError:
        return 'cancelled'
    except Exception as e:
        return describe(e)


async def until(condition):
    # The machine that runs this may be busy.
    for _ in range(1000):
        if condition():
            return
        await asyncio.sleep(0.01)
    raise AssertionError('waited in vain')


def dump(server, title):
    case(title)
    print('--', title)
    for line in server.log:
        print('     ', line)
    server.log.clear()


async def use(server):
    con = await asyncpg.connect(host='127.0.0.1', port=server.port, user='me', password='pw', database='db', server_settings={'application_name': 'test'})
    print(con.get_server_version(), con.get_server_pid() > 0, con.is_closed(), con.get_settings().server_version)
    dump(server, 'connect')
    print(await con.fetch('count int4 -> n:int4 t:text', 3))
    print(await con.fetchrow('count int4 -> n:int4 t:text', 3), await con.fetchrow('count int4 -> n:int4 t:text', 0))
    print(await con.fetchval('count int4 -> n:int4 t:text', 3, column=1))
    print(await con.fetchval('echo int8 float8 bytea text _int4 -> a:int8 b:float8 c:bytea d:text e:_int4', 1, 2.5, b'x', 'y', [1, None], column=4))
    print(await con.fetchmany('count int4 -> n:int4 t:text', [(2,), (1,)]))
    print(await con.execute('SELECT'), await con.execute('count int4 -> n:int4', 2), await con.executemany('count int4', [(1,), (2,)]))
    for args in (('count int4 -> n:int4', 'x'), ('count int4 -> n:int4',), ('missing',), ('fail',), ('missing int4', 5)):
        print(args, await attempt(con.fetch(*args)))
    dump(server, 'queries')
    print(await con.fetch('echo mood -> m:mood', 'happy'))
    dump(server, 'introspection')

    stmt = await con.prepare('count int4 -> n:int4 t:text')
    print(stmt.get_query(), stmt.get_parameters(), stmt.get_attributes(), stmt.get_statusmsg())
    print(await stmt.fetch(2), await stmt.fetchval(5), stmt.get_statusmsg())
    async with con.transaction():
        print(con.is_in_transaction(), [tuple(r) async for r in stmt.cursor(5, prefetch=2)])
        cur = await con.cursor('count int4 -> n:int4 t:text', 7)
        print(await cur.fetch(2), await cur.fetchrow(), await cur.fetch(10), await cur.fetchrow())
        try:
            async with con.transaction():
                await con.fetch('fail')
        except asyncpg.DivisionByZeroError as e:
            print(describe(e), con.is_in_transaction())
    print(con.is_in_transaction(), await attempt(con.cursor('count int4 -> n:int4', 7)))
    tr = con.transaction(isolation='serializable', readonly=True)
    await tr.start()
    print(await attempt(con.fetch('fail')), await attempt(con.fetch('count int4 -> n:int4', 1)))
    await tr.rollback()
    del stmt, cur, tr
    dump(server, 'transactions')

    got = []

    async def sink(data): got.append(bytes(data))

    async def source():
        yield b'1\n'
        yield b'2\n'
    print(await con.copy_from_query('SELECT 1', output=sink), got)
    print(await con.copy_to_table('t', source=source()), list(server.sessions.values())[0].copied)
    print(await con.copy_records_to_table('t', records=[(1, 'a'), (2, None)], columns=['n', 't']), list(server.sessions.values())[0].copied)

    async def broken():
        yield b'1\n'
        raise KeyError('source')
    print(await attempt(con.copy_to_table('t', source=broken())))
    print(await con.fetchval('count int4 -> n:int4', 1))
    dump(server, 'copy')

    notes = []
    await con.add_listener('channel', lambda c, pid, channel, payload: notes.append((channel, payload)))
    con.add_log_listener(lambda c, m: notes.append((type(m).__name__, str(m), m.severity)))
    await con.execute('notify hello')
    await con.execute('notice')
    await asyncio.sleep(0)
    print(notes)
    await con.reset()
    dump(server, 'listeners')

    print(await attempt(con.fetch('sleep', timeout=0.5)))
    print(await con.fetchval('count int4 -> n:int4', 1))
    print(await attempt(con.execute('sleep', timeout=0.5)))
    print(await con.fetchval('count int4 -> n:int4', 1))
    dump(server, 'timeouts')
    slept = server.sleeping
    task = asyncio.ensure_future(con.fetch('sleep'))
    await until(lambda: server.sleeping > slept)
    print(await attempt(con.fetch('count int4 -> n:int4', 1)))
    task.cancel()
    print(await attempt(task), await con.fetchval('count int4 -> n:int4', 1))
    dump(server, 'cancellation')
    await con.close()
    print(con.is_closed(), await attempt(con.fetch('SELECT')))
    await until(lambda: 'terminate' in server.log)
    dump(server, 'close')

    con = await asyncpg.connect(host='127.0.0.1', port=server.port, user='me', database='db', statement_cache_size=0, command_timeout=0.5)
    print(await con.fetch('count int4 -> n:int4', 1), await con.fetch('count int4 -> n:int4', 1), await attempt(con.fetch('sleep')))
    ended = asyncio.get_running_loop().create_future()
    con.add_termination_listener(lambda c: ended.set_result(None))
    print(await attempt(con.execute('die')))
    await asyncio.wait_for(ended, 5)
    print(con.is_closed(), await attempt(con.fetch('SELECT')))
    con = await asyncpg.connect('postgresql://me@127.0.0.1:%d/db' % server.port)
    con.terminate()
    print(con.is_closed())
    server.log.clear()

    made = []

    async def init(con): made.append(con)
    async with asyncpg.create_pool(host='127.0.0.1', port=server.port, user='me', database='db', min_size=2, max_size=4, init=init) as pool:
        print(pool.get_size(), pool.get_idle_size(), len(made))

        async def work(n):
            async with pool.acquire() as con:
                await asyncio.sleep(0.001)
                return await con.fetchval('echo int4 -> n:int4', n)
        print(await asyncio.gather(*map(work, range(30))), pool.get_size())
        print(await pool.fetchval('echo text -> n:text', 'pool'), await pool.executemany('count int4', [(1,), (2,)]))
        async with pool.acquire() as a:
            print(repr(a)[:30], await attempt(a.fetch('fail')))
        print(await attempt(a.fetch, 'SELECT'))
        print(await attempt(pool.fetch('sleep', timeout=0.5)), await pool.fetchval('echo int4 -> n:int4', 5))
        holders = [await pool.acquire() for _ in range(4)]
        print(await attempt(pool.acquire(timeout=0.02)))
        for h in holders:
            await pool.release(h)
        await pool.expire_connections()
        print(await pool.fetchval('echo int4 -> n:int4', 6))
    print(await attempt(pool.fetch('SELECT')))


async def main():
    async with Server() as server:
        await use(server)
    for password in ('secret', 'other', None):
        async with Server(scram=scram_server) as server:
            try:
                con = await asyncpg.connect(host='127.0.0.1', port=server.port, user='me', password=password, database='db')
                print(await con.fetchval('echo text -> n:text', 'scram'))
                await con.close()
            except Exception as e:
                print(describe(e))
    try:
        await asyncpg.connect(host='127.0.0.1', port=server.port, user='me', password='x', database='db', timeout=2)
    except OSError as e:
        print('refused', isinstance(e, ConnectionRefusedError))


asyncio.run(main())
