# Answers of a server that are broken at random. The arguments are the first
# seed, the number of seeds and "wild" for messages whose bytes are broken, too,
# not only their order. With "patient" a caller that still waits at the end
# cancels, where its connection is closed otherwise. A line for each seed says
# what came of it; the test only wants that the program ends.

import asyncio
import struct
import sys

import asyncpg
from asyncpg.protocol import protocol

from wire import *

first, count = int(sys.argv[1]), int(sys.argv[2])
wild = 'wild' in sys.argv
# The original makes room for any count, so it never gets broken bytes.
assert not wild or sys.implementation.name == 'orochi'
quiet = 'quiet' in sys.argv
patient = 'patient' in sys.argv
OID = protocol.BUILTIN_TYPE_NAME_MAP
i4 = lambda n: struct.pack('!i', n)
el = lambda b: i4(len(b)) + b
TYPES = [typ(20003, 'pair', b'c', attrtypoids=[23, 25], attrnames=['a', 'b']), typ(20010, 'strange', b'b'), typ(20002, '_strange', b'b', elemtype=20010, elemtype_name='strange')] + CATALOG
VALUES = [(23, i4(5)), (25, b'text'), (1700, struct.pack('!hhHHhh', 2, 0, 0, 3, 12, 3450)), (1007, i4(1) + i4(0) + i4(23) + i4(2) + i4(1) + el(i4(1)) + i4(-1)), (3904, b'\x02' + el(i4(1)) + el(i4(9))), (4451, i4(1) + el(b'\x02' + el(i4(1)) + el(i4(9)))),
          (1114, struct.pack('!q', 10**15)), (1186, struct.pack('!qii', 10**9, 3, 14)), (869, bytes([2, 24, 0, 4, 1, 2, 3, 4])), (2950, bytes(16)), (3802, b'\x01{}'), (2249, i4(2) + i4(23) + el(i4(1)) + i4(25) + el(b'x')), (20003, i4(2) + i4(23) + el(i4(1)) + i4(25) + el(b'x')),
          (20002, b'{a,"b c",NULL}'), (602, b'\0' + i4(1) + struct.pack('!dd', 1, 2)), (604, i4(1) + struct.pack('!dd', 1, 2)), (2970, i4(1) + struct.pack('!QQQ', 1, 2, 3)), (1562, i4(9) + b'ab'), (1266, struct.pack('!qi', 10**9, 3600)), (17, b'\0\1'), (16, b'\1'), (701, bytes(8)), (27, bytes(6)), (1082, i4(8000)), (1083, struct.pack('!q', 10**9))]


def mutate(r, data):
    data = bytearray(data)
    for _ in range(r.choice((0, 1, 1, 2, 3))):
        if not data:
            break
        k = r.randrange(6)
        at = r.randrange(len(data))
        if k <= 2:
            data[at] = r.choice((0, 1, 2, 3, 7, 0x7f, 0x80, 0xff, r.randrange(256)))
        elif k == 3:
            del data[at:at + r.randrange(1, 9)]
        elif k == 4:
            data[at:at] = r.randbytes(r.randrange(1, 9))
        else:
            data[at:at + 4] = struct.pack('!i', r.choice((-1, 0, 1, 2, -2, 5, 2**31 - 1, -2**31)))
    return bytes(data)


def spoil(r, messages):
    # messages are (type, body).
    messages = list(messages)
    out = []
    for kind, body in messages:
        n = r.randrange(12)
        if n == 0:
            continue
        if n == 1:
            out.append(msg(kind, body))
        if n == 2:
            kind = bytes([r.choice(b'123ACDEGHIKNRSTZcdnst' if wild else b'123ACEGHIKNRSZcdns')])
        if n < 6 and wild:
            body = mutate(r, body)
        out.append(msg(kind, body))
    data = b''.join(out)
    return mutate(r, data) if wild and r.random() < 0.5 else data


def split(m):
    out = []
    while m:
        n = struct.unpack('!i', m[1:5])[0]
        out.append((m[:1], m[5:n + 1]))
        m = m[n + 1:]
    return out


