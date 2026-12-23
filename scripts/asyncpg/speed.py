"""How long asyncpg takes for its own work: the server is in memory (internal/asyncpg/testdata/wire.py), so there is no socket and no database.

    PYTHONPATH=internal/asyncpg/testdata orochi scripts/asyncpg/speed.py

runs with CPython and the asyncpg of PyPI too. Each line is the best of five times, in microseconds for a row or a call.
"""
import asyncio
import datetime
import decimal
import struct
import time
import uuid

from wire import BOUND, CATALOG, READY, Link, NO_TIMEOUT, complete, data_row

ROWS = 10_000
i4 = lambda n: struct.pack('!i', n)
el = lambda b: i4(len(b)) + b
COLUMNS = {
    'int4': (23, i4(12345)), 'int8': (20, struct.pack('!q', 1 << 40)), 'float8': (701, struct.pack('!d', 1.5)), 'text': (25, b'some words of text'), 'bool': (16, b'\1'),
    'bytea': (17, bytes(20)), 'timestamp': (1114, struct.pack('!q', 10**15 + 123)), 'timestamptz': (1184, struct.pack('!q', 10**15 + 123)), 'date': (1082, i4(8000)), 'uuid': (2950, bytes(range(16))),
    'numeric': (1700, struct.pack('!hhHHhh', 2, 0, 0, 2, 12, 3400)), 'jsonb': (3802, b'\1{"a": 1}'), 'int4[]': (1007, i4(1) + i4(0) + i4(23) + i4(3) + i4(1) + el(i4(1)) * 3), 'inet': (869, bytes([2, 32, 0, 4, 1, 2, 3, 4])),
}
MIXED = ['int4', 'text', 'float8', 'timestamptz', 'bool', 'int8']
ARGUMENTS = {'int4': (23, 5), 'text': (25, 'some words of text'), 'float8': (701, 1.5), 'timestamptz': (1184, datetime.datetime(2024, 1, 2, tzinfo=datetime.timezone.utc)), 'numeric': (1700, decimal.Decimal('12.34')), 'uuid': (2950, uuid.UUID(int=5)), 'int4[]': (1007, [1, 2, 3])}


async def best(f, n, *args):
    times = []
    for _ in range(5):
        start = time.perf_counter()
        await f(*args)
        times.append(time.perf_counter() - start)
    return min(times) / n * 1e6


async def main():
    link = Link()
    link.connect()
    link.p.get_settings().register_data_types(CATALOG)
    p, loop = link.p, asyncio.get_running_loop()

    async def answer(state, args, data, times=1):
        transport = link.transport
        transport.writelines = lambda b: loop.call_soon(p.data_received, data)
        transport.write = lambda b: loop.call_soon(p.data_received, data)
        for _ in range(times):
            await p.bind_execute(state, args, '', 0, True, None)
        del transport.write, transport.writelines

    async def rows(name, columns):
        state = await link.prepare([], [('c%d' % i, COLUMNS[c][0]) for i, c in enumerate(columns)])
        data = BOUND + data_row(*[COLUMNS[c][1] for c in columns]) * ROWS + complete() + READY
        print('%-28s %8.3f' % (name, await best(answer, ROWS, state, (), data)))
    for name in COLUMNS:
        await rows('row of one ' + name, [name])
    await rows('row of six columns', MIXED)
    state = await link.prepare([23], [('c', 23)])
    print('%-28s %8.3f' % ('query of one row', await best(answer, 2000, state, (1,), BOUND + data_row(i4(1)) + complete() + READY, 2000)))

    async def many(state, args):
        link.transport.write = lambda b: None
        link.transport.writelines = lambda b: None
        task = asyncio.ensure_future(p.bind_execute_many(state, args, '', None, False))
        for _ in range(100):  # more turns than there are packets
            await asyncio.sleep(0)
        p.data_received((BOUND + complete()) * len(args) + READY)
        await task
        del link.transport.write, link.transport.writelines
    for name, (oid, value) in ARGUMENTS.items():
        state = await link.prepare([oid], [])
        print('%-28s %8.3f' % ('executemany of ' + name, await best(many, ROWS, state, [(value,)] * ROWS)))
    state = await link.prepare([], [('c%d' % i, COLUMNS[c][0]) for i, c in enumerate(MIXED)])
    records = await link.decode(state, *[[COLUMNS[c][1] for c in MIXED]] * ROWS)

    async def use():
        for r in records:
            r['c0'], r['c1'], r[2]

    async def dicts():
        for r in records:
            dict(r)
    print('%-28s %8.3f' % ('three items of a Record', await best(use, ROWS)))
    print('%-28s %8.3f' % ('dict(Record)', await best(dicts, ROWS)))


asyncio.run(main())
