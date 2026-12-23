"""A small server that speaks the frontend/backend protocol of PostgreSQL (version 3.0, text format), for tests of clients. It is no database: SQLite answers the queries.

    with Server(password='secret', method='scram') as server:
        connection = pg8000.dbapi.connect('app', host='127.0.0.1', port=server.port, password='secret')

It speaks the parts that a client sees: the start with passwords in clear text, with MD5 or SCRAM-SHA-256 (whose server half is scramp's), TLS, a Unix socket,
simple and extended queries, COPY, notices, notifications, errors, the states of a transaction, and broken connections. Every message that a client sends is in
server.log. A thread serves each connection; the server listens on 127.0.0.1 only, on a port that the system chooses.
"""
import hashlib
import itertools
import re
import socket
import sqlite3
import ssl
import struct
import threading

from mysqlserver import statements

BOOL, BYTEA, NAME, INT8, INT2, INT4, TEXT, OID, JSON, FLOAT4, FLOAT8, UNKNOWN = 16, 17, 19, 20, 21, 23, 25, 26, 114, 700, 701, 705
BPCHAR, VARCHAR, DATE, TIME, TIMESTAMP, TIMESTAMPTZ, INTERVAL, NUMERIC, UUID, JSONB = 1042, 1043, 1082, 1083, 1114, 1184, 1186, 1700, 2950, 3802
DECLARED = [('BIGINT', INT8), ('BIGSERIAL', INT8), ('SMALLINT', INT2), ('INT', INT4), ('SERIAL', INT4), ('BOOL', BOOL), ('BYTEA', BYTEA), ('TIMESTAMP WITH TIME', TIMESTAMPTZ), ('TIMESTAMPTZ', TIMESTAMPTZ), ('TIMESTAMP', TIMESTAMP), ('DATE', DATE),
            ('TIME', TIME), ('INTERVAL', INTERVAL), ('NUMERIC', NUMERIC), ('DECIMAL', NUMERIC), ('REAL', FLOAT4), ('FLOAT', FLOAT8), ('DOUBLE', FLOAT8), ('UUID', UUID), ('JSONB', JSONB), ('JSON', JSON), ('VARCHAR', VARCHAR), ('CHAR', BPCHAR), ('TEXT', TEXT)]


class Error(Exception):
    def __init__(self, code, message, severity='ERROR', **more):
        super().__init__(code, message)
        self.fields = {'S': severity, 'V': severity, 'C': code, 'M': message} | more

    def data(self):
        return b''.join(k.encode() + v.encode() + b'\0' for k, v in self.fields.items()) + b'\0'


class Rows:
    """A result: columns as pairs of a name and the OID of a type, rows of str or None, and the tag at the end. before is sent first: messages as (code, data)."""

    def __init__(self, columns, rows, tag=None, before=()):
        self.columns, self.rows, self.tag, self.before = columns, rows, tag or f'SELECT {len(rows)}', before


class Done:
    def __init__(self, tag, before=()):
        self.columns, self.rows, self.tag, self.before = None, [], tag, before


class CopyIn:
    columns, before, binary = None, (), 0


class CopyOut:
    columns, before = None, ()

    def __init__(self, pieces, binary=0):
        self.pieces, self.binary = pieces, binary


class Broken(Exception):
    def __init__(self, data=b''):
        super().__init__()
        self.data = data