async def one(seed):
    r = rng('fuzz %d' % seed)
    case('seed', seed)
    link = Link()
    lines = []

    def feed(data):
        while data and not link.p.is_closed():
            n = r.choice((1, 5, 20, 1000, 1000))
            try:
                link.p.data_received(data[:n])
            except Exception as e:
                lines.append('raised ' + describe(e))
                # asyncio closes the connection then.
                link.p.connection_lost(e)
            data = data[n:]
    kind = r.choice(('auth', 'query', 'bind', 'bind', 'bind', 'prepare', 'many', 'copy_out', 'copy_in', 'cancel'))
    if kind == 'auth':
        link.start()
        for m in (AUTH_OK + param('server_version', '17') + KEY + READY, msg(b'R', i4(5) + b'salt') + AUTH_OK + READY, msg(b'R', i4(10) + b'SCRAM-SHA-256\0\0') + msg(b'R', i4(11) + b'r=x,s=eA==,i=1'))[r.randrange(3 if wild else 2):][:1]:  # The original crashes when an exchange begins with 11.
            feed(spoil(r, split(m)))
        f = link.connected
        link.transport.take()
        return lines + [f.exception() and describe(f.exception()) or repr(f.result()) if f.done() else 'waiting']
    link.connect()
    link.p.get_settings().register_data_types(TYPES)
    cols = [r.choice(VALUES) for _ in range(r.randrange(1, 4))]
    state = await link.prepare([], [('c%d' % i, c[0]) for i, c in enumerate(cols)])
    row = data_row(*[c[1] for c in cols])
    notice = msg(b'N', b'SNOTICE\0Mhello\0C00000\0\0') + msg(b'A', i4(5) + b'c\0p\0')

    async def sink(data): lines.append('sink %r' % bytes(data))
    coro, reply = {
        'query': lambda: (link.p.query('q', None), row_desc(('a', 25)) + notice + complete() + READY),
        'bind': lambda: (link.p.bind_execute(state, (), '', 0, True, None), BOUND + row * 3 + r.choice((complete('SELECT 3'), msg(b's'), error())) + READY),
        'prepare': lambda: (link.p.prepare('', 'q', None, record_class=asyncpg.Record), PARSED + params_desc(23, 1007) + row_desc(('a', 23), ('b', 25)) + READY),
        'many': lambda: (link.p.bind_execute_many(state, [()] * 3, '', None, True), (BOUND + row + complete()) * 3 + READY),
        'copy_out': lambda: (link.p.copy_out('COPY', sink, None), msg(b'H', b'\0\0\0') + msg(b'd', b'ab') * 3 + msg(b'c') + complete('COPY 3') + READY),
        'copy_in': lambda: (link.p.copy_in('COPY', None, b'xyz', None, None, None), msg(b'G', b'\0\0\0') + complete('COPY 3') + READY),
        'cancel': lambda: (link.p.query('q', None), error('57014', 'canceled') + READY),
    }[kind]()
    task = asyncio.ensure_future(coro)
    await turn()
    if kind == 'cancel':
        task.cancel()
        await turn()
        for sent, _ in link.con.cancels:
            sent.set_result(None)
    feed(spoil(r, split(reply)))
    await turn()
    feed(READY if r.random() < 0.5 else b'')
    await turn()
    if not task.done():
        lines.append('waiting')
        if patient:
            # As after a timeout: a cancel request, which the server answers.
            task.cancel()
            await turn()
            for sent, _ in link.con.cancels:
                if not sent.done():
                    sent.set_result(None)
            try:
                feed(error('57014', 'canceled') + READY)
            except Exception as e:
                lines.append(describe(e))
            await turn()
        else:
            link.p.connection_lost(None)
            await turn()
            link.p.abort()
    try:
        v = await asyncio.wait_for(task, 5)
        lines.append(show(v) if not isinstance(v, protocol.PreparedStatementState) else 'statement %s %s' % (v._init_types(), v.closed))
        if isinstance(v, protocol.PreparedStatementState):
            v._init_codecs()
            lines.append(repr(v._get_parameters()) + repr(v._get_attributes()))
    except asyncio.CancelledError:
        lines.append('cancelled')
    except Exception as e:
        lines.append(describe(e))
    lines.append('%s %s %s' % (link.p.is_closed(), link.transport.calls, link.con.calls))
    if not link.p.is_closed():
        # Can the connection still be used?
        try:
            task = asyncio.ensure_future(link.p.query('q', None))
            await turn()
            link.p.data_received(row_desc(('a', 25)) + complete('AGAIN') + READY)
            await turn()
            if task.done():
                lines.append('then %s' % task.result())
            else:
                lines.append('then waiting')
                task.cancel()
                await turn()
        except Exception as e:
            lines.append('then ' + describe(e))
    return [kind] + lines


async def main():
    for seed in range(first, first + count):
        lines = await one(seed)
        if not quiet:
            print(seed, ' | '.join(lines))


logged = lambda loop, context: None
loop = asyncio.new_event_loop()
loop.set_exception_handler(logged)
asyncio.set_event_loop(loop)
loop.run_until_complete(main())
print('done')
