# What the protocol does with the messages of a server: start, authentication,
# queries, errors, COPY, cancellation, timeouts and the end of the connection.
# Each line is what the program sees: results, exceptions, bytes written, calls
# of the transport and of the connection.

import asyncio
import gc
import struct
import sys

import asyncpg
from asyncpg.protocol import protocol

from wire import *

show_ = show


def out(link, *what):
    print('  ', *what, link.transport.take(), link.transport.calls, link.con.calls)
    link.transport.calls = []
    link.con.calls = []


async def result(task):
    try:
        return 'result ' + show_(await asyncio.wait_for(task, 10))
    except asyncio.CancelledError:
        return 'cancelled'
    except Exception as e:
        return 'error ' + describe(e)


FLOWS = []


def flow(f):
    FLOWS.append(f)
    return f


@flow
async def startup():
    for kw in ({}, {'server_settings': {'application_name': 'x', 'jit': 'off'}}, {'user': '\u3042'}, {'user': 5}):
        link = Link(**kw)
        try:
            print(kw, link.start(), link.transport.calls)
        except Exception as e:
            print(kw, describe(e), link.transport.calls)
        if link.connected.done():
            print(describe(link.connected.exception()))
    link = Link()
    link.connect()
    s = link.p.get_settings()
    print(s, s.server_version, link.p.get_server_pid(), link.p.is_connected(), link.p.is_closed(), link.p.is_in_transaction(), link.p.queries_count, link.p.is_ssl)
    for name in ('nothing', '_x'):
        try:
            print(getattr(s, name))
        except AttributeError as e:
            print(describe(e))
    link.feed(param('client_encoding', 'LATIN1'), param('TimeZone', 'UTC'))
    print(s)
    try:
        link.feed(param('client_encoding', 'nonsense'))
        print(s)
    except Exception as e:
        print(describe(e))
    link.p.is_ssl = 5
    print(link.p.is_ssl)


@flow
async def authentication():
    auth = lambda n, data=b'': msg(b'R', struct.pack('!i', n) + data)
    for name, messages, kw in (
            ('ok', [AUTH_OK, READY], {}), ('password', [auth(3), AUTH_OK + READY], {}), ('no password', [auth(3)], {'password': None}), ('md5', [auth(5, b'salt'), AUTH_OK, READY], {}),
            ('md5 no password', [auth(5, b'salt')], {'password': None}), ('md5 short', [auth(5, b'sa')], {}), ('kerberos', [auth(2)], {}), ('scm', [auth(6)], {}), ('gss', [auth(7)], {}), ('sspi', [auth(9)], {'gsslib': 'sspilib'}), ('gss continue', [auth(8, b'x')], {}),
            ('unknown', [auth(99)], {}), ('negative', [auth(-1)], {}), ('empty', [msg(b'R')], {}), ('sasl unknown', [auth(10, b'X-1\0Y\0\0')], {}), ('sasl none', [auth(10, b'\0')], {}), ('sasl open', [auth(10, b'SCRAM-SHA-256')], {}),
            ('sasl bad first', [auth(10, b'SCRAM-SHA-256\0\0'), auth(11, b'x')], {}), ('sasl other nonce', [auth(10, b'SCRAM-SHA-256\0\0'), auth(11, b'r=abc,s=c2FsdA==,i=1')], {}),
            # Not 11 and 12 without a 10 before: the original crashes.
            ('refused', [error('28P01', 'no', 'FATAL')], {}), ('refused, closed', [error('28P01', 'no', 'FATAL'), None], {}), ('closed', [None], {}), ('unexpected', [msg(b'D')], {}), ('ready only', [READY], {})):
        link = Link(**kw)
        link.start()
        sent = []
        for m in messages:
            try:
                if m is None:
                    link.p.connection_lost(None)
                else:
                    link.feed(m)
            except Exception as e:
                print(name, 'raised', describe(e))
            data = link.transport.take()
            sent.append(data[:27] if b'n,,' in data else data)
        done = link.connected.done()
        print(name, sent, link.connected.exception() and describe(link.connected.exception()) if done else 'waiting', link.p.is_connected(), link.transport.calls, link.con.calls)
    for name, kw, con in (('scram', {}, {}), ('scram wrong password', {'password': b'other'}, {}), ('scram wrong server', {'wrong': True}, {}), ('scram unicode', {'password': 'p\u00e4ss\u2168'.encode()[:0] + 'p\u00e4ssIX'.encode()}, {'password': 'p\u00e4ss\u2168'}), ('scram one', {'iterations': b'1'}, {}),
                          ('scram zero', {'iterations': b'0'}, {}), ('scram many', {'iterations': b'99999999999'}, {}), ('scram none', {'iterations': b'x'}, {})):
        link = Link(**con)
        link.start()
        link.feed(auth(10, b'SCRAM-SHA-256-PLUS\0SCRAM-SHA-256\0\0'))
        server = scram_server(link.transport.take(), **kw)
        a, b, first = next(server)
        print(name, a, b, end=' ')
        link.feed(auth(11, first))
        final = link.transport.take()
        if final:
            next(server)
            ok, c, last = server.send(final)
            print(ok, c, end=' ')
            link.feed(auth(12, last))
            if not link.connected.done():
                link.feed(AUTH_OK + READY)
        print(describe(link.connected.exception()) if link.connected.exception() else link.connected.result())


