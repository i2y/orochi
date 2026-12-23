# A PostgreSQL connection in memory for the programs of this directory: the
# test is the server, and sees every byte that asyncpg writes.

import asyncio
import base64
import hashlib
import hmac
import random
import re
import struct
import sys
import types
import zlib

import asyncpg
from asyncpg.protocol import protocol

NO_TIMEOUT = protocol.NO_TIMEOUT

# With the argument guard a program names each case on stderr before it runs,
# and ends after one that took the process past 500 MB: the original makes room
# for any count that a message announces. The counts and lengths of the made-up
# data here are 1,000 at most.
GUARD = 'guard' in sys.argv


def check_memory():
    import os
    import resource
    used = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
    if used > 500 * (1 << 20 if sys.platform == 'darwin' else 1 << 10):
        print('guard: %d after the case above' % used, file=sys.stderr, flush=True)
        os._exit(99)


def case(*what):
    if GUARD:
        check_memory()
        print('case', *[ascii(w)[:200] for w in what], file=sys.stderr, flush=True)


_print = print


def print(*args, **kw):
    # The addresses of objects are not shown.
    _print(*[no_address(a if isinstance(a, str) else str(a)) for a in args], **kw)


def msg(kind, data=b''):
    return kind + struct.pack('!i', len(data) + 4) + data


def zstr(s):
    return s.encode() + b'\0'


AUTH_OK = msg(b'R', struct.pack('!i', 0))
READY = msg(b'Z', b'I')
KEY = msg(b'K', struct.pack('!ii', 4242, 777))
PARSED, BOUND, CLOSED = msg(b'1'), msg(b'2'), msg(b'3')
NO_DATA = msg(b'n')


def param(name, value):
    return msg(b'S', zstr(name) + zstr(value))


def params_desc(*oids):
    return msg(b't', struct.pack('!h', len(oids)) + b''.join(struct.pack('!I', o) for o in oids))


def row_desc(*cols):
    out = struct.pack('!h', len(cols))
    for name, oid in cols:
        out += zstr(name) + struct.pack('!IhIhih', 0, 0, oid, -1, -1, 0)
    return msg(b'T', out)


def field(v):
    return struct.pack('!i', -1) if v is None else struct.pack('!i', len(v)) + v


def data_row(*values):
    return msg(b'D', struct.pack('!h', len(values)) + b''.join(map(field, values)))


def complete(tag='SELECT 1'):
    return msg(b'C', zstr(tag))


def error(code='22000', message='bad', severity='ERROR', **more):
    fields = {'S': severity, 'V': severity, 'C': code, 'M': message, **more}
    return msg(b'E', b''.join(k.encode() + zstr(v) for k, v in fields.items()) + b'\0')


class Transport:
    def __init__(self):
        self.out = []
        self.calls = []

    def write(self, data):
        self.out.append(bytes(data))

    def writelines(self, buffers):
        self.calls.append('writelines %d' % len(buffers))
        self.out.extend(map(bytes, buffers))

    def get_extra_info(self, name):
        return None

    def abort(self):
        self.calls.append('abort')

    def close(self):
        self.calls.append('close')

    def pause_reading(self):
        self.calls.append('pause_reading')

    def resume_reading(self):
        self.calls.append('resume_reading')

    def take(self):
        out = b''.join(self.out)
        self.out.clear()
        return out


class Connection:
    # What the protocol calls of asyncpg.connection.Connection.
    def __init__(self, timeout=None):
        self._config = types.SimpleNamespace(command_timeout=timeout)
        self.calls = []
        self.cancels = []

    def _cancel_current_command(self, sent, waiter):
        self.calls.append('cancel')
        self.cancels.append((sent, waiter))

    def terminate(self):
        self.calls.append('terminate')
        self.protocol.abort()

    def _cleanup(self):
        self.calls.append('cleanup')

    def _process_log_message(self, fields, last_query):
        self.calls.append(('notice', fields, last_query))

    def _process_notification(self, pid, channel, payload):
        self.calls.append(('notification', pid, channel, payload))


