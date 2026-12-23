"""A small server that speaks the client/server protocol of MySQL, for tests of clients. It is no database: SQLite answers the queries.

    with Server(password='secret') as server:
        connection = pymysql.connect(host='127.0.0.1', port=server.port, user='app', password='secret')

It speaks the parts that a client sees: the handshake with the authentication methods of MySQL 8 (with TLS, a Unix socket or an RSA key where they need one),
result sets in the text protocol, several results for one query, errors, packets of more than 16 MiB, LOAD DATA LOCAL, and broken connections.
Every packet that a client sends is in server.log, and how each connection ended in server.ends: a client does not wait for that. A thread serves each connection; the server listens on 127.0.0.1 only, on a port that the system chooses.
"""
import base64
import hashlib
import os
import re
import socket
import sqlite3
import ssl
import struct
import threading

LONG_PASSWORD, FOUND_ROWS, LONG_FLAG, CONNECT_WITH_DB, LOCAL_FILES, PROTOCOL_41 = 1, 2, 4, 8, 128, 512
SSL, TRANSACTIONS, SECURE_CONNECTION, MULTI_STATEMENTS, MULTI_RESULTS, PLUGIN_AUTH = 1 << 11, 1 << 13, 1 << 15, 1 << 16, 1 << 17, 1 << 19
CONNECT_ATTRS, PLUGIN_AUTH_LENENC = 1 << 20, 1 << 21
CAPABILITIES = (LONG_PASSWORD | FOUND_ROWS | LONG_FLAG | CONNECT_WITH_DB | LOCAL_FILES | PROTOCOL_41 | TRANSACTIONS | SECURE_CONNECTION | MULTI_STATEMENTS |
                MULTI_RESULTS | PLUGIN_AUTH | CONNECT_ATTRS | PLUGIN_AUTH_LENENC)
IN_TRANSACTION, AUTOCOMMIT, MORE_RESULTS, NO_BACKSLASH_ESCAPES = 1, 2, 8, 512
SALT = bytes(range(33, 53))
LARGEST = (1 << 24) - 1

TINY, SHORT, LONG, FLOAT, DOUBLE, NULL, TIMESTAMP, LONGLONG, INT24, DATE, TIME, DATETIME, YEAR = 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13
BIT, JSON, NEWDECIMAL, ENUM, SET, TINY_BLOB, MEDIUM_BLOB, LONG_BLOB, BLOB, VAR_STRING, STRING, GEOMETRY = 16, 245, 246, 247, 248, 249, 250, 251, 252, 253, 254, 255
BINARY_CHARSET, UTF8MB4 = 63, 45


def lenenc(n):
    if n < 251:
        return bytes([n])
    if n < 1 << 16:
        return b'\xfc' + struct.pack('<H', n)
    if n < 1 << 24:
        return b'\xfd' + struct.pack('<I', n)[:3]
    return b'\xfe' + struct.pack('<Q', n)


def lenenc_string(s):
    if s is None:
        return b'\xfb'
    if isinstance(s, str):
        s = s.encode()
    return lenenc(len(s)) + s


class Reader:
    def __init__(self, data):
        self.data, self.at = data, 0

    def take(self, n):
        piece = self.data[self.at:self.at + n]
        self.at += n
        return piece

    def text(self):
        end = self.data.index(b'\0', self.at)
        piece = self.data[self.at:end]
        self.at = end + 1
        return piece

    def lenenc(self):
        n = self.take(1)[0]
        size = {0xfc: 2, 0xfd: 3, 0xfe: 8}.get(n)
        return n if size is None else int.from_bytes(self.take(size), 'little')

    def rest(self):
        return self.take(len(self.data))


class Column:
    """A column of a result: its name, type, flags, length and character set."""

    def __init__(self, name, type, flags=0, length=255, charset=None, decimals=0, table='', original=None):
        self.name, self.type, self.flags, self.length, self.decimals, self.table = name, type, flags, length, decimals, table
        self.charset = charset if charset is not None else UTF8MB4 if type in (VAR_STRING, STRING, BLOB, ENUM, SET) else BINARY_CHARSET
        self.original = name if original is None else original

    def packet(self):
        return (lenenc_string('def') + lenenc_string('test') + lenenc_string(self.table) + lenenc_string(self.table) + lenenc_string(self.name) +
                lenenc_string(self.original) + b'\x0c' + struct.pack('<HIBHBxx', self.charset, self.length, self.type, self.flags, self.decimals))


