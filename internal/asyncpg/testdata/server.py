# A server on 127.0.0.1 that answers a few queries in the binary format, for
# tests of asyncpg over a socket. It is no database: a query is a line
#
#     name [argument type ...] -> [column:type ...]
#
# whose name is one of the methods run_* below, or one of the commands that
# asyncpg sends itself.

import asyncio
import re
import struct

from wire import AUTH_OK, BOUND, CLOSED, NO_DATA, PARSED, complete, data_row, error, msg, param, params_desc, row_desc

TYPES = {'int4': 23, 'text': 25, 'int8': 20, 'float8': 701, 'bytea': 17, '_int4': 1007, 'mood': 20001}


class Failure(Exception):
    pass


class Server:
    def __init__(self, scram=None, parameters=(), introspect=()):
        self.scram = scram
        self.parameters = {'server_version': '17.2', 'client_encoding': 'UTF8', **dict(parameters)}
        self.introspect = introspect
        self.log = []
        self.sessions = {}
        self.pids = 100
        self.sleeping = 0

    async def __aenter__(self):
        self.server = await asyncio.start_server(self.serve, '127.0.0.1', 0)
        self.port = self.server.sockets[0].getsockname()[1]
        return self

    async def __aexit__(self, *exc):
        self.server.close()
        for s in list(self.sessions.values()):
            s.writer.close()
        for _ in range(100):
            if not self.sessions:
                break
            await asyncio.sleep(0.01)

    async def serve(self, reader, writer):
        s = Session(self, reader, writer)
        try:
            await s.run()
        except (asyncio.IncompleteReadError, ConnectionError):
            pass
        except asyncio.CancelledError:
            pass
        finally:
            self.sessions.pop(s.pid, None)
            writer.close()