class Link:
    # A protocol, its transport and its connection.
    def __init__(self, record_class=asyncpg.Record, timeout=None, **con_params):
        self.loop = asyncio.get_running_loop()
        self.connected = self.loop.create_future()
        names = dict(user='me', password='secret', database='db', server_settings=None,
                     krbsrvname=None, gsslib='gssapi')
        names.update(con_params)
        self.transport = Transport()
        self.con = Connection(timeout)
        self.record_class = record_class
        self.p = protocol.Protocol(('127.0.0.1', 5432), self.connected, types.SimpleNamespace(**names),
                                   record_class, self.loop)
        self.con.protocol = self.p
        self.p.set_connection(self.con)

    def start(self):
        self.p.connection_made(self.transport)
        return self.transport.take()

    def feed(self, *messages):
        self.p.data_received(b''.join(messages))

    def connect(self, *more):
        self.start()
        self.feed(AUTH_OK, param('server_version', '17.2'), param('client_encoding', 'UTF8'), KEY, *more, READY)
        assert self.connected.result() is True

    async def run(self, coro, *replies):
        # Starts coro, gives it the replies and returns its result and what it
        # wrote before.
        case(getattr(coro, '__qualname__', '?'), replies)
        task = self.loop.create_task(coro)
        await turn()
        sent = self.transport.take()
        for r in replies:
            if task.done():
                break
            self.feed(r)
            await turn()
        try:
            return await asyncio.wait_for(task, 10), sent
        finally:
            if GUARD:
                check_memory()

    async def prepare(self, param_oids=(), cols=(), name='', **kw):
        kw.setdefault('record_class', self.record_class)
        state, _ = await self.run(
            self.p.prepare(name, 'SELECT', NO_TIMEOUT, **kw),
            PARSED + params_desc(*param_oids) + (row_desc(*cols) if cols else NO_DATA))
        state._init_codecs()
        return state

    async def encode(self, state, *args):
        # The parameters of the Bind message.
        if GUARD:
            case('encode', state._get_parameters(), type(args[0]) if args else None)
        _, sent = await self.run(self.p.bind_execute(state, args, '', 0, False, NO_TIMEOUT),
                                 BOUND + complete() + READY)
        return parameters(sent)

    async def decode(self, state, *rows):
        result, _ = await self.run(self.p.bind_execute(state, (), '', 0, False, NO_TIMEOUT),
                                   BOUND + b''.join(data_row(*r) for r in rows) + complete() + READY)
        return result


async def turn():
    for _ in range(3):
        await asyncio.sleep(0)


def parameters(sent):
    assert sent[:1] == b'B', sent
    size = struct.unpack('!i', sent[1:5])[0]
    body = sent[5:size + 1]
    assert body[:2] == b'\0\0', body  # no portal, no statement
    n = struct.unpack('!h', body[2:4])[0]
    formats = struct.unpack('!%dh' % n, body[4:4 + 2 * n])
    pos = 4 + 2 * n
    n = struct.unpack('!h', body[pos:pos + 2])[0]
    pos += 2
    values = []
    for _ in range(n):
        size = struct.unpack('!i', body[pos:pos + 4])[0]
        pos += 4
        if size < 0:
            values.append(None)
        else:
            values.append(body[pos:pos + size])
            pos += size
    return list(zip(formats, values))


def show(v):
    if isinstance(v, float):
        return repr(v)
    if type(v) in (list, tuple):
        a, b = '[]' if type(v) is list else '()'
        return a + ', '.join(map(show, v)) + b
    if type(v).__module__ == 'builtins':
        return ascii(v)
    return type(v).__name__ + ' ' + ascii(v)


def no_address(text):
    # Nor what the original finds behind the end of its table for a large oid.
    text = re.sub(r'(<Codec oid=[0-9]{5,} elem_oid=[0-9NA]+) core=[01]', r'\1', text)
    return re.sub(r'\bat 0x[0-9a-f]+', 'at 0x', text)


def message(e):
    # The errors of datetime have other words in each version of Python.
    text = str(e)
    if isinstance(e, (ValueError, OverflowError)):
        text = re.sub(r'(hour must be in|offset must be|signed integer is|Python int too large to convert to C int$).*', 'datetime: out of range', text)
        text = re.sub(r'^year .*(must be|out of range).*', 'datetime: out of range', text)
    return text