TOKEN = re.compile(r"""(?P<text>[eE]?'(?:[^']|'')*')|(?P<name>"(?:[^"]|"")*")|(?P<dollar>\$(\w*)\$.*?\$\4\$)|(?P<parameter>\$(\d+))""", re.S)
TYPE = r'((?:TIMESTAMP|TIME)(?:\(\d+\))? WITH(?:OUT)? TIME ZONE|DOUBLE PRECISION|[a-zA-Z_][\w.]*(?:\(\d+(?:, ?\d+)?\))?)'
CASTS = {BOOL: 'pg_bool({})', INT2: 'CAST({} AS INTEGER)', INT4: 'CAST({} AS INTEGER)', INT8: 'CAST({} AS INTEGER)', FLOAT4: 'CAST({} AS REAL)', FLOAT8: 'CAST({} AS REAL)', NUMERIC: 'CAST({} AS NUMERIC)', TEXT: 'CAST({} AS TEXT)', VARCHAR: 'CAST({} AS TEXT)'}
CONVERSIONS = [
    (r'\bpg_catalog\.', ''), (r'\bBIGSERIAL\b|\bSMALLSERIAL\b|\bSERIAL\b', 'INTEGER'), (r'\bILIKE\b', 'LIKE'), (r'\bnow\(\)', "'2026-01-02 03:04:05'"), (r'\s+FOR (NO KEY )?UPDATE\b.*$', ''), (r'\bTRUE\b', '1'), (r'\bFALSE\b', '0'),
    (r'\bIS NOT DISTINCT FROM\b', 'IS'), (r'\bIS DISTINCT FROM\b', 'IS NOT'), (r'^\s*TRUNCATE (TABLE )?', 'DELETE FROM '), (r'\s+(CASCADE|RESTRICT)\s*$', ''),
]


def type_of(declared):
    declared = declared.upper()
    return next((oid for prefix, oid in DECLARED if declared.startswith(prefix)), None)


def translate(query):
    """The query for SQLite: literals first, so that nothing changes inside them, then the casts."""
    kept = []

    def keep(m):
        if m['parameter']:
            kept.append('?' + m[6])
        elif m['dollar']:
            tag = len(m[4]) + 2
            kept.append("'" + m['dollar'][tag:-tag].replace("'", "''") + "'")
        elif m['text'] and m['text'][0] in 'eE':
            kept.append(re.sub(r'\\(.)', lambda e: {'n': '\n', 't': '\t', "'": "''"}.get(e.group(1), e.group(1)), m['text'][1:]))
        else:
            kept.append(m.group())
        return f'\0{len(kept) - 1}\0'

    def cast(m):
        return CASTS.get(type_of(m.group(2)), '{}').format(m.group(1))

    query = TOKEN.sub(keep, query)
    query = re.sub(r'(\0\d+\0|\b[\w.]+(?:\([^()]*\))?|\([^()]*\))::' + TYPE + r'(?:\[\])*', cast, query)
    # SQLite has no names of columns after the name of a table expression.
    query = re.sub(r'\(VALUES (.*?)\) AS (\w+)\s?\(([\w, ]+)\)', lambda m: '(SELECT ' + ', '.join(f'NULL AS {n.strip()}' for n in m[3].split(',')) + f' WHERE 0 UNION ALL VALUES {m[1]}) AS {m[2]}', query, flags=re.S)
    for pattern, new in CONVERSIONS:
        query = re.sub(pattern, new, query, flags=re.I | re.S)
    return re.sub('\0(\\d+)\0', lambda m: kept[int(m.group(1))], query)


def value(text):
    """What SQLite gets for a parameter."""
    if text is None:
        return None
    if re.fullmatch(r'-?[1-9]\d{0,17}|0', text):
        return int(text)
    if text.startswith('\\x') and re.fullmatch(r'(?:[0-9a-f]{2})*', text[2:]):
        return bytes.fromhex(text[2:])
    return text


def written(v, oid):
    """A value of SQLite as the text that PostgreSQL sends."""
    if v is None:
        return None
    if oid == BOOL:
        return 't' if v in (1, 'true') else 'f'
    if isinstance(v, bytes):
        return '\\x' + v.hex()
    if oid in (TIMESTAMP, TIMESTAMPTZ):
        return str(v).replace('T', ' ')
    if isinstance(v, float):
        return repr(v).removesuffix('.0')
    return str(v)