@flow
async def simple_query():
    link = Link()
    link.connect()
    q = lambda text='SELECT 1': link.p.query(text, None)
    for name, coro, replies in (
            ('one', q(), [complete('SELECT 1') + READY]), ('two', q('a; b'), [complete('A'), complete('B'), READY]), ('rows', q(), [row_desc(('a', 23)) + data_row(b'x') + complete() + READY]), ('empty', q(''), [msg(b'I') + READY]),
            ('error', q(), [error('42601', 'syntax', P='7', H='hint', D='detail', s='schema', d='type', W='where', F='file', L='12', R='routine', q='internal', p='3', t='t', c='c', n='n', Z='unknown') + READY]), ('error no code', q(), [msg(b'E', b'Mx\0\0') + READY]), ('empty error', q(), [msg(b'E', b'\0') + READY]),
            ('unknown code', q(), [error('ZZ999', 'x') + READY]), ('class code', q(), [error('22999', 'x') + READY]), ('plan', q(), [error('0A000', 'cached plan must not change result type', R='RevalidateCachedQuery') + READY]), ('cached', q(), [error('0A000', 'cached plan', R='RevalidateCachedQuery') + READY]), ('bad utf8', q(), [error('22000', 'x')[:-3] + b'\xff\0\0' + READY]),
            ('notice', q(), [msg(b'N', b'SNOTICE\0Mhello\0C00000\0\0') + complete() + READY]), ('notify', q(), [msg(b'A', struct.pack('!i', 5) + b'chan\0load\0') + complete() + READY]), ('unknown message', q(), [msg(b'?', b'abc') + complete() + READY]),
            ('in transaction', q('BEGIN'), [complete('BEGIN') + msg(b'Z', b'T')]), ('failed transaction', q(), [error() + msg(b'Z', b'E')]), ('odd status', q(), [complete() + msg(b'Z', b'?')]), ('text', q('\u3042\0x'), [complete() + READY]), ('tag', q(), [msg(b'C', b'\xff\0') + READY]), ('surrogate', q('\udc80'), [])):
        task = asyncio.ensure_future(coro)
        await turn()
        sent = link.transport.take()
        for r in replies:
            link.feed(r)
        print(name, sent, await result(task), link.p.is_in_transaction(), link.p.queries_count)
        out(link)
        if link.p.is_closed():
            link = Link()
            link.connect()
    for timeout in (True, 'x', '1', -1, 0, 5, [], None):
        task = asyncio.ensure_future(link.p.query('q', timeout))
        await turn()
        if link.transport.take():
            link.feed(complete() + READY)
        print(repr(timeout), await result(task))
    for text in (None, 5, b'x'):
        task = asyncio.ensure_future(link.p.query(text, None))
        await turn()
        print(repr(text), await result(task), link.p.is_closed())
        link = Link()
        link.connect()