def describe(e, short=False):
    # An exception with what it comes from. In the short form a value that ends
    # too early gives one text: orochi refuses a count that cannot be true, the
    # original finds out at the first item that is not there.
    text = '%s: %s' % (type(e).__name__, ascii(message(e)))
    if short:
        text = re.sub('insufficient data in buffer: .*', 'insufficient data', text)
    for name in ('hint', 'detail', 'schema_name', 'data_type_name', 'position'):
        if isinstance(e, asyncpg.PostgresError) or name in ('hint', 'detail'):
            if getattr(e, name, None) is not None:
                text += ' %s=%s' % (name, ascii(getattr(e, name)))
    if e.__cause__ is not None:
        text += ' <- ' + describe(e.__cause__)
    elif e.__context__ is not None and not e.__suppress_context__:
        text += ' (in ' + describe(e.__context__) + ')'
    return text


FULL = 'full' in sys.argv


def typ(oid, name, kind, **kw):
    out = dict(oid=oid, ns='public', name=name, kind=kind, basetype=None, elemtype=None, elemdelim=',', range_subtype=None, attrtypoids=None, attrnames=None,
               depth=0, basetype_name=None, elemtype_name=None, range_subtype_name=None)
    out.update(kw)
    return out


CATALOG = []
# Types of PostgreSQL that asyncpg asks the server about.
for oid, name, sub in ((3904, 'int4range', 23), (3906, 'numrange', 1700), (3912, 'daterange', 1082), (3908, 'tsrange', 1114)):
    CATALOG.append(typ(oid, name, b'r', ns='pg_catalog', range_subtype=sub))
CATALOG.append(typ(4451, 'int4multirange', b'm', ns='pg_catalog', range_subtype=23))
for oid, name, elem in ((1007, '_int4', 23), (1022, '_float8', 701), (1231, '_numeric', 1700), (199, '_json', 114), (1001, '_bytea', 17), (1115, '_timestamp', 1114),
                        (2287, '_record', 2249), (1041, '_inet', 869), (1014, '_bpchar', 1042), (2951, '_uuid', 2950), (1015, '_varchar', 1043), (1005, '_int2', 21), (3905, '_int4range', 3904), (6150, '_int4multirange', 4451)):
    CATALOG.append(typ(oid, name, b'b', ns='pg_catalog', elemtype=elem))


class Group:
    # Lines whose checksum is printed, or all of them with the argument full.
    def __init__(self, name):
        self.name, self.lines = name, []

    def __enter__(self):
        return self

    def add(self, line):
        self.lines.append(no_address(line))

    def __exit__(self, *exc):
        if exc[0] is None:
            if FULL:
                for line in self.lines:
                    print(self.name, line)
            print(self.name, len(self.lines), '%08x' % zlib.crc32('\n'.join(self.lines).encode()))


def rng(name):
    return random.Random(name)


def scram_server(first, password=b'secret', wrong=False, iterations=b'4096', salt=b'salt'):
    # The answers of a server to the messages of SCRAM-SHA-256.
    assert first[:1] == b'p'
    name, rest = first[5:].split(b'\0', 1)
    client_first = rest[4:]
    bare = client_first.split(b',,', 1)[1]
    nonce = bare.split(b'r=')[1] + b'server'
    server_first = b'r=' + nonce + b',s=' + base64.b64encode(salt) + b',i=' + iterations
    yield name, client_first[:3], server_first
    final = yield
    final = final[5:]
    without = final.rsplit(b',p=', 1)[0]
    proof = base64.b64decode(final.rsplit(b',p=', 1)[1])
    salted = hashlib.pbkdf2_hmac('sha256', password, salt, int(iterations))
    message = b','.join([bare, server_first, without])
    stored = hashlib.sha256(hmac.digest(salted, b'Client Key', 'sha256')).digest()
    key = bytes(a ^ b for a, b in zip(proof, hmac.digest(stored, message, 'sha256')))
    signature = hmac.digest(hmac.digest(salted, b'Server Key', 'sha256'), message, 'sha256')
    if wrong:
        signature = bytes(32)
    yield hashlib.sha256(key).digest() == stored, without[:7], b'v=' + base64.b64encode(signature)