class Session:
    """One connection."""

    def __init__(self, server, sock, number):
        self.server, self.sock, self.number = server, sock, number
        self.file = None
        self.out = []
        self.db = None
        self.failed = False
        self.skipping = False
        self.statements, self.portals, self.cursors = {}, {}, {}

    # Messages.
    def exactly(self, n):
        data = b''
        if self.file is not None:
            data = self.file.read(n)
        else:
            while len(data) < n and (piece := self.sock.recv(n - len(data))):
                data += piece
        if len(data) < n:
            raise EOFError
        return data

    def read(self):
        code, size = struct.unpack('!ci', self.exactly(5))
        return code, self.exactly(size - 4)

    def write(self, code, data=b''):
        self.out.append(code + struct.pack('!i', len(data) + 4) + data)

    def flush(self):
        out, self.out = self.out, []
        self.sock.sendall(b''.join(out))

    def log(self, *what):
        self.server.log.append((self.number, *what))

    def ready(self):
        self.write(b'Z', b'E' if self.failed else b'T' if self.db is not None and self.db.in_transaction else b'I')
        self.flush()

    # The start of a connection.
    def start(self):
        s = self.server
        size, code = struct.unpack('!ii', self.exactly(8))
        if code == 80877103:
            self.log('tls')
            self.sock.sendall(b'S' if s.context else b'N')
            if s.context:
                self.sock = s.context.wrap_socket(self.sock, server_side=True)
            size, code = struct.unpack('!ii', self.exactly(8))
        self.file = self.sock.makefile('rb')
        words = self.exactly(size - 8).split(b'\0')
        options = dict(zip(words[::2], words[1::2]))
        options.pop(b'', None)
        self.user = options[b'user'].decode()
        self.log('start', code >> 16, options)
        self.authenticate()
        self.write(b'R', struct.pack('!i', 0))
        for name, text in s.parameters.items():
            self.write(b'S', name.encode() + b'\0' + text.encode() + b'\0')
        self.write(b'K', struct.pack('!ii', self.number, 12345))
        self.ready()

    def ask(self, code, data=b''):
        self.write(b'R', struct.pack('!i', code) + data)
        self.flush()
        kind, answer = self.read()
        if kind != b'p':
            raise EOFError
        return answer

    def authenticate(self):
        s = self.server
        denied = Error('28P01', f'password authentication failed for user "{self.user}"', 'FATAL')
        if s.method == 'password':
            answer = self.ask(3)
            self.log('password', answer)
            right = answer == s.password.encode() + b'\0'
        elif s.method == 'md5':
            answer = self.ask(5, b'salt')
            self.log('md5', answer)
            right = answer == b'md5' + hashlib.md5(hashlib.md5((s.password + self.user).encode()).hexdigest().encode() + b'salt').hexdigest().encode() + b'\0'
        elif s.method == 'scram':
            right = self.scram()
        elif isinstance(s.method, int):
            self.ask(s.method)
            right = False
        else:
            right = True
        if not right:
            raise denied

    def scram(self):
        import scramp
        s = self.server
        names = ['SCRAM-SHA-256']
        binding = None
        if s.context:
            names.insert(0, 'SCRAM-SHA-256-PLUS')
            binding = ('tls-server-end-point', s.certificate_text)
        name, answer = self.ask(10, b''.join(n.encode() + b'\0' for n in names) + b'\0').split(b'\0', 1)
        self.log('scram', name, answer[4:].decode().partition(',r=')[0])
        mechanism = scramp.ScramMechanism(name.decode())
        information = mechanism.make_auth_info(s.password, salt=b'sixteen bytes...')
        half = mechanism.make_server(lambda user: information, channel_binding=binding)
        try:
            half.set_client_first(answer[4:].decode())
            half.set_client_final(self.ask(11, half.get_server_first().encode()).decode())
        except scramp.ScramException as e:
            self.log('scram failed', str(e))
            return False
        self.write(b'R', struct.pack('!i', 12) + half.get_server_final().encode())
        return True

    # Commands.
    def run(self):
        try:
            self.start()
            while True:
                code, data = self.read()
                if code == b'X':
                    self.server.ends.append((self.number, 'end'))
                    return
                if code == b'Q':
                    self.simple(data[:-1].decode(self.server.encoding, 'surrogateescape'))
                elif code == b'S':
                    self.skipping = False
                    self.log('sync')
                    self.ready()
                elif code == b'H':
                    self.flush()
                elif not self.skipping:
                    try:
                        self.extended(code, data)
                    except Error as e:
                        self.fail(e)
                        self.skipping = True
        except Error as e:
            self.write(b'E', e.data())
            self.flush()
        except Broken as e:
            self.flush()
            self.sock.sendall(e.data)
            # An end in one direction only: what the client still sends is read, so that it always sees the end and never a reset.
            self.sock.shutdown(socket.SHUT_WR)
            while self.sock.recv(65536):
                pass
        except EOFError:
            self.server.ends.append((self.number, 'gone'))
        except (OSError, ValueError) as e:
            self.server.ends.append((self.number, 'lost', type(e).__name__))
        finally:
            if self.db is not None:
                self.db.close()
            if self.file is not None:
                self.file.close()
            self.sock.close()

    def fail(self, e):
        if self.db is not None and self.db.in_transaction:
            self.failed = True
        self.write(b'E', e.data())

    def simple(self, query):
        self.log('query', query if len(query) < 2000 else (len(query), hashlib.sha256(query.encode()).hexdigest()))
        parts = list(statements(query))
        if not parts:
            self.write(b'I')
        try:
            for part in parts:
                result = self.answer(part, ())
                self.describe(result)
                self.send(result)
        except Error as e:
            self.fail(e)
        self.ready()

    def extended(self, code, data):
        if code == b'P':
            name, query, rest = data.split(b'\0', 2)
            count = struct.unpack_from('!H', rest)[0]
            oids = struct.unpack_from(f'!{count}i', rest, 2)
            query = query.decode(self.server.encoding)
            self.log('parse', name, query if len(query) < 2000 else len(query), oids)
            self.check(query)
            self.statements[name] = query
            self.write(b'1')
        elif code == b'D':
            self.log('describe', data)
            if data[:1] == b'S':
                query = self.statements[data[1:-1]]
                count = max([int(n) for n in re.findall(r'\$(\d+)', query)], default=0)
                self.write(b't', struct.pack('!H', count) + struct.pack('!i', TEXT) * count)
                columns = self.columns(query, count)
            else:
                query, values = self.portals[data[1:-1]]
                columns = self.columns(query, len(values))
            self.describe(Rows(columns, []) if columns else Done(''), True)
        elif code == b'B':
            portal, name, rest = data.split(b'\0', 2)
            formats = struct.unpack_from('!H', rest)[0]
            at = 2 + 2 * formats
            count = struct.unpack_from('!H', rest, at)[0]
            at += 2
            values = []
            for _ in range(count):
                size = struct.unpack_from('!i', rest, at)[0]
                at += 4
                values.append(None if size < 0 else rest[at:at + size].decode(self.server.encoding))
                at += max(size, 0)
            self.log('bind', portal, name, values if len(rest) < 2000 else (len(rest), hashlib.sha256(rest).hexdigest()))
            if name not in self.statements:
                raise Error('26000', f'prepared statement "{name.decode()}" does not exist')
            query = self.statements[name]
            needed = max([int(n) for n in re.findall(r'\$(\d+)', query)], default=0)
            if needed != count:
                raise Error('08P01', f'bind message supplies {count} parameters, but prepared statement "{name.decode()}" requires {needed}')
            self.portals[portal] = query, values
            self.write(b'2')
        elif code == b'E':
            portal = data[:data.index(b'\0')]
            query, values = self.portals[portal]
            self.log('execute', portal)
            self.send(self.answer(query, values))
        elif code == b'C':
            self.log('close', data)
            self.statements.pop(data[1:-1], None)
            self.write(b'3')
        else:
            self.log('message', code, data)
            raise Error('08P01', f'invalid frontend message type {code[0]}', 'FATAL')

    def describe(self, result, always=False):
        for code, data in result.before:
            self.write(code, data)
        if result.columns is None:
            if always:
                self.write(b'n')
            return
        data = [struct.pack('!H', len(result.columns))]
        for i, (name, oid) in enumerate(result.columns):
            size = {BOOL: 1, INT2: 2, INT4: 4, INT8: 8, FLOAT4: 4, FLOAT8: 8, DATE: 4, TIMESTAMP: 8, TIMESTAMPTZ: 8}.get(oid, -1)
            data.append(name.encode(self.server.encoding) + b'\0' + struct.pack('!ihihih', 0, i + 1, oid, size, -1, 0))
        self.write(b'T', b''.join(data))

    def send(self, result):
        if isinstance(result, CopyIn):
            self.write(b'G', struct.pack('!bh', result.binary, 0))
            self.flush()
            content, pieces = b'', 0
            while (message := self.read())[0] in b'dHS':
                if message[0] == b'd':  # the others are ignored here, as in PostgreSQL
                    content += message[1]
                    pieces += 1
            self.log('copy', message[0], pieces, len(content), hashlib.sha256(content).hexdigest())
            if message[0] == b'f':
                raise Error('57014', 'COPY from stdin failed: ' + message[1][:-1].decode())
            self.write(b'C', b'COPY %d\0' % content.count(b'\n'))
            return
        if isinstance(result, CopyOut):
            self.write(b'H', struct.pack('!bh', result.binary, 0))
            for piece in result.pieces:
                self.write(b'd', piece)
            self.write(b'c')
            self.write(b'C', b'COPY %d\0' % len(result.pieces))
            return
        for row in result.rows:
            if isinstance(row, Exception):
                raise row
            data = [struct.pack('!H', len(row))]
            for v in row:
                raw = v.encode(self.server.encoding) if v is not None else b''
                data.append(struct.pack('!i', -1 if v is None else len(raw)) + raw)
            self.write(b'D', b''.join(data))
        self.write(b'C', result.tag.encode() + b'\0')

    def prepared(self, query, values):
        for pattern, answer in self.server.answers:
            if m := re.fullmatch(pattern, query, re.S | re.I):
                answer = answer(self, m, values) if callable(answer) else answer
                if isinstance(answer, Exception):
                    raise answer
                return answer

    def answer(self, query, values):
        word = re.match(r'\s*\(?\s*(\w*)', query).group(1).upper()
        if self.failed and word not in ('ROLLBACK', 'COMMIT', 'END'):
            raise Error('25P02', 'current transaction is aborted, commands ignored until end of transaction block')
        if (answer := self.prepared(query, values)) is not None:
            return answer
        if m := re.fullmatch(r'\s*SHOW\s+(\w+)\s*', query, re.I):
            return Rows([(m[1].lower(), TEXT)], [[self.server.settings.get(m[1].lower(), 'on')]], 'SHOW')
        if re.fullmatch(r'\s*SHOW\s+TRANSACTION\s+ISOLATION\s+LEVEL\s*', query, re.I):
            return Rows([('transaction_isolation', TEXT)], [['read committed']], 'SHOW')
        if word in ('SET', 'RESET', 'LISTEN', 'UNLISTEN', 'DISCARD', 'DEALLOCATE', 'LOCK') or re.match(r'\s*(CREATE|DROP) (TYPE|EXTENSION|SEQUENCE|SCHEMA)\b|\s*COMMENT ON\b', query, re.I):
            return Done(word)
        if m := re.fullmatch(r'\s*DECLARE (\S+) .*?\bCURSOR\b.*?\bFOR\s+(.*)', query, re.S | re.I):
            result = self.answer(m[2], values)
            self.cursors[m[1]] = result.columns, iter(result.rows)
            return Done('DECLARE CURSOR')
        if m := re.fullmatch(r'\s*FETCH (?:FORWARD )?(\d+|ALL) FROM (\S+?)\s*', query, re.I):
            if m[2] not in self.cursors:
                raise Error('34000', f'cursor {m[2]} does not exist')
            columns, rows = self.cursors[m[2]]
            rows = list(itertools.islice(rows, None if m[1].upper() == 'ALL' else int(m[1])))
            return Rows(columns, rows, f'FETCH {len(rows)}')
        if word == 'CLOSE':
            self.cursors.pop(query.split()[1], None)
            return Done('CLOSE CURSOR')
        self.open()
        if word in ('BEGIN', 'START'):
            if self.db.in_transaction:
                return Done('BEGIN', [(b'N', Error('25001', 'there is already a transaction in progress', 'WARNING').data())])
            self.db.execute('BEGIN')
            return Done('BEGIN')
        if word in ('COMMIT', 'END', 'ROLLBACK') and not re.search(r'\bTO\b|\bPREPARED\b', query, re.I):
            word = 'ROLLBACK' if self.failed else word
            if self.db.in_transaction:
                self.db.execute(word)
            self.failed = False
            return Done('ROLLBACK' if word == 'ROLLBACK' else 'COMMIT')
        before = self.db.total_changes
        try:
            cursor = self.db.execute(translate(query), dict(self.numbered(values)))
            rows = cursor.fetchall()
        except (sqlite3.Error, OverflowError) as e:
            raise self.sqlite_error(e) from None
        if word == 'ROLLBACK':
            self.failed = False
        changed = self.db.total_changes - before if word in ('INSERT', 'DELETE') else max(cursor.rowcount, 0)
        tag = {'INSERT': f'INSERT 0 {changed}', 'UPDATE': f'UPDATE {changed}', 'DELETE': f'DELETE {changed}'}.get(word)
        if cursor.description is None:
            return Done(tag or ' '.join(re.findall(r'\w+', query.upper())[:2 if word in ('CREATE', 'DROP', 'ALTER') else 1]))
        columns = self.typed(query, [d[0] for d in cursor.description], rows)
        return Rows(columns, [[written(v, oid) for v, (_, oid) in zip(row, columns)] for row in rows], tag)

    @staticmethod
    def numbered(values):
        return [(str(i), value(v)) for i, v in enumerate(values, 1)]

    def open(self):
        if self.db is None:
            self.db = sqlite3.connect(self.server.path, isolation_level=None, check_same_thread=False, timeout=5)
            self.db.execute('PRAGMA foreign_keys=ON')
            self.db.create_function('pg_bool', 1, lambda v: None if v is None else int(str(v).lower() in ('true', 't', '1')))
            self.db.create_function('version', 0, lambda: self.server.version)
            self.db.create_function('current_schema', 0, lambda: 'public')
            self.db.create_function('current_database', 0, lambda: 'test')

    def check(self, query):
        """The errors that PostgreSQL finds when it parses a statement."""
        if any(re.fullmatch(p, query, re.S | re.I) for p, _ in self.server.answers) or not re.match(r'\s*\(?\s*(SELECT|INSERT|UPDATE|DELETE|WITH|VALUES|SELEC)\b', query, re.I):
            return
        self.open()
        try:
            self.db.execute('EXPLAIN ' + translate(query), dict(self.numbered([None] * 200)))
        except sqlite3.Error as e:
            raise self.sqlite_error(e) from None

    def columns(self, query, count):
        """The columns of a statement before it runs."""
        if (answer := self.prepared(query, [None] * count)) is not None:
            return answer.columns
        self.open()
        word = re.match(r'\s*\(?\s*(\w*)', query).group(1).upper()
        if word == 'FETCH':
            return self.cursors.get(query.split()[-1], (None,))[0]
        if word in ('SELECT', 'WITH', 'VALUES'):
            # A number, because LIMIT NULL is an error of SQLite.
            cursor = self.db.execute(translate(query), dict(self.numbered(['0'] * count)))
            return self.typed(query, [d[0] for d in cursor.description], cursor.fetchmany(1))
        if m := re.search(r'\bRETURNING\s+(.*)$', query, re.S | re.I):
            names = [re.split(r'\s+AS\s+|\.', part.strip())[-1].strip('"') for part in m[1].split(',')]
            return self.typed(query, names, [])
        return None

    def typed(self, query, names, rows):
        types = {}
        for table, in self.db.execute("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name").fetchall():
            for row in self.db.execute(f'PRAGMA table_info("{table}")'):
                types[row[1].lower()] = row[2]
        for name, label in re.findall(r'(?:\w+\.)?"?(\w+)"? AS "?(\w+)"?', query):
            if name.lower() in types:
                types[label.lower()] = types[name.lower()]
        for name, label in re.findall(r'\b(?:min|max|sum|coalesce)\((?:\w+\.)?"?(\w+)"?[^()]*\) AS "?(\w+)"?', query, re.I):
            types[label.lower()] = types.get(name.lower(), '')
        for kind, label in re.findall('::' + TYPE + r'\)* AS "?(\w+)"?', query, re.I):
            types[label.lower()] = kind
        columns = []
        for i, name in enumerate(names):
            oid = type_of(types.get(name.lower(), ''))
            if oid is None:
                known = next((row[i] for row in rows if row[i] is not None), None)
                oid = {int: INT8, float: FLOAT8, bytes: BYTEA}.get(type(known), TEXT)
            columns.append((name, oid))
        return columns

    def sqlite_error(self, e):
        text = str(e)
        if m := re.match(r'UNIQUE constraint failed: (\w+)\.(\w+)', text):
            return Error('23505', f'duplicate key value violates unique constraint "{m[1]}_{m[2]}_key"', D=f'Key ({m[2]}) already exists.', t=m[1])
        if m := re.match(r'NOT NULL constraint failed: (\w+)\.(\S+)', text):
            return Error('23502', f'null value in column "{m[2]}" of relation "{m[1]}" violates not-null constraint', t=m[1], c=m[2])
        if text.startswith('FOREIGN KEY constraint failed'):
            return Error('23503', 'insert or update violates foreign key constraint')
        if text.startswith('CHECK constraint failed'):
            return Error('23514', 'new row violates check constraint')
        if m := re.match(r'no such table: (\S+)', text):
            return Error('42P01', f'relation "{m[1]}" does not exist', P='15')
        if m := re.match(r'no such column: (\S+)', text):
            return Error('42703', f'column "{m[1]}" does not exist', P='8')
        if 'syntax error' in text or 'incomplete input' in text or 'unrecognized token' in text:
            return Error('42601', 'syntax error', P='1')
        if 'locked' in text:
            return Error('55P03', 'could not obtain lock')
        return Error('XX000', text)