@flow
async def extended_query():
    link = Link()
    link.connect()
    p = link.p
    task = asyncio.ensure_future(p.prepare('s1', 'SELECT $1', None, record_class=asyncpg.Record))
    await turn()
    print(link.transport.take())
    link.feed(PARSED + params_desc(23, 25), row_desc(('a', 23), ('b', 25)), b'')
    state = await task
    out(link, type(state).__name__, state.name, state.query, state.prepared, state.closed, state.refs, state._get_parameters(), state._get_attributes(), state._init_types())
    state._init_codecs()
    one = lambda *r: b''.join(data_row(*x) for x in r)
    i = lambda n: struct.pack('!i', n)
    for args, limit, extra, replies in (((1, 'x'), 0, False, BOUND + one((i(1), b'x'), (i(2), None)) + complete('SELECT 2') + READY), ((None, None), 5, True, BOUND + one((None, None)) + msg(b's') + READY), ((1, 'x'), 1, True, BOUND + complete('SELECT 0') + READY),
                                        ((1,), 0, False, None), ((1, 'x', 2), 0, False, None), (('a', 'x'), 0, False, None), ((1, 5), 0, False, None), (None, 0, False, None), (5, 0, False, None), ({}, 0, False, None), ('ab', 0, False, None), ([1, 'x'], 0, False, BOUND + complete() + READY), ((1, 'y' * 50), 0, False, BOUND + error('23505', 'dup') + READY),
                                        ((1, 'x'), 0, False, BOUND + one((i(1), b'x')) + error() + READY), ((1, 'x'), 0, False, BOUND + one((i(1),)) + complete() + READY), ((1, 'x'), 0, False, BOUND + one((b'1', b'x')) + complete() + READY), ((1, 'x'), 0, False, BOUND + one((i(1), b'\xff'), (i(1), b'ok')) + complete() + READY), ((1, 'x'), 0, False, msg(b'I') + READY)):
        task = asyncio.ensure_future(p.bind_execute(state, args, 'port', limit, extra, None))
        await turn()
        sent = link.transport.take()
        if replies:
            link.feed(replies)
        print(repr(args)[:30], limit, extra, sent, await result(task))
        out(link, link.p.queries_count)
    for name, coro, replies in (('bind', p.bind(state, (1, 'x'), 'cur', None), BOUND + READY), ('execute', p.execute(state, 'cur', 2, True, None), one((i(1), b'x')) + msg(b's') + READY), ('execute end', p.execute(state, 'cur', 0, True, None), complete('SELECT 0') + READY), ('close portal', p.close_portal('cur', None), CLOSED + READY),
                                ('bind bad', p.bind(state, (1,), 'cur', None), b''), ('bind error', p.bind(state, (1, 'x'), 'cur', None), error() + READY), ('close', p.close_statement(state, None), CLOSED + READY)):
        if name == 'close':
            state.attach()
            print(state.refs, await result(p.close_statement(state, None)))
            state.detach()
        task = asyncio.ensure_future(coro)
        await turn()
        sent = link.transport.take()
        if sent:
            link.feed(replies)
        print(name, sent, await result(task))
        out(link)
    print(state.closed, state.prepared)
    # A statement without a name is parsed with each query after mark_unprepared.
    state = await link.prepare([23], [('a', 23)])
    state.mark_unprepared()
    for _ in range(2):
        task = asyncio.ensure_future(p.bind_execute(state, (1,), '', 0, False, None))
        await turn()
        print(link.transport.take())
        link.feed(PARSED + BOUND + one((i(7),)) + complete() + READY)
        print(await result(task), state.prepared)
    try:
        (await link.prepare([], [], name='x')).mark_unprepared()
    except Exception as e:
        print(describe(e))
    for name, replies in (('prepare error', error('42P01', 'no table')), ('no data', PARSED + params_desc() + NO_DATA), ('unknown type', PARSED + params_desc(50000) + row_desc(('x', 50001)))):
        task = asyncio.ensure_future(p.prepare('', 'q', None, record_class=asyncpg.Record))
        await turn()
        link.transport.take()
        link.feed(replies)
        await turn()
        print(name, task.done(), end=' ')
        if not task.done():
            print(link.transport.take(), end=' ')
            link.feed(READY)
        print(await result(task))
        out(link)
        if name == 'unknown type':
            state = task.result()
            print(state._init_types())
            for f in (state._init_codecs, state._get_parameters, state._get_attributes):
                try:
                    print(f())
                except Exception as e:
                    print(describe(e))


