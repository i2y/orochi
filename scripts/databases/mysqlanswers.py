"""Prepared answers for mysqlserver.Server, which SQLite cannot give: a column of each type, warnings, several results, large values, and what goes wrong."""
import hashlib

from mysqlserver import (BINARY_CHARSET, BIT, BLOB, DATE, DATETIME, DOUBLE, ENUM, FLOAT, GEOMETRY, INT24, JSON, LONG, LONG_BLOB, LONGLONG, MEDIUM_BLOB, NEWDECIMAL, NULL, SET, SHORT, STRING, TIME, TIMESTAMP, TINY,
                         TINY_BLOB, VAR_STRING, YEAR, Broken, Column, Error, LocalFile, Ok, Rows)

TYPES = [
    ('tiny', TINY, ['1', '-128', None]), ('small', SHORT, ['32767', '-1', None]), ('medium', INT24, ['8388607', '0', None]), ('integer', LONG, ['-2147483648', '7', None]), ('big', LONGLONG, ['18446744073709551615', '-1', None]),
    ('single', FLOAT, ['1.5', '3.40282e38', None]), ('double', DOUBLE, ['0.1', '-1.7976931348623157e308', None]), ('number', NEWDECIMAL, ['1234567890.123456789000', '-0.00', None]),
    ('day', DATE, ['2026-01-02', '0000-00-00', None]), ('moment', DATETIME, ['2026-01-02 03:04:05', '2026-01-02 03:04:05.000120', '2026-02-30 00:00:00']), ('stamp', TIMESTAMP, ['1970-01-01 00:00:01', '2038-01-19 03:14:07.999999', None]),
    ('duration', TIME, ['838:59:59', '-00:00:00.500000', '12:30:00']), ('year', YEAR, ['2026', '1901', '0000']), ('bits', BIT, [b'\x05', b'\x00\xff', None]), ('text', VAR_STRING, ['日本語 😀', "it's", '']), ('fixed', STRING, ['ab', '', None]),
    ('choice', ENUM, ['red', 'blue', None]), ('several', SET, ['a,b', '', None]), ('json', JSON, ['{"a": [1, 2.5, null, "é"]}', '[]', 'null']), ('nothing', NULL, [None, None, None]),
]
BINARIES = [('tinyblob', TINY_BLOB), ('blob', BLOB), ('mediumblob', MEDIUM_BLOB), ('longblob', LONG_BLOB), ('varbinary', VAR_STRING), ('point', GEOMETRY)]
COLUMNS = [Column(name, type, flags=(i % 2) * 33) for i, (name, type, _) in enumerate(TYPES)] + [Column(name, type, 144, charset=BINARY_CHARSET) for name, type in BINARIES]
ROWS = [[values[i] for _, _, values in TYPES] + [[bytes(range(256)), b'', None][i]] * len(BINARIES) for i in range(3)]


def numbers(n, bad=None):
    rows = [[str(i), f'row {i}'] for i in range(n)]
    if bad is not None:
        rows.append(bad)
    return Rows([Column('n', LONG), Column('name', VAR_STRING)], rows)


def sleep(session, m):
    session.server.release.wait(20)
    return numbers(1)


ANSWERS = [
    ('SELECT types', Rows(COLUMNS, ROWS)),
    ('SELECT same', Rows([Column('a', LONG, table='t'), Column('a', LONG, table='u'), Column('a', LONG, table='u'), Column('', VAR_STRING)], [['1', '2', '3', '4']])),
    ('SELECT nobody', Rows([Column('a', LONG)], [])),
    (r'SELECT (\d+) rows', lambda s, m: numbers(int(m.group(1)))),
    (r'SELECT (\d+) characters', lambda s, m: Rows([Column('text', LONG_BLOB, charset=45), Column('sum', VAR_STRING)], [['x' * int(m.group(1)), hashlib.sha256(b'x' * int(m.group(1))).hexdigest()]])),
    (r'SELECT length .*', lambda s, m: Rows([Column('length', LONGLONG)], [[str(len(m.group().encode()))]])),
    ('SELECT warnings', Rows([Column('a', LONG)], [['1']], warnings=2)),
    ('UPDATE warnings', Ok(3, 0, 1, b'Rows matched: 3  Changed: 3  Warnings: 1')),
    ('SHOW WARNINGS', Rows([Column('Level', VAR_STRING), Column('Code', LONG), Column('Message', VAR_STRING)], [['Warning', '1265', "Data truncated for column 'a' at row 1"], ['Note', '1051', "Unknown table 'é'"]])),
    (r'CALL several\(.*\)', [numbers(2), Rows([Column('b', VAR_STRING)], [['x']]), Ok(5, 9)]),
    ('CALL failing.*', Error(1644, 'raised by a procedure', '45000')),
    ('LOAD (.*)', lambda s, m: LocalFile(m.group(1))),
    (r'FAIL (\d+)', lambda s, m: Error(int(m.group(1)), f'failure {m.group(1)}')),
    ('FAIL old', Error(1064, 'the old form', None)),
    ('FAIL later', numbers(3, Error(3024, 'Query execution was interrupted, maximum statement execution time exceeded'))),
    ('DIE', Broken()),
    ('DIE inside', Broken(b'\x20\0\0\1abc')),
    ('DIE later', numbers(3, Broken())),
    ('DIE sequence', Broken(b'\x01\0\0\7\0')),
    ('DIE zero', Broken(b'\x01\0\0\0\0')),
    ('DIE strange', Broken(b'\x05\0\0\1\xfe\0\0\2\0')),
    ('SLEEP', sleep),
]