class Session:
    def __init__(self, server, reader, writer):
        self.server, self.reader, self.writer = server, reader, writer
        self.pid = None
        self.status = b'I'
        self.cancelled = asyncio.Event()
        self.statements, self.portals = {}, {}
        self.skipping = False
        self.copied = b''

    async def message(self):
        head = await self.reader.readexactly(5)
        return head[:1], await self.reader.readexactly(struct.unpack('!i', head[1:])[0] - 4)

    def write(self, *messages):
        self.writer.write(b''.join(messages))

    async def run(self):
        server = self.server
        while True:
            size = struct.unpack('!i', await self.reader.readexactly(4))[0]
            body = await self.reader.readexactly(size - 4)
            code = struct.unpack('!i', body[:4])[0]
            if code == 80877103:
                self.write(b'N')
                continue
            if code == 80877102:
                pid, secret = struct.unpack('!ii', body[4:])
                server.log.append('cancel %s' % (secret == pid * 3))
                if pid in server.sessions:
                    server.sessions[pid].cancelled.set()
                return
            break
        words = body[4:].split(b'\0')
        server.log.append('start %s' % {k.decode(): v.decode() for k, v in zip(words[::2], words[1::2]) if k})
        if server.scram is not None:
            self.write(msg(b'R', struct.pack('!i', 10) + b'SCRAM-SHA-256\0\0'))
            exchange = server.scram((b'p' + b'    ' + (await self.message())[1]))
            self.write(msg(b'R', struct.pack('!i', 11) + next(exchange)[2]))
            next(exchange)
            ok, _, last = exchange.send(b'p    ' + (await self.message())[1])
            if not ok:
                self.write(error('28P01', 'password authentication failed for user "me"', 'FATAL'))
                await self.writer.drain()
                return
            self.write(msg(b'R', struct.pack('!i', 12) + last))
        server.pids += 1
        self.pid = server.pids
        server.sessions[self.pid] = self
        self.write(AUTH_OK, *[param(k, v) for k, v in server.parameters.items()], msg(b'K', struct.pack('!ii', self.pid, self.pid * 3)), msg(b'Z', b'I'))
        while True:
            kind, data = await self.message()
            if kind == b'X':
                server.log.append('terminate')
                return
            try:
                await self.command(kind, data)
            except Failure as e:
                self.write(error(*e.args))
                if self.status == b'T':
                    self.status = b'E'
                if kind == b'Q':
                    self.write(msg(b'Z', self.status))
                else:
                    self.skipping = True
            await self.writer.drain()

    async def command(self, kind, data):
        if kind == b'S':
            self.skipping = False
            self.write(msg(b'Z', self.status))
        elif self.skipping or kind == b'H':
            pass
        elif kind == b'Q':
            query = data[:-1].decode()
            self.server.log.append('query ' + query)
            for part in query.split(';'):
                if part.strip():
                    await self.simple(part.strip())
            self.write(msg(b'Z', self.status))
        elif kind == b'P':
            name, query = data.split(b'\0')[:2]
            query = query.decode()
            self.server.log.append('parse %s %s' % (re.sub(rb'[0-9a-f]+', b'N', name), 'introspection' if 'typeinfo_tree' in query else ' '.join(query.split())))
            self.statements[name] = self.parse(query)
            self.write(PARSED)
        elif kind == b'D':
            if data[:1] == b'S':
                _, params, cols = self.statements[data[1:-1]]
                self.write(params_desc(*params), row_desc(*cols) if cols else NO_DATA)
        elif kind == b'B':
            portal, name, rest = data.split(b'\0', 2)
            n = struct.unpack('!h', rest[:2])[0]
            pos = 2 + 2 * n
            n = struct.unpack('!h', rest[pos:pos + 2])[0]
            pos += 2
            args = []
            for _ in range(n):
                size = struct.unpack('!i', rest[pos:pos + 4])[0]
                pos += 4
                args.append(None if size < 0 else rest[pos:pos + size])
                pos += max(size, 0)
            self.portals[portal] = [name, args, None]
            self.write(BOUND)
        elif kind == b'E':
            portal, rest = data.split(b'\0', 1)
            limit = struct.unpack('!i', rest)[0]
            entry = self.portals[portal]
            name, _, cols = self.statements[entry[0]]
            if entry[2] is None:
                entry[2] = [r[:len(cols)] for r in await self.rows(name, entry[1])]
            rows = entry[2]
            if limit and len(rows) >= limit:
                self.write(*[data_row(*r) for r in rows[:limit]], msg(b's'))
                entry[2] = rows[limit:]
            else:
                self.write(*[data_row(*r) for r in rows], complete('SELECT %d' % len(rows)))
                entry[2] = []
        elif kind == b'C':
            (self.statements if data[:1] == b'S' else self.portals).pop(data[1:-1], None)
            self.server.log.append('close ' + data[:1].decode())
            self.write(CLOSED)
        elif kind in (b'd', b'c', b'f'):
            pass  # the rest of a COPY that failed
        else:
            raise Failure('08P01', 'unknown message %r' % kind)

    def parse(self, query):
        if 'typeinfo_tree' in query:
            cols = [('oid', 26), ('ns', 25), ('name', 25), ('kind', 18), ('basetype', 26), ('elemtype', 26), ('elemdelim', 18), ('range_subtype', 26), ('attrtypoids', 1028), ('attrnames', 1009), ('depth', 23), ('basetype_name', 25), ('elemtype_name', 25), ('range_subtype_name', 25)]
            return 'introspect', [1028], cols
        if "current_setting('jit')" in query:
            return 'jit', [], [('cur', 25), ('new', 25)]
        if "set_config('jit', $1" in query:
            return 'echo', [25], [('set_config', 25)]
        if query.startswith('SELECT "n", "t" FROM "t"'):
            return 'SELECT', [], [('n', 23), ('t', 25)]
        head, _, cols = query.partition('->')
        name, *params = head.split()
        if name == 'missing':
            raise Failure('42P01', 'relation "missing" does not exist')
        if not hasattr(self, 'run_' + name) and name not in ('BEGIN', 'COMMIT', 'ROLLBACK', 'SAVEPOINT'):
            return name, [], []
        return name, [TYPES[p] for p in params if p in TYPES], [(c.split(':')[0], TYPES[c.split(':')[1]]) for c in cols.split()]

    async def simple(self, query):
        word = query.split()[0]
        if word == 'COPY':
            if 'STDIN' in query:
                self.write(msg(b'G', b'\0\0\0'))
                await self.writer.drain()
                self.copied = b''
                while True:
                    kind, data = await self.message()
                    if kind == b'd':
                        self.copied += data
                    elif kind == b'f':
                        raise Failure('57014', 'COPY from stdin failed: ' + data[:-1].decode())
                    elif kind == b'c':
                        break
                self.write(complete('COPY %d' % self.copied.count(b'\n')))
            else:
                self.write(msg(b'H', b'\0\0\0'), *[msg(b'd', b'%d\n' % n) for n in range(5)], msg(b'c'), complete('COPY 5'))
        elif word in ('BEGIN', 'COMMIT', 'ROLLBACK'):
            if 'TO' not in query:
                if word == 'COMMIT' and self.status == b'E':
                    word = 'ROLLBACK'
                self.status = b'T' if word == 'BEGIN' else b'I'
            elif self.status == b'E':
                self.status = b'T'
            self.write(complete(word))
        elif word == 'missing':
            raise Failure('42P01', 'relation "missing" does not exist')
        elif word == 'notify':
            self.write(msg(b'A', struct.pack('!i', self.pid) + b'channel\0' + query[7:].encode() + b'\0'), complete('NOTIFY'))
        elif word == 'notice':
            self.write(msg(b'N', b'SNOTICE\0VNOTICE\0C00000\0Mcareful\0\0'), complete('DO'))
        elif word == 'sleep':
            await self.run_sleep([])
            self.write(complete('SLEEP'))
        elif word == 'short':
            self.write(msg(b'C'))  # without the text that it must have
        elif word == 'die':
            self.write(error('57P01', 'terminating connection due to administrator command', 'FATAL'))
            await self.writer.drain()
            self.writer.close()
        else:
            self.write(complete(word))

    async def rows(self, name, args):
        if self.status == b'E':
            raise Failure('25P02', 'current transaction is aborted')
        run = getattr(self, 'run_' + name, None)
        return await run(args) if run else []

    async def run_echo(self, args): return [args]

    async def run_count(self, args):
        return [[struct.pack('!i', n), b'row %d' % n] for n in range(struct.unpack('!i', args[0])[0])]

    async def run_fail(self, args): raise Failure('22012', 'division by zero')

    async def run_sleep(self, args):
        self.cancelled.clear()
        self.server.sleeping += 1
        try:
            await asyncio.wait_for(self.cancelled.wait(), 5)
        except asyncio.TimeoutError:
            return []
        self.server.log.append('canceled')
        raise Failure('57014', 'canceling statement due to user request')

    async def run_jit(self, args): return [[b'on', b'off']]

    async def run_introspect(self, args):
        known = {
            20001: [b'public', b'mood', b'e', None, None, b',', None, None, None, struct.pack('!i', 0), None, None, None],
            1007: [b'pg_catalog', b'_int4', b'b', None, struct.pack('!i', 23), b',', None, None, None, struct.pack('!i', 0), None, b'int4', None],
        }
        # A one-dimensional array of oids.
        oids = [struct.unpack('!i', args[0][at:at + 4])[0] for at in range(24, len(args[0]), 8)]
        return [[struct.pack('!i', oid), *known[oid]] for oid in oids]