@flow
async def many():
    async def run(args, *replies, timeout=None, return_rows=False, state=None, status=b'I', pause=False):
        link = Link()
        link.connect()
        if status != b'I':
            await link.run(link.p.query('BEGIN', None), complete('BEGIN') + msg(b'Z', status))
        state = await link.prepare([23], [('a', 23)] if return_rows else [])
        task = asyncio.ensure_future(link.p.bind_execute_many(state, args, '', timeout, return_rows))
        await turn()
        sent = link.transport.take()
        print('  sent', len(sent), sent[:90], link.transport.calls)
        for r in replies:
            link.feed(r)
        print('  ', await result(task), link.p.is_closed(), link.p.queries_count)
        out(link)
    done = BOUND + complete('INSERT 0 1')
    rows = BOUND + data_row(struct.pack('!i', 5)) + complete('INSERT 0 1')
    for name, args, replies, kw in (('two', [(1,), (2,)], [done * 2 + READY], {}), ('none', [], [READY], {}), ('generator', ((n,) for n in range(3)), [done * 3 + READY], {}), ('rows', [(1,), (2,)], [rows * 2 + READY], {'return_rows': True}),
                                    ('first bad', [('x',), (2,)], [], {}), ('second bad', [(1,), ('x',)], [READY], {}), ('second bad, transaction', [(1,), ('x',)], [error() + msg(b'Z', b'E')], {'status': b'T'}), ('not a sequence', [(1,), 5], [READY], {}), ('dict', [{}], [], {}), ('server error', [(1,), (2,)], [done + error('23505', 'dup') + READY], {}),
                                    ('not iterable', 5, [], {}), ('raising', (1 // 0 for _ in 'a'), [], {}), ('many', [(n,) for n in range(5000)], [done * 5000 + READY], {})):
        print(name)
        try:
            await run(args, *replies, **kw)
        except Exception as e:
            print('  raised', describe(e))
    # A transport that cannot take more.
    for name, wait in (('resumed', False), ('timeout', True)):
        link = Link()
        link.connect()
        state = await link.prepare([25], [])
        link.p.pause_writing()
        task = asyncio.ensure_future(link.p.bind_execute_many(state, [('x' * 100000,)] * 40, '', 0.05 if wait else None, False))
        await turn()
        print(name, sum(map(len, link.transport.out)), link.transport.calls, task.done())
        if wait:
            await asyncio.sleep(0.1)
            out_ = link.transport.take()
            print(len(out_), out_[-60:].split(b'xx')[-1], link.con.calls)
            link.feed(READY)
            for sent, waiter in link.con.cancels:
                print(sent.done(), waiter.done())
        else:
            link.p.resume_writing()
            for _ in range(40):
                await turn()
            print(sum(map(len, link.transport.out)), link.transport.calls)
            link.feed(done * 40 + READY)
        print(await result(task))


@flow
async def states():
    link = Link()
    link.connect()
    p = link.p
    first = asyncio.ensure_future(p.query('a', None))
    await turn()
    print(await result(p.query('b', None)))
    print(await result(p.prepare('', 'b', None, record_class=asyncpg.Record)))
    link.transport.take()
    link.feed(complete() + READY)
    print(await result(first))
    # Messages that come when nothing runs.
    for m in (READY, complete(), error('57P01', 'shutdown', 'FATAL'), msg(b'N', b'Mhello\0\0'), msg(b'A', struct.pack('!i', 5) + b'c\0p\0'), param('a', 'b'), msg(b'D', b'\0\0'), msg(b'X')):
        link = Link()
        link.connect()
        try:
            link.feed(m)
            print(m, 'ok', link.p.is_closed())
        except Exception as e:
            print(m, describe(e), link.p.is_closed())
        out(link)
        print('  ', await result(link.p.query('q', 0.01)))
    # Messages in pieces.
    link = Link()
    link.connect()
    state = await link.prepare([23], [('a', 25)])
    stream = BOUND + b''.join(data_row(bytes([65 + n]) * n * 7) for n in range(6)) + msg(b'N', b'Mhello\0\0') + complete('SELECT 6') + READY
    for size in (1, 2, 3, 5, 7, 11, 50, 100):
        task = asyncio.ensure_future(link.p.bind_execute(state, (1,), '', 0, True, None))
        await turn()
        for k in range(0, len(stream), size):
            link.p.data_received(stream[k:k + size])
        r = await task
        print(size, [len(x[0]) for x in r[0]], r[1:], link.con.calls)
        link.con.calls = []
    for data in (bytearray(b'ab'), memoryview(b'ab'), 'ab', None):
        try:
            print(link.p.data_received(data))
        except Exception as e:
            print(type(data).__name__, type(e).__name__)


@flow
async def broken_messages():
    async def query(p, state): return await p.query('q', None)
    async def bind(p, state): return await p.bind_execute(state, (), '', 0, True, None)
    async def prepare(p, state): return await p.prepare('', 'q', None, record_class=asyncpg.Record)
    h = lambda *n: struct.pack('!%dh' % len(n), *n)
    for f, messages in ((query, [msg(b'Z'), msg(b'Z', b'II'), msg(b'C'), msg(b'C', b'SELECT'), msg(b'C', b'a\0b\0'), msg(b'E'), msg(b'E', b'M'), msg(b'E', b'Mabc'), msg(b'E', b'Mabc\0'), msg(b'N', b'x'), msg(b'A', b'\0'), msg(b'A', struct.pack('!i', 1) + b'x'), msg(b'S', b'x'), msg(b'S', b'x\0'), msg(b'S'), msg(b'K', b'\0'), msg(b'K', bytes(8))]),
                        (bind, [msg(b'D'), msg(b'D', b'\0'), msg(b'D', h(1)), msg(b'D', h(2) + struct.pack('!i', 0)), msg(b'D', h(1) + struct.pack('!i', 5) + b'ab'), msg(b'D', h(1) + struct.pack('!i', -2)), msg(b'D', h(1) + struct.pack('!i', 0) + b'more'), msg(b'D', h(-1)), msg(b'D', h(0)), msg(b'D', h(1) + struct.pack('!i', 1000)), msg(b'T', b''), msg(b'2', b'x')]),
                        (prepare, [msg(b't'), msg(b't', h(1)), msg(b't', h(-1)), msg(b't', h(1) + b'\0'), msg(b't', h(0) + b'x'), PARSED + params_desc() + msg(b'T'), PARSED + params_desc() + msg(b'T', h(1)), PARSED + params_desc() + msg(b'T', h(1) + b'abc'), PARSED + params_desc() + msg(b'T', h(1) + b'abc\0' + bytes(17)), PARSED + params_desc() + msg(b'T', h(-1)), PARSED + params_desc() + row_desc(('a', 23)) + b'']),):
        for m in messages:
            link = Link()
            link.connect()
            state = await link.prepare([], [('a', 25)])
            task = asyncio.ensure_future(f(link.p, state))
            await turn()
            link.transport.take()
            raised = ''
            for part in (m, complete() + READY):
                try:
                    link.feed(part)
                except Exception as e:
                    raised += ' raised ' + describe(e)
            await turn()
            print(f.__name__, m, raised or 'ok', await result(task) if task.done() else 'waiting', link.p.is_closed(), link.p.get_server_pid(), link.transport.calls, link.con.calls)
            task.cancel()
            await turn()
    del link, task
    gc.collect()


@flow
async def after_error():
    # What is left in the buffer when a message raised, and what comes then.
    z = READY
    for parts in ([z[:5], z[5:]], [z[:1], z[1:]], [z, z[:5], z[5:]], [z + z, z[:5], z[5:]], [z + z + z[:1], z[1:4], z[4:]]):
        link = Link()
        link.connect()
        said = []
        for part in parts:
            try:
                link.feed(part)
                said.append('ok')
            except Exception as e:
                said.append(type(e).__name__)
        print(parts, said, (await link.run(link.p.query('q', None), complete() + READY))[0])


@flow
async def cancellation():
    async def link_():
        link = Link()
        link.connect()
        return link, await link.prepare([], [('a', 25)])
    # A cancelled task: the connection asks the server to cancel, and the next
    # query waits for the result of the first.
    for kind in ('query', 'bind', 'prepare'):
        link, state = await link_()
        coro = {'query': lambda: link.p.query('q', None), 'bind': lambda: link.p.bind_execute(state, (), '', 0, False, None), 'prepare': lambda: link.p.prepare('', 'q', None, record_class=asyncpg.Record)}[kind]()
        task = asyncio.ensure_future(coro)
        await turn()
        link.transport.take()
        task.cancel()
        await turn()
        print(kind, await result(task))
        out(link)
        second = asyncio.ensure_future(link.p.query('second', None))
        await turn()
        out(link, 'waits', second.done())
        sent, waiter = link.con.cancels[0]
        sent.set_result(None)
        await turn()
        out(link, 'sent', second.done(), waiter.done())
        link.feed(error('57014', 'canceled') + READY)
        await turn()
        out(link, 'canceled', waiter.done())
        link.feed(complete('SECOND') + READY)
        print('  ', await result(second))
    # A timeout.
    link, state = await link_()
    task = asyncio.ensure_future(link.p.query('slow', 0.02))
    print('timeout', await result(task))
    out(link)
    print('  ', await result(link.p.query('next', 0.02)))
    out(link, link.p.is_closed())
    # The result comes before the cancellation is sent.
    link, state = await link_()
    task = asyncio.ensure_future(link.p.query('q', None))
    await turn()
    task.cancel()
    await turn()
    link.feed(complete() + READY)
    out(link, 'late', task.cancelled())
    link.con.cancels[0][0].set_result(None)
    print('  ', await link.run(link.p.query('next', None), complete('N') + READY))
    # The connection goes away.
    for exc in (None, ConnectionResetError('reset')):
        link, state = await link_()
        task = asyncio.ensure_future(link.p.query('q', None))
        await turn()
        link.p.connection_lost(exc)
        print('lost', await result(task), link.p.is_closed(), link.p.is_connected())
        out(link)
        print('  ', await result(link.p.query('q', None)))
    link, state = await link_()
    task = asyncio.ensure_future(link.p.query('q', None))
    await turn()
    link.feed(error('57P01', 'terminating', 'FATAL'))
    link.p.connection_lost(None)
    print('fatal', await result(task))
    # A cancelled wait for a cancellation.
    link, state = await link_()
    task = asyncio.ensure_future(link.p.query('q', None))
    await turn()
    task.cancel()
    await turn()
    second = asyncio.ensure_future(link.p.query('second', None))
    await turn()
    second.cancel()
    print('second', await result(second), link.con.cancels[0][0].cancelled(), link.con.cancels[0][1].cancelled())
    link.con.cancels[0][0].set_result(None)
    link.feed(error('57014', 'canceled') + READY)
    print('  ', await link.run(link.p.query('third', None), complete('T') + READY))


@flow
async def closing():
    for kind in ('idle', 'busy', 'lost error', 'timeout', 'abort', 'abort busy', 'twice', 'cancelled'):
        link = Link()
        link.connect()
        p = link.p
        busy = None
        if kind in ('busy', 'abort busy'):
            busy = asyncio.ensure_future(p.query('q', None))
            await turn()
        if kind.startswith('abort'):
            p.abort()
            p.abort()
            print(kind, busy and await result(busy), p.is_closed(), p.is_connected())
            out(link)
            continue
        link.transport.take()
        task = asyncio.ensure_future(p.close(0.02 if kind == 'timeout' else 5))
        await turn()
        if busy:
            out(link, 'closing', task.done())
            for sent, _ in link.con.cancels:
                sent.set_result(None)
            await turn()
            link.feed(error('57014', 'canceled') + READY)
            await turn()
            print('  ', await result(busy))
        out(link, 'terminate', task.done())
        if kind == 'twice':
            print('  ', await result(p.close(None)))
        if kind == 'cancelled':
            task.cancel()
        elif kind != 'timeout':
            p.connection_lost(ConnectionResetError('x') if kind == 'lost error' else None)
        print(kind, await result(task), p.is_closed(), p.is_connected())
        out(link)
        print('  ', await result(p.query('q', None)))


@flow
async def copy():
    async def start(coro):
        task = asyncio.ensure_future(coro)
        await turn()
        return task
    got = []

    async def sink(data): got.append(bytes(data))

    async def bad_sink(data): raise KeyError('sink')

    async def slow_sink(data): await asyncio.sleep(1)
    head = msg(b'H', b'\0\0\0')
    data = lambda b: msg(b'd', b)
    done = msg(b'c') + complete('COPY 2') + READY
    for name, parts, s, timeout in (('out', [head + data(b'a\n') + data(b'b\n') + done], sink, None), ('pieces', [head, data(b'a\n'), data(b'b\n'), done], sink, None), ('empty', [head + done], sink, None), ('error', [error('42501', 'no') + READY], sink, None), ('error later', [head + data(b'a'), error() + READY], sink, None),
                                    ('sink', [head + data(b'a')], bad_sink, None), ('slow sink', [head + data(b'a')], slow_sink, 0.02), ('no answer', [], sink, 0.02), ('large', [head + data(b'x' * 100000) * 3 + done], sink, None)):
        link = Link()
        link.connect()
        got.clear()
        task = await start(link.p.copy_out('COPY t TO STDOUT', s, timeout))
        for part in parts:
            link.feed(part)
            await turn()
            await turn()
        print(name, await result(task), [len(g) if len(g) > 99 else g for g in got])
        out(link)

    async def chunks(*items):
        for i in items:
            if isinstance(i, Exception):
                raise i
            yield i

    async def slow():
        yield b'a'
        await asyncio.sleep(1)
    head = msg(b'G', b'\0\0\0')
    done = complete('COPY 2') + READY
    for name, reader, buffer, timeout, last in (('in', chunks(b'a\n', b'b\n'), None, None, done), ('in buffer', None, b'xyz', None, done), ('in bytearray', None, bytearray(b'xyz'), None, done), ('in memoryview', chunks(memoryview(b'xyz')), None, None, done), ('in str', chunks('abc'), None, None, error('57014', 'canceled') + READY), ('in raises', chunks(b'a', KeyError('\udc80')), None, None, error('57014', 'canceled') + READY),
                                                ('in not iterable', 5, None, None, error('57014', 'canceled') + READY), ('in slow', slow(), None, 0.02, error('57014', 'canceled') + READY), ('in refused', chunks(b'a', b'b'), None, None, error('22P02', 'bad') + READY), ('in large', chunks(b'x' * 600000, b'y'), None, None, done)):
        link = Link()
        link.connect()
        task = await start(link.p.copy_in('COPY t FROM STDIN', reader, buffer, None, None, timeout))
        for _ in range(4):
            await turn()
        if timeout:
            await asyncio.sleep(0.05)
        sent = link.transport.take()
        print(name, sent if len(sent) < 300 else (len(sent), sent[:40], sent[-20:]), link.transport.calls, link.con.calls)
        link.con.calls, link.transport.calls = [], []
        link.feed(head + last)
        print('  ', await result(task))
        out(link)

    async def records():
        for r in ((1, 'a'), (2, None)):
            yield r
    for name, rows, last in (('records', [(1, 'a'), (None, 'b')], done), ('records async', records(), done), ('records none', [], done), ('records short', [(1,)], error() + READY), ('records bad', [(1, 5)], error() + READY), ('records list', [[1, 'a']], done), ('records int', [5], error() + READY), ('records large', [(1, 'x' * 1000)] * 1100, done), ('not iterable', 5, error() + READY)):
        link = Link()
        link.connect()
        state = await link.prepare([], [('a', 23), ('b', 25)])
        task = await start(link.p.copy_in('COPY t FROM STDIN', None, None, rows, state, None))
        for _ in range(4):
            await turn()
        sent = link.transport.take()
        print(name, sent if len(sent) < 300 else (len(sent), zlib.crc32(sent)), link.transport.calls, link.con.calls)
        link.con.calls, link.transport.calls = [], []
        link.feed(head + last)
        print('  ', await result(task))
        out(link)
    link = Link()
    link.connect()
    link.p.get_settings().register_data_types([dict(oid=20001, ns='public', name='mood', kind=b'e', basetype=None, elemtype=None, elemdelim=',', range_subtype=None, attrtypoids=None, attrnames=None)])
    link.p.get_settings().add_python_codec(23, 'int4', 'pg_catalog', [], 'scalar', str, int, 'text')
    state = await link.prepare([], [('a', 23)])
    task = await start(link.p.copy_in('COPY t FROM STDIN', None, None, [(1,)], state, None))
    link.feed(head + error('57014', 'canceled') + READY)
    print('no binary encoder', await result(task))


@flow
async def record_classes():
    class Mine(asyncpg.Record):
        def __getattr__(self, name): return self[name]
    link = Link(record_class=Mine)
    link.connect()
    state = await link.prepare([], [('a', 25), ('b', 25), ('a', 25)])
    rows = await link.decode(state, [b'1', b'2', b'3'], [None, b'', b'x'])
    print([type(r).__name__ for r in rows], rows, rows[0].b, rows[0]['a'], list(rows[0].keys()), list(rows[0].items()), dict(rows[0]))
    print(state.record_class, link.p.get_record_class())
    for cls in (int, None):  # The original crashes with tuple.
        try:
            state = await link.prepare([], [('a', 25)], record_class=cls)
            print(cls, await link.decode(state, [b'1']))
        except Exception as e:
            print(cls, describe(e), link.p.is_closed())
        link = Link(record_class=Mine)
        link.connect()


async def main():
    only = [a for a in sys.argv[1:] if a not in ('full', 'guard')]
    for f in FLOWS:
        if not only or f.__name__ in only:
            case(f.__name__)
            print('==', f.__name__)
            await f()


loop = asyncio.new_event_loop()
loop.set_exception_handler(lambda loop, context: print('   loop:', context['message'], context.get('exception') and describe(context['exception'])))
asyncio.set_event_loop(loop)
loop.run_until_complete(main())
gc.collect()
loop.run_until_complete(asyncio.sleep(0))