class Server:
    """method is None for no password, 'password', 'md5', 'scram' or the number of another method. answers is a list of patterns and what a query that matches
    gets: Rows, Done, CopyIn, CopyOut, Error, Broken, or a function of the session, the match and the parameters. path is the file of SQLite."""

    def __init__(self, path=':memory:', password='', method=None, version='PostgreSQL 16.4 on a test', answers=(), encoding='utf-8', parameters=(), settings=(), certificate=None, unix=None):
        self.path, self.password, self.method, self.version, self.answers, self.encoding, self.unix = path, password, method, version, list(answers), encoding, unix
        self.parameters = {'server_version': '16.4', 'client_encoding': 'UTF8', 'integer_datetimes': 'on', 'standard_conforming_strings': 'on'} | dict(parameters)
        self.settings = {'transaction_isolation': 'read committed', 'transaction_read_only': 'off', 'transaction_deferrable': 'off'} | dict(settings)
        self.log = []
        self.ends = []
        self.context = None
        if certificate:
            self.context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            self.context.load_cert_chain(certificate)
            text = open(certificate, encoding='ascii').read()
            self.certificate_text = text[text.index('-----BEGIN CERTIFICATE'):]

    def __enter__(self):
        if self.unix:
            self.socket = socket.socket(socket.AF_UNIX)
            self.socket.bind(self.unix)
            self.port = None
        else:
            self.socket = socket.socket()
            self.socket.bind(('127.0.0.1', 0))
            self.port = self.socket.getsockname()[1]
        self.socket.listen(50)
        self.ended = False
        self.threads = []
        self.thread = threading.Thread(target=self.accept, daemon=True)
        self.thread.start()
        return self

    def accept(self):
        number = 0
        while True:
            sock, _ = self.socket.accept()
            if self.ended:
                sock.close()
                return
            number += 1
            session = Session(self, sock, number)
            thread = threading.Thread(target=session.run, daemon=True)
            self.threads.append((thread, session))
            thread.start()

    def __exit__(self, *exc):
        # A last connection wakes the thread that accepts.
        self.ended = True
        with socket.socket(self.socket.family) as s:
            s.connect(self.unix or ('127.0.0.1', self.port))
            self.thread.join(10)
        self.socket.close()
        for thread, session in self.threads:
            try:
                session.sock.shutdown(socket.SHUT_RDWR)  # a client that closes only later, in an event loop that waits here
            except OSError:
                pass
            thread.join(10)

    def take_log(self):
        log, self.log = self.log, []
        return log