class Rows:
    """A result set: columns, and rows of values that are None, bytes or str as they go over the wire."""

    def __init__(self, columns, rows, warnings=0):
        self.columns, self.rows, self.warnings = columns, rows, warnings


class Ok:
    def __init__(self, affected=0, insert_id=0, warnings=0, message=b''):
        self.affected, self.insert_id, self.warnings, self.message = affected, insert_id, warnings, message


class Error(Exception):
    """An error of the server; state is None for the old form of the packet without an SQLSTATE."""

    def __init__(self, number, message, state='HY000'):
        super().__init__(number, message)
        self.number, self.message, self.state = number, message, state


class LocalFile:
    def __init__(self, name):
        self.name = name


class Broken(Exception):
    """Ends a connection after some bytes."""

    def __init__(self, data=b''):
        super().__init__()
        self.data = data


def rsa_numbers(path):
    """Modulus, public and private exponent of the key in a PEM file (PKCS #1 or PKCS #8), and its public half as PEM."""
    text = open(path, encoding='ascii').read()
    der = base64.b64decode(''.join(re.search(r'-----BEGIN (?:RSA )?PRIVATE KEY-----(.*?)-----END', text, re.S).group(1).split()))

    def item(data, at):
        n = data[at + 1]
        at += 2
        if n >= 128:
            size = n & 127
            n = int.from_bytes(data[at:at + size], 'big')
            at += size
        return data[at:at + n], at + n

    def items(data):
        at, found = 0, []
        while at < len(data):
            tag = data[at]
            value, at = item(data, at)
            found.append((tag, value))
        return found

    parts = items(item(der, 0)[0])
    if parts[1][0] == 0x30:
        parts = items(item(parts[2][1], 0)[0])
    n, e, d = (int.from_bytes(v, 'big') for _, v in parts[1:4])

    def wrap(tag, value):
        size = len(value)
        return bytes([tag]) + (bytes([size]) if size < 128 else b'\x82' + size.to_bytes(2, 'big')) + value

    def integer(x):
        return wrap(2, x.to_bytes(x.bit_length() // 8 + 1, 'big'))

    public = wrap(0x30, wrap(0x30, bytes.fromhex('06092a864886f70d0101010500')) + wrap(3, b'\0' + wrap(0x30, integer(n) + integer(e))))
    lines = base64.encodebytes(public).decode().replace('\n', '')
    pem = '-----BEGIN PUBLIC KEY-----\n' + '\n'.join(lines[i:i + 64] for i in range(0, len(lines), 64)) + '\n-----END PUBLIC KEY-----\n'
    return n, e, d, pem.encode()


def oaep_decrypt(data, n, d):
    """RSAES-OAEP with SHA-1 of RFC 8017, 7.1.2, without its protection from timing attacks: for tests only."""
    size = (n.bit_length() + 7) // 8
    block = pow(int.from_bytes(data, 'big'), d, n).to_bytes(size, 'big')

    def mask(seed, length):
        out = b''
        for i in range(length // 20 + 1):
            out += hashlib.sha1(seed + i.to_bytes(4, 'big')).digest()
        return out[:length]

    def xor(a, b):
        return bytes(x ^ y for x, y in zip(a, b))

    seed = xor(block[1:21], mask(block[21:], 20))
    db = xor(block[21:], mask(seed, size - 21))
    if len(data) != size or block[0] or db[:20] != hashlib.sha1(b'').digest():
        raise ValueError('not an OAEP block')
    return db[20:].split(b'\1', 1)[1]


LITERAL = re.compile(r"""(_binary\s*)?'((?:[^'\\]|\\.|'')*)'|"((?:[^"\\]|\\.|"")*)"|`((?:[^`]|``)*)`""", re.S)
LITERAL_PLAIN = re.compile(r"""(_binary\s*)?'((?:[^']|'')*)'|"((?:[^"]|"")*)"|`((?:[^`]|``)*)`""", re.S)
ESCAPES = {'0': '\0', 'n': '\n', 'r': '\r', 't': '\t', 'b': '\b', 'Z': '\x1a'}
CONVERSIONS = [
    (r'\bAUTO_INCREMENT\b', ''), (r'\)\s*(ENGINE|DEFAULT CHARSET|CHARSET|COLLATE|COMMENT)\s*=.*$', ')'), (r'\s+FOR (UPDATE|SHARE)\b.*$', ''), (r'\s+LOCK IN SHARE MODE\b', ''),
    (r'\bCHARACTER SET \w+', ''), (r'\bCOLLATE utf8mb4\w*', ''), (r'\bBOOL\b', 'BOOLEAN'), (r'\bNOW\(\)', "'2026-01-02 03:04:05'"), (r'\bCURRENT_TIMESTAMP\b(\(\))?', "'2026-01-02 03:04:05'"),
    (r'\s*<=>\s*', ' IS '), (r'^\s*INSERT\s+IGNORE\b', 'INSERT OR IGNORE'), (r'^\s*TRUNCATE (TABLE )?', 'DELETE FROM '), (r'\bON DUPLICATE KEY UPDATE\b', 'ON CONFLICT DO UPDATE SET'),
    (r'\bVALUES\((\w+|\0\d+\0)\)', r'excluded.\1'), (r'\(\) VALUES \(\)', 'DEFAULT VALUES'), (r'^\s*DROP INDEX (\S+) ON \S+', r'DROP INDEX \1'), (r'\bAS SIGNED\b', 'AS INTEGER'), (r'\bAS CHAR\b(\(\d+\))?', 'AS TEXT'),
]


def translate(query, backslashes=True):
    """The query for SQLite: literals first, so that nothing changes inside them."""
    kept = []

    def literal(m):
        binary, single, double, name = m.groups()
        if name is not None:
            kept.append('"' + name.replace('``', '`').replace('"', '""') + '"')
        else:
            quote, s = ("'", single) if single is not None else ('"', double)
            pattern = (r"\\(.)|" if backslashes else '()(?!)|') + quote * 2
            s = re.sub(pattern, lambda e: quote if e.group(1) is None else ESCAPES.get(e.group(1), e.group(1)), s, flags=re.S)
            raw = s.encode('utf-8', 'surrogateescape')
            if binary or b'\0' in raw or any('\udc80' <= c <= '\udcff' for c in s):
                kept.append("X'" + raw.hex() + "'")
            else:
                kept.append("'" + s.replace("'", "''") + "'")
        return f'\0{len(kept) - 1}\0'

    query = (LITERAL if backslashes else LITERAL_PLAIN).sub(literal, query)
    if m := re.search(r'\s+AS (\w+) ON DUPLICATE KEY UPDATE\b', query, re.I):
        query = query[:m.start()] + ' ON DUPLICATE KEY UPDATE' + re.sub(rf'\b{m[1]}\.', 'excluded.', query[m.end():])
    for pattern, new in CONVERSIONS:
        query = re.sub(pattern, new, query, flags=re.I | re.S)
    return re.sub('\0(\\d+)\0', lambda m: kept[int(m.group(1))], query)


def statements(query):
    """The statements of a query, divided at the semicolons outside of its literals."""
    at, start = 0, 0
    while at < len(query):
        m = LITERAL.match(query, at) if query[at] in '\'"`_' else None
        if m:
            at = m.end()
            continue
        if query[at] == ';':
            if query[start:at].strip():
                yield query[start:at].strip()
            start = at + 1
        at += 1
    if query[start:].strip():
        yield query[start:].strip()


def typed(name, values, declared):
    """The column for values that SQLite gave: by the declared type where there is one, else by the values."""
    declared = declared.upper()
    known = [v for v in values if v is not None]
    if m := re.match(r'(?:NUMERIC|DECIMAL)(?:\((\d+)(?:, ?(\d+))?\))?', declared):
        scale = int(m.group(2) or 0)
        return Column(name, NEWDECIMAL, length=int(m.group(1) or 10) + 2, decimals=scale), lambda v: f'{v:.{scale}f}'
    if declared.startswith(('TINYINT', 'BOOL')):
        return Column(name, TINY, length=1), str
    if declared.startswith('JSON'):
        return Column(name, JSON), str
    if 'BLOB' in declared or 'BINARY' in declared or any(isinstance(v, bytes) for v in known):
        return Column(name, BLOB, flags=144, charset=BINARY_CHARSET), lambda v: v if isinstance(v, bytes) else str(v).encode()
    for prefix, type in (('DATETIME', DATETIME), ('TIMESTAMP', TIMESTAMP), ('DATE', DATE), ('TIME', TIME), ('YEAR', YEAR)):
        if declared.startswith(prefix):
            return Column(name, type, flags=128), str
    if declared.startswith(('FLOAT', 'DOUBLE', 'REAL')) or known and all(isinstance(v, float) for v in known):
        return Column(name, DOUBLE, length=22, decimals=31), repr
    if known and all(isinstance(v, int) for v in known):
        return Column(name, LONGLONG, length=21), str
    return Column(name, VAR_STRING, length=1020), str


class Session:
    """One connection."""

    def __init__(self, server, sock, number, unix):
        self.server, self.sock, self.number, self.secure = server, sock, number, unix
        self.file = None
        self.sequence = 0
        self.status = AUTOCOMMIT
        self.capabilities = 0
        self.database = None
        self.db = None

    # Packets.
    def exactly(self, n):
        if self.file is not None:
            return self.file.read(n)
        data = b''
        while len(data) < n and (piece := self.sock.recv(n - len(data))):
            data += piece
        return data

    def read(self):
        data = b''
        while True:
            head = self.exactly(4)
            if len(head) < 4:
                raise EOFError
            size = int.from_bytes(head[:3], 'little')
            self.sequence = (head[3] + 1) % 256
            data += self.exactly(size)
            if size < LARGEST:
                return data

    def write(self, *payloads):
        out = []
        for payload in payloads:
            while True:
                piece, payload = payload[:LARGEST], payload[LARGEST:]
                out.append(struct.pack('<I', len(piece))[:3] + bytes([self.sequence]) + piece)
                self.sequence = (self.sequence + 1) % 256
                if len(piece) < LARGEST:
                    break
        self.sock.sendall(b''.join(out))

    def ok(self, result=None, more=0):
        result = result or Ok()
        return b'\0' + lenenc(result.affected) + lenenc(result.insert_id) + struct.pack('<HH', self.state() | more, result.warnings) + result.message

    def error(self, e):
        return b'\xff' + struct.pack('<H', e.number) + (b'' if e.state is None else b'#' + e.state.encode()) + e.message.encode()

    def state(self):
        return self.status | (IN_TRANSACTION if self.db is not None and self.db.in_transaction else 0)

    def log(self, *what):
        self.server.log.append((self.number, *what))

    # The start of a connection.
    def handshake(self):
        s = self.server
        capabilities = CAPABILITIES & ~s.without | (SSL if s.context else 0)
        salt = SALT + b'\0'
        self.write(b'\x0a' + s.version.encode() + b'\0' + struct.pack('<I', self.number) + salt[:8] + b'\0' + struct.pack('<H', capabilities & 0xffff) +
                   struct.pack('<BHHB', s.charset, self.status, capabilities >> 16, len(salt)) + bytes(10) + salt[8:] + (s.plugin.encode() + b'\0' if capabilities & PLUGIN_AUTH else b''))
        data = self.read()
        if self.server.context and struct.unpack_from('<I', data)[0] & SSL:
            self.log('tls', data.hex())
            self.sock = s.context.wrap_socket(self.sock, server_side=True)
            self.secure = True
            data = self.read()
        # Not before: the start of TLS comes right behind the first packet, and would stay in the buffer.
        self.file = self.sock.makefile('rb')
        r = Reader(data)
        self.capabilities, largest, charset = struct.unpack('<IIB', r.take(9))
        r.take(23)
        user = r.text()
        flags = self.capabilities & capabilities
        if capabilities & PLUGIN_AUTH_LENENC:
            answer = r.take(r.lenenc())
        elif capabilities & SECURE_CONNECTION:
            answer = r.take(r.take(1)[0])
        else:
            answer = r.text()
        if flags & CONNECT_WITH_DB:
            self.database = r.text().decode()
        plugin = r.text().decode() if flags & PLUGIN_AUTH else ''
        attributes = {}
        if capabilities & CONNECT_ATTRS and r.at < len(data):
            pairs = Reader(r.take(r.lenenc()))
            while pairs.at < len(pairs.data):
                key = pairs.take(pairs.lenenc()).decode()
                attributes[key] = pairs.take(pairs.lenenc()).decode()
        if '_pid' in attributes:
            attributes['_pid'] = 'right' if s.pid is None or attributes['_pid'] == str(s.pid) else 'wrong'
        self.log('login', self.capabilities, largest, charset, user, answer, self.database, plugin, attributes)
        self.authenticate(user, plugin, answer)
        self.write(self.ok())

    def more(self, data):
        self.write(data)
        answer = self.read()
        self.log('auth', answer if len(answer) < 128 else len(answer))
        return answer

    def authenticate(self, user, plugin, answer):
        s = self.server
        password = s.password.encode('latin-1')
        denied = Error(1045, f"Access denied for user '{user.decode()}'@'localhost' (using password: {'YES' if password else 'NO'})", '28000')
        wanted = s.switch or s.plugin
        if s.switch or plugin and plugin != wanted:
            if s.switch == 'old':
                answer = self.more(b'\xfe')
                raise denied
            text = SALT[::-1] + b'\0'
            salt = SALT[::-1]
            if wanted == 'dialog':
                text = b'\x04Password: '
            answer = self.more(b'\xfe' + wanted.encode() + b'\0' + text)
        else:
            salt = SALT
        digest = {'mysql_native_password': native, 'caching_sha2_password': caching}.get(wanted)
        if wanted in ('mysql_clear_password', 'dialog'):
            if answer != password + b'\0':
                raise denied
            if wanted == 'dialog' and s.questions:
                for flag, question, right in s.questions:
                    if self.more(bytes([flag]) + question) != right + b'\0':
                        raise denied
        elif not password:
            if answer.strip(b'\0'):
                raise denied
        elif wanted == 'sha256_password':
            if not self.secure:
                if answer == b'\1':
                    answer = self.more(b'\1' + s.public_key)
                answer = self.unmask(answer, salt, denied)
            if answer != password + b'\0':
                raise denied
        elif answer != digest(password, salt):
            raise denied
        elif wanted == 'caching_sha2_password':
            if user in s.cached:
                self.write(b'\1\3')
                return
            answer = self.more(b'\1\4')
            if not self.secure:
                if answer == b'\2':
                    answer = self.more(b'\1' + s.public_key)
                answer = self.unmask(answer, salt, denied)
            if answer != password + b'\0':
                raise denied
            s.cached.add(user)

    def unmask(self, answer, salt, denied):
        n, e, d, _ = self.server.rsa
        try:
            return bytes(x ^ salt[i % len(salt)] for i, x in enumerate(oaep_decrypt(answer, n, d)))
        except ValueError:
            raise denied from None

    # Commands.
    def run(self):
        try:
            self.handshake()
            while True:
                self.sequence = 0
                data = self.read()
                command, body = data[0], data[1:]
                if command == 3:
                    self.log('query', body if len(body) < 2000 else (len(body), hashlib.sha256(body).hexdigest()))
                    self.query(body)
                elif command == 14:
                    self.log('ping')
                    self.write(self.ok())
                elif command == 2:
                    self.log('use', body)
                    if body == b'nowhere':
                        self.write(self.error(Error(1049, "Unknown database 'nowhere'", '42000')))
                    else:
                        self.database = body.decode()
                        self.write(self.ok())
                elif command == 12:
                    self.log('kill', body)
                    self.write(self.ok())
                elif command == 1:
                    self.server.ends.append((self.number, 'quit'))
                    return
                else:
                    self.log('command', command, body)
                    self.write(self.error(Error(1047, 'Unknown command', '08S01')))
        except Error as e:
            self.write(self.error(e))
        except Broken as e:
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

    def query(self, body):
        text = body.decode('utf-8', 'surrogateescape')
        parts = list(statements(text)) if self.capabilities & MULTI_STATEMENTS else [text]
        if not parts:
            self.write(self.error(Error(1065, 'Query was empty', '42000')))
        for i, part in enumerate(parts):
            more = MORE_RESULTS if i < len(parts) - 1 else 0
            try:
                results = self.answer(part)
            except Error as e:
                self.write(self.error(e))
                return
            if not isinstance(results, list):
                results = [results]
            for k, result in enumerate(results):
                self.send(result, more or (MORE_RESULTS if k < len(results) - 1 else 0))

    def send(self, result, more):
        if isinstance(result, LocalFile):
            self.write(b'\xfb' + result.name.encode())
            content = b''
            while piece := self.read():
                content += piece
            self.log('file', len(content), hashlib.sha256(content).hexdigest())
            result = Ok(content.count(b'\n'), message=b'Records: %d' % content.count(b'\n'))
        if isinstance(result, Ok):
            self.write(self.ok(result, more))
            return
        end = b'\xfe' + struct.pack('<HH', result.warnings, self.state() | more)
        self.write(lenenc(len(result.columns)), *[c.packet() for c in result.columns], end)
        for i, row in enumerate(result.rows):
            if isinstance(row, Exception):
                if isinstance(row, Broken):
                    raise row
                self.write(self.error(row))
                return
            self.write(b''.join(map(lenenc_string, row)))
        self.write(end)

    def answer(self, query):
        for pattern, answer in self.server.answers:
            if m := re.fullmatch(pattern, query, re.S | re.I):
                answer = answer(self, m) if callable(answer) else answer
                if isinstance(answer, Exception):
                    raise answer
                return answer
        if m := re.fullmatch(r'SET AUTOCOMMIT\s*=\s*(\S+)', query, re.I):
            self.commit()
            self.status = self.status & ~AUTOCOMMIT | (AUTOCOMMIT if m.group(1).strip("'") in ('1', 'ON', 'True') else 0)
            return Ok()
        if m := re.fullmatch(r"SET (?:SESSION )?sql_mode\s*=\s*'?(.*?)'?", query, re.I):
            self.status = self.status & ~NO_BACKSLASH_ESCAPES | (NO_BACKSLASH_ESCAPES if 'NO_BACKSLASH_ESCAPES' in m.group(1).upper() else 0)
            return Ok()
        if re.match(r'(SET|USE|LOCK|UNLOCK|FLUSH|KILL)\b', query, re.I):
            return Ok()
        return self.sqlite(query)

    def commit(self):
        if self.db is not None and self.db.in_transaction:
            self.db.execute('COMMIT')

    def sqlite(self, query):
        if self.db is None:
            self.db = sqlite3.connect(self.server.path, isolation_level=None, check_same_thread=False, timeout=5)
            self.db.execute('PRAGMA foreign_keys=ON')
            self.db.create_function('concat', -1, lambda *a: None if None in a else ''.join(map(str, a)))
            self.db.create_function('database', 0, lambda: self.database)
            self.db.create_function('version', 0, lambda: self.server.version)
            self.db.create_function('connection_id', 0, lambda: self.number)
            self.db.create_function('sha1', 1, lambda s: None if s is None else hashlib.sha1(s if isinstance(s, bytes) else str(s).encode()).hexdigest())
        word = re.match(r'\s*\(?\s*(\w*)', query).group(1).upper()
        if word in ('COMMIT', 'ROLLBACK') and ' TO ' not in query.upper():
            if self.db.in_transaction:
                self.db.execute(word)
            return Ok()
        if word == 'START' or word == 'BEGIN':
            self.commit()
            self.db.execute('BEGIN')
            return Ok()
        if word in ('CREATE', 'DROP', 'ALTER', 'TRUNCATE'):
            self.commit()
        elif not self.status & AUTOCOMMIT and not self.db.in_transaction and word not in ('SHOW', 'DESCRIBE', 'EXPLAIN', 'RELEASE'):
            self.db.execute('BEGIN')
        before = self.db.total_changes
        try:
            cursor = self.db.execute(translate(query, not self.status & NO_BACKSLASH_ESCAPES))
            rows = cursor.fetchall()
        except sqlite3.Error as e:
            raise self.sqlite_error(e) from None
        if cursor.description is None:
            if word in ('INSERT', 'REPLACE'):
                return Ok(self.db.total_changes - before, cursor.lastrowid)
            return Ok(max(cursor.rowcount, 0))
        declared = self.declared(query)
        columns, writers = [], []
        for i, d in enumerate(cursor.description):
            column, write = typed(d[0], [row[i] for row in rows], declared.get(d[0].lower(), ''))
            columns.append(column)
            writers.append(write)
        return Rows(columns, [[None if v is None else w(v) for v, w in zip(row, writers)] for row in rows])

    def declared(self, query):
        """The declared type of each name that the query selects, as far as the names say it."""
        types = {}
        for table, in self.db.execute("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name").fetchall():
            for row in self.db.execute(f'PRAGMA table_info("{table}")'):
                types[row[1].lower()] = types[table.lower(), row[1].lower()] = row[2]
        for name, label in re.findall(r'(?:\w+\.)?`?(\w+)`? AS `?(\w+)`?', query):
            if name.lower() in types and label.lower() not in types:
                types[label.lower()] = types[name.lower()]
        for name, label in re.findall(r'\b(?:min|max|sum|coalesce)\((?:\w+\.)?`?(\w+)`?[^()]*\) AS `?(\w+)`?', query, re.I):
            types[label.lower()] = types.get(name.lower(), '')
        return types

    def sqlite_error(self, e):
        text = str(e)
        if m := re.match(r'UNIQUE constraint failed: (\S+)', text):
            return Error(1062, f"Duplicate entry for key '{m.group(1)}'", '23000')
        if m := re.match(r'NOT NULL constraint failed: \w+\.(\S+)', text):
            return Error(1048, f"Column '{m.group(1)}' cannot be null", '23000')
        if text.startswith('FOREIGN KEY constraint failed'):
            return Error(1452, 'Cannot add or update a child row: a foreign key constraint fails', '23000')
        if text.startswith('CHECK constraint failed'):
            return Error(3819, 'Check constraint is violated.')
        if m := re.match(r'no such table: (\S+)', text):
            return Error(1146, f"Table 'test.{m.group(1)}' doesn't exist", '42S02')
        if m := re.match(r'no such column: (\S+)', text):
            return Error(1054, f"Unknown column '{m.group(1)}' in 'field list'", '42S22')
        if 'syntax error' in text or 'incomplete input' in text or 'unrecognized token' in text:
            return Error(1064, 'You have an error in your SQL syntax', '42000')
        if 'locked' in text:
            return Error(1205, 'Lock wait timeout exceeded; try restarting transaction')
        return Error(1105, 'Unknown error: ' + text)


def native(password, salt):
    first = hashlib.sha1(password).digest()
    return bytes(a ^ b for a, b in zip(hashlib.sha1(salt + hashlib.sha1(first).digest()).digest(), first))


def caching(password, salt):
    first = hashlib.sha256(password).digest()
    return bytes(a ^ b for a, b in zip(first, hashlib.sha256(hashlib.sha256(first).digest() + salt).digest()))


class Server:
    """plugin is the method in the handshake, switch the one that the server changes to then. answers is a list of patterns and what a query that matches
    gets: Rows, Ok, Error, LocalFile, Broken, a list of them, or a function of the session and the match. path is the file of SQLite."""

    def __init__(self, path=':memory:', password='', plugin='mysql_native_password', switch=None, version='8.0.36', answers=(), without=0, charset=45, certificate=None, key=None,
                 unix=None, questions=(), pid=None):
        self.path, self.password, self.plugin, self.switch, self.version, self.answers = path, password, plugin, switch, version, list(answers)
        self.without, self.charset, self.questions, self.unix, self.pid = without, charset, questions, unix, os.getpid() if pid is None else pid
        self.cached = set()
        self.log = []
        self.ends = []
        self.context = None
        if certificate:
            self.context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            self.context.load_cert_chain(certificate)
        self.rsa = rsa_numbers(key) if key else None
        self.public_key = self.rsa[3] if key else b'no key'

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
        self.threads = []
        self.thread = threading.Thread(target=self.accept, daemon=True)
        self.thread.start()
        return self

    def accept(self):
        number = 0
        while True:
            sock, _ = self.socket.accept()
            if self.closing(sock):
                return
            number += 1
            session = Session(self, sock, number, bool(self.unix))
            thread = threading.Thread(target=session.run, daemon=True)
            self.threads.append((thread, session))
            thread.start()

    def closing(self, sock):
        if not getattr(self, 'ended', False):
            return False
        sock.close()
        return True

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
