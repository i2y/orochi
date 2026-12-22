//go:build !orochi_nosqlite

package vm

import "testing"

// The sqlite3 tests print only stable values: object addresses, thread ids
// and engine-dependent SQLite tuning defaults are deliberately left out.

func TestSQLiteBasicsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, str(e))

c = sqlite3.connect(':memory:')
c.execute('create table t(a, b, c)')
values = [
    (None, 0, ''),
    (1, -1, 'text'),
    (2**63 - 1, -(2**63), 'unicode π'),
    (1.5, float('nan'), float('inf')),
    (b'\x00\xff', bytearray(b'ab'), memoryview(b'xy')),
]
show('executemany', lambda: c.executemany('insert into t values (?,?,?)', values).rowcount)
show('types', lambda: c.execute('select * from t order by rowid').fetchall())
show('typeof', lambda: c.execute('select typeof(a),typeof(b),typeof(c) from t order by rowid').fetchall())
show('bigoverflow', lambda: c.execute('select ?', (2**63,)).fetchall())
show('bignegativeoverflow', lambda: c.execute('select ?', (-(2**63) - 1,)).fetchall())
show('surrogatebind', lambda: c.execute('select ?', ('\udcff',)).fetchall())
show('qmarkcount', lambda: c.execute('select ?,?', (1,)).fetchall())
show('qmarkextra', lambda: c.execute('select ?', (1, 2)).fetchall())
show('named', lambda: c.execute('select :x + @y', {'x': 2, 'y': 3}).fetchall())
show('namedmissing', lambda: c.execute('select :x + :z', {'x': 2}).fetchall())
show('namedsequence', lambda: c.execute('select :x', (1,)).fetchall())
show('dictqmark', lambda: c.execute('select ?', {'x': 1}).fetchall())
show('paramsgen', lambda: c.executemany('insert into t values (?,?,?)', ((i, str(i), None) for i in range(3))).rowcount)
show('genrows', lambda: c.execute('select a,b,c from t where c is null order by a').fetchall())
show('executescript', lambda: c.executescript('create table u(x); insert into u values (1); insert into u values (2);').rowcount)
show('scriptrows', lambda: c.execute('select * from u').fetchall())
show('scriptmulti', lambda: c.execute('select 1; select 2'))
cur = c.execute('select a as one, b as two from t order by rowid limit 2')
print('description', cur.description)
print('arraysize', cur.arraysize, 'connectioncursor', cur.connection is c)
print('fetchone', cur.fetchone())
print('fetchmany0', cur.fetchmany(0))
print('fetchmany1', cur.fetchmany(1))
print('fetchone-none-shape', cur.fetchone())
print('fetchall-rest', cur.fetchall())
cur.arraysize = 2
c.execute('insert into u values (3)')
print('lastrowid', c.execute('insert into u values (4)').lastrowid)
print('rowcountselect', c.execute('select * from u').rowcount)
print('rowcountupdate', c.execute('update u set x=x+1').rowcount)
print('totalchanges', c.total_changes)
print('intransaction', c.in_transaction)
show('rollback', lambda: c.rollback())
print('intransaction2', c.in_transaction)
for level in ['', 'DEFERRED', 'IMMEDIATE', 'EXCLUSIVE', None]:
    try:
        cc = sqlite3.connect(':memory:', isolation_level=level)
        cc.execute('create table q(x)')
        cc.execute('insert into q values (1)')
        print('isolation', repr(level), cc.in_transaction)
        cc.rollback()
    except Exception as e:
        print('isolation', repr(level), type(e).__name__, str(e))
for auto in [sqlite3.LEGACY_TRANSACTION_CONTROL, True, False]:
    cc = sqlite3.connect(':memory:', autocommit=auto)
    cc.execute('create table q(x)')
    print('autocommit', auto, cc.autocommit, cc.in_transaction)
    cc.execute('insert into q values (1)')
    print('autocommit-after-insert', auto, cc.in_transaction)
    cc.rollback()
show('badisolation', lambda: sqlite3.connect(':memory:', isolation_level='bad'))
show('badautocommit', lambda: sqlite3.connect(':memory:', autocommit=2))
show('completestmt', lambda: (sqlite3.complete_statement('select 1;'), sqlite3.complete_statement('select'), sqlite3.complete_statement('select 1')))
`)
}

func TestSQLiteErrorsAndCursorStateSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, str(e), getattr(e, 'sqlite_errorcode', None), getattr(e, 'sqlite_errorname', None))

c = sqlite3.connect(':memory:')
show('sqlsyntax', lambda: c.execute('select from'))
show('notable', lambda: c.execute('select * from nosuch'))
c.execute('create table t(x unique)')
c.execute('insert into t values (1)')
show('constraint', lambda: c.execute('insert into t values (1)'))
show('nullsql', lambda: c.execute('select \x00'))
show('twostmt', lambda: c.execute('select 1; select 2'))
cur = c.cursor()
show('uninitialized-cursor-attr', lambda: sqlite3.Cursor.__new__(sqlite3.Cursor).execute('select 1'))
cur.close()
show('closedcursor-execute', lambda: cur.execute('select 1'))
show('closedcursor-fetch', lambda: cur.fetchone())
show('cursorcloseagain', lambda: cur.close())
c.close()
show('closedconn-execute', lambda: c.execute('select 1'))
show('closedconn-commit', lambda: c.commit())
show('closedconn-close', lambda: c.close())
show('closedconn-cursor', lambda: c.cursor())
for kwargs in [{'timeout':'x'}, {'detect_types':'x'}, {'cached_statements':'x'}, {'database':1}, {'uri':'x'}]:
    label = 'connect-' + next(iter(kwargs))
    show(label, lambda kwargs=kwargs: sqlite3.connect(**kwargs))
show('interrupt-result', lambda: c.interrupt())
`)
}

func TestSQLiteCallbacksSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, str(e))

c = sqlite3.connect(':memory:')
for value in [None, 3, 2**63 - 1, 1.25, 'txt', b'bl', True]:
    c.create_function('ret', 0, lambda value=value: value)
    show('udf-return-' + type(value).__name__, lambda: c.execute('select ret()').fetchall())
show('udf-big', lambda: c.execute('select ret()').fetchall())
c.create_function('badret', 0, lambda: object())
show('udf-badret', lambda: c.execute('select badret()').fetchall())
c.create_function('raiseit', 0, lambda: 1 / 0)
show('udf-raise', lambda: c.execute('select raiseit()').fetchall())
c.create_function('varargs', -1, lambda *a: repr(a))
show('udf-varargs', lambda: c.execute('select varargs(),varargs(1),varargs(1,"x")').fetchall())
c.create_function('one', 1, lambda x: x)
show('udf-wrongarity', lambda: c.execute('select one()').fetchall())
show('create-badnargtype', lambda: c.create_function('x', '1', lambda x: x))
# create_function checks the number of arguments against the connection's
# limit, which starts at the SQLITE_MAX_FUNCTION_ARG of the SQLite that
# CPython links (127 before SQLite 3.48, 1000 since): a limit set here
# gives the same messages with any SQLite.
farg = c.setlimit(sqlite3.SQLITE_LIMIT_FUNCTION_ARG, 100)
show('create-toomanyargs', lambda: c.create_function('x', 1001, lambda *a: 1))
show('create-negative2', lambda: c.create_function('x', -2, lambda *a: 1))
c.setlimit(sqlite3.SQLITE_LIMIT_FUNCTION_ARG, farg)
show('create-noncallable', lambda: c.create_function('x', 0, 1))
show('create-baddet', lambda: c.create_function('x', 0, lambda: 1, deterministic='x'))
c.create_function('det', 0, lambda: 4, deterministic=True)
show('udf-det', lambda: c.execute('select det()').fetchall())
c.create_function('det', 0, lambda: 5)
show('udf-replace', lambda: c.execute('select det()').fetchall())

class Sum:
    def __init__(self): self.total = 0
    def step(self, x): self.total += x or 0
    def finalize(self): return self.total
c.create_aggregate('mysum', 1, Sum)
c.execute('create table nums(x)')
c.executemany('insert into nums values (?)', [(1,), (2,), (None,)])
show('aggregate', lambda: c.execute('select mysum(x) from nums').fetchall())
show('aggregate-empty', lambda: c.execute('select mysum(x) from nums where x > 99').fetchall())
class NoStep:
    def finalize(self): return 0
c.create_aggregate('nostep', 1, NoStep)
show('aggregate-nostep', lambda: c.execute('select nostep(x) from nums').fetchall())
class BadInit:
    def __init__(self): raise ValueError('init bad')
    def step(self, x): pass
    def finalize(self): return 0
c.create_aggregate('badinit', 1, BadInit)
show('aggregate-badinit', lambda: c.execute('select badinit(x) from nums').fetchall())
class BadStep:
    def step(self, x): raise ValueError('step bad')
    def finalize(self): return 0
c.create_aggregate('badstep', 1, BadStep)
show('aggregate-badstep', lambda: c.execute('select badstep(x) from nums').fetchall())
class BadFin:
    def step(self, x): pass
    def finalize(self): raise ValueError('fin bad')
c.create_aggregate('badfin', 1, BadFin)
show('aggregate-badfin', lambda: c.execute('select badfin(x) from nums').fetchall())
show('aggregate-nonclass', lambda: c.create_aggregate('badagg', 1, 1))

class Win:
    def __init__(self): self.values = []
    def step(self, x): self.values.append(x)
    def inverse(self, x): self.values.remove(x)
    def value(self): return len(self.values)
    def finalize(self): return sum(self.values)
c.create_window_function('wsum', 1, Win)
show('window', lambda: c.execute('select x, wsum(x) over (order by x rows between 1 preceding and current row) from nums where x is not null order by x').fetchall())
class WinNoInv(Win):
    inverse = None
c.create_window_function('wnoinv', 1, WinNoInv)
show('window-noinverse', lambda: c.execute('select wnoinv(x) over (order by x rows between 1 preceding and current row) from nums').fetchall())
show('window-as-aggregate', lambda: c.execute('select wsum(x) from nums').fetchall())
show('window-nonclass', lambda: c.create_window_function('badwin', 1, 1))

def revcoll(a, b):
    return (a < b) - (a > b)
c.create_collation('REVERSE', revcoll)
c.execute('create table words(w)')
c.executemany('insert into words values (?)', [('aa',), ('b',), ('c',)])
show('collation', lambda: c.execute('select w from words order by w collate REVERSE').fetchall())
def badcoll(a, b): raise ValueError('coll bad')
c.create_collation('BADCOLL', badcoll)
show('collation-raise', lambda: c.execute('select w from words order by w collate BADCOLL').fetchall())
show('collation-noncallable', lambda: c.create_collation('NO', 1))
show('collation-remove', lambda: c.create_collation('REVERSE', None))
show('collation-removed-use', lambda: c.execute('select w from words order by w collate REVERSE').fetchall())

seen = []
def auth(action, a1, a2, db, source):
    seen.append((action, a1, a2, db, source))
    if a1 == 'secret':
        return sqlite3.SQLITE_DENY
    if a1 == 'ignored':
        return sqlite3.SQLITE_IGNORE
    return sqlite3.SQLITE_OK
c.set_authorizer(auth)
show('authorizer-ok', lambda: c.execute('select w from words limit 1').fetchall())
show('authorizer-deny', lambda: c.execute('select * from secret').fetchall())
c.execute('create table ignored(x)')
show('authorizer-ignore', lambda: c.execute('select x from ignored').fetchall())
print('authorizer-seen', seen)
c.set_authorizer(None)
show('authorizer-removed', lambda: c.execute('select * from secret').fetchall())
show('authorizer-noncallable', lambda: c.set_authorizer(1))
progress_calls = []
def progress():
    progress_calls.append(1)
    return 1
c.set_progress_handler(progress, 1)
show('progress-abort', lambda: c.execute('select * from words').fetchall())
print('progress-calls-positive', len(progress_calls) > 0)
c.set_progress_handler(None, 1)
show('progress-removed', lambda: c.execute('select * from words').fetchall())
show('progress-badcallable', lambda: c.set_progress_handler(1, 1))
show('progress-badn', lambda: c.set_progress_handler(progress, 'x'))

traced = []
c.set_trace_callback(lambda sql: traced.append(sql))
show('trace-select', lambda: c.execute('select ? as x', (17,)).fetchall())
print('trace', traced)
c.set_trace_callback(None)
show('trace-removed', lambda: c.execute('select 18').fetchall())
print('trace-after', traced)
show('trace-noncallable', lambda: c.set_trace_callback(1))
`)
}

func TestSQLiteCallbackTracebacksSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3
c = sqlite3.connect(':memory:')
class StableScalar:
    def __repr__(self): return '<stable scalar callback>'
    def __call__(self): raise ValueError('scalar cb')
c.create_function('bad', 0, StableScalar())
class StableAggregate:
    def step(self, x): raise ZeroDivisionError('step zero')
    def finalize(self): return 1
c.create_aggregate('ag', 1, StableAggregate)
print('off', end=' ')
try:
    c.execute('select bad()').fetchall()
except Exception as e:
    print(type(e).__name__, str(e))
sqlite3.enable_callback_tracebacks(True)
print('on', end=' ')
try:
    c.execute('select bad()').fetchall()
except Exception as e:
    print(type(e).__name__, str(e))
print('agg', end=' ')
try:
    c.execute('select ag(x) from (select 1 as x)').fetchall()
except Exception as e:
    print(type(e).__name__, str(e))
sqlite3.enable_callback_tracebacks(False)
print('done')
`)
}

func TestSQLiteBlobAndRowSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3, os

def show(label, f):
    try:
        print(label, f())
    except BaseException as e:
        print(label, type(e).__name__, str(e))

c = sqlite3.connect(':memory:')
c.execute('create table t(id integer primary key, b blob)')
c.execute('insert into t values (1, ?)', (b'abcdef',))
c.commit()
show('blobopen-type', lambda: type(c.blobopen('t', 'b', 1)).__name__)
b = c.blobopen('t', 'b', 1)
print('len-tell', len(b), b.tell())
print('read-parts', b.read(2), b.tell(), b.read(), b.read())
b.seek(0)
print('readneg', b.read(-1))
for args in [(0, os.SEEK_SET), (1, os.SEEK_CUR), (-1, os.SEEK_END), (-1, 0), (7, 0), (0, 999)]:
    show('seek-' + repr(args), lambda args=args: (b.seek(*args), b.tell()))
b.seek(0)
print('indices', [b[i] for i in [0, 1, -1, 5]])
show('index-range', lambda: b[6])
show('index-type', lambda: b['x'])
print('slices', b[:], b[1:4], b[::2], b[-3:], b[10:20], b[3:1])
show('slice-reverse', lambda: b[::-1])
b.seek(0)
print('write', b.write(b'XY'), b.tell(), b[:])
b.seek(5)
show('write-over', lambda: b.write(b'zz'))
b[0] = 65
print('setindex', b[:])
b[1:3] = b'zz'
print('setslice', b[:])
b[::2] = b'123'
print('setstep', b[:])
show('setslice-wrongsize', lambda: b.__setitem__(slice(1, 3), b'x'))
show('delete-index', lambda: b.__delitem__(0))
show('blob-constructor', lambda: sqlite3.Blob())
with c.blobopen('t', 'b', 1) as cm:
    print('context-read', cm.read(1))
show('after-context', lambda: cm.read(1))
r = c.blobopen('t', 'b', 1, readonly=True)
show('readonly-write', lambda: r.write(b'x'))
print('readonly-read', r.read(1))
r.close()
show('missing-row', lambda: c.blobopen('t', 'b', 99))
show('missing-table', lambda: c.blobopen('no', 'b', 1))
show('bad-table-type', lambda: c.blobopen(1, 'b', 1))
show('nul-table', lambda: c.blobopen('t\0x', 'b', 1))

c.row_factory = sqlite3.Row
row = c.execute('select 1 as one, "x" as Two, null as "weird name", 4 as ONE').fetchone()
print('row', type(row).__name__, len(row), row.keys(), list(row))
print('row-index', [row[i] for i in [0, 1, -1, 3]])
for key in ['one', 'ONE', 'Two', 'two', 'weird name', 'WEIRD NAME', 'absent']:
    show('row-key-' + key, lambda key=key: row[key])
print('row-slices', row[1:], row[::-1], row[::2])
row2 = c.execute('select 1 as one, "x" as Two, null as "weird name", 4 as ONE').fetchone()
row3 = c.execute('select 1 as one').fetchone()
print('row-eq', row == row2, row != row2, row == row3, row != row3, row == (1, 'x', None, 4))
show('row-ordering', lambda: row < row2)
show('row-index-error', lambda: row[4])
show('row-index-type', lambda: row[1.0])
cur = c.cursor()
cur.execute('select 1 as a, 2 as b')
direct = sqlite3.Row(cur, (9, 8))
print('row-direct', direct.keys(), list(direct), direct['a'])
show('row-constructor-list', lambda: sqlite3.Row(cur, [1, 2]))
show('row-constructor-object', lambda: sqlite3.Row(object(), (1, 2)))
emptydesc = sqlite3.Row(c.cursor(), (1,))
print('row-no-description', emptydesc.keys())
show('row-no-description-key', lambda: emptydesc['x'])
`)
}

func TestSQLiteAdaptersConvertersSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, str(e))

class Point:
    def __init__(self, x): self.x = x
sqlite3.register_adapter(Point, lambda p: 'P' + str(p.x))
c = sqlite3.connect(':memory:')
show('adapter', lambda: c.execute('select ?', (Point(3),)).fetchall())
class PointSub(Point): pass
show('adapter-subclass-unregistered', lambda: c.execute('select ?', (PointSub(4),)).fetchall())
sqlite3.register_adapter(bytes, lambda b: b.upper())
show('bytes-adapter', lambda: c.execute('select ?', (b'ab',)).fetchall())
sqlite3.register_adapter(int, lambda x: 'I' + str(x))
show('int-adapter', lambda: c.execute('select ?', (3,)).fetchall())
class Conf:
    def __conform__(self, proto): return 'C' if proto is sqlite3.PrepareProtocol else 'wrong'
show('conform', lambda: c.execute('select ?', (Conf(),)).fetchall())
class ConfNone:
    def __conform__(self, proto): return None
show('conform-none', lambda: c.execute('select ?', (ConfNone(),)).fetchall())
class ConfRaise:
    def __conform__(self, proto): raise ValueError('conf bad')
show('conform-raise', lambda: c.execute('select ?', (ConfRaise(),)).fetchall())
show('adapt-default', lambda: sqlite3.adapt(ConfNone()))
show('adapt-alt', lambda: sqlite3.adapt(ConfNone(), sqlite3.PrepareProtocol, 'alt'))
show('register-bad-type-object', lambda: sqlite3.register_adapter(1, lambda x: x))
show('register-converter-bad-name', lambda: sqlite3.register_converter(1, lambda x: x))

sqlite3.register_converter('point', lambda b: ('cv', b))
cd = sqlite3.connect(':memory:', detect_types=sqlite3.PARSE_DECLTYPES)
cd.execute('create table t(x point)')
cd.execute('insert into t values (?)', ('abc',))
show('decltype-converter', lambda: cd.execute('select x from t').fetchall())
cn = sqlite3.connect(':memory:', detect_types=sqlite3.PARSE_COLNAMES)
show('colname-converter', lambda: cn.execute('select ? as "x [point]"', ('abc',)).fetchall())
print('colname-description', cn.execute('select ? as "long name  [point]"', ('abc',)).description)
show('null-converted', lambda: cn.execute('select null as "x [point]"').fetchall())
show('empty-text-converted', lambda: cn.execute('select "" as "x [point]"').fetchall())
show('unknown-converter', lambda: cn.execute('select 1 as "x [nosuch]", "a" as "y [nosuch]"').fetchall())
sqlite3.register_converter('bad', lambda b: 1 / 0)
show('converter-raise', lambda: cn.execute('select "x" as "x [bad]"').fetchall())
for tf in [str, bytes, bytearray, lambda b: ('tf', b)]:
    cc = sqlite3.connect(':memory:')
    cc.text_factory = tf
    show('textfactory-' + getattr(tf, '__name__', 'lambda'), lambda cc=cc: cc.execute('select ?', ('ab',)).fetchall())
    show('textfactory-invalid-' + getattr(tf, '__name__', 'lambda'), lambda cc=cc: cc.execute("select cast(x'ff61' as text)").fetchall())
print('registry', 'POINT' in sqlite3.converters, 'point' in sqlite3.converters, len(sqlite3.adapters) >= 3)
`)
}

func TestSQLiteBackupSerializeLimitsConfigSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, refLibsPrelude(t)+`
import sqlite3

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, str(e))

src = sqlite3.connect(':memory:')
src.execute('create table t(x, y)')
src.executemany('insert into t values (?, ?)', [(1, 'a'), (2, 'b'), (3, 'c')])
src.commit()
dst = sqlite3.connect(':memory:')
events = []
show('backup', lambda: src.backup(dst, pages=1, progress=lambda *a: events.append(a), sleep=0))
print('backup-rows', dst.execute('select * from t order by x').fetchall())
print('backup-events', events)
show('backup-target-same', lambda: src.backup(src))
show('backup-progress-type', lambda: src.backup(dst, progress=42))
def badprogress(*args): raise ValueError('progress bad')
show('backup-progress-raise', lambda: src.backup(dst, progress=badprogress))
show('backup-bad-name', lambda: src.backup(dst, name='no such'))
show('backup-pages-positional', lambda: src.backup(dst, 1))
show('backup-pages-zero', lambda: src.backup(dst, pages=0))
show('backup-bad-target', lambda: src.backup(1))

data = src.serialize()
print('serialize', type(data).__name__, len(data), data[:16], len(data) % 512)
new = sqlite3.connect(':memory:')
show('deserialize', lambda: new.deserialize(data))
print('deserialize-rows', new.execute('select * from t order by x').fetchall())
show('deserialize-memoryview', lambda: new.deserialize(memoryview(data)))
show('deserialize-bad-type', lambda: new.deserialize(1))
show('deserialize-empty', lambda: new.deserialize(b''))
show('deserialize-bad-data', lambda: new.deserialize(b'bad'))
show('serialize-positional', lambda: src.serialize('main'))
show('serialize-nul-name', lambda: src.serialize(name='x\0y'))
show('deserialize-nul-name', lambda: new.deserialize(data, name='x\0y'))

c = sqlite3.connect(':memory:')
print('limit-length', c.getlimit(sqlite3.SQLITE_LIMIT_LENGTH))
# The limit of a function's arguments starts at SQLITE_MAX_FUNCTION_ARG,
# which SQLite 3.48 raised from 127 to 1000 (REF_SQLITE:
# cpythonlibs_test.go).
farg = c.getlimit(sqlite3.SQLITE_LIMIT_FUNCTION_ARG)
if REF_SQLITE >= (3, 48):
    print('limit-farg', farg)
print('setlimit', c.setlimit(sqlite3.SQLITE_LIMIT_FUNCTION_ARG, 7) == farg, c.getlimit(sqlite3.SQLITE_LIMIT_FUNCTION_ARG))
c.setlimit(sqlite3.SQLITE_LIMIT_FUNCTION_ARG, farg)
show('limit-bad-low', lambda: c.getlimit(-1))
show('limit-bad-high', lambda: c.getlimit(999))
show('limit-keyword', lambda: c.getlimit(category=0))
for op in [sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY, sqlite3.SQLITE_DBCONFIG_ENABLE_TRIGGER, sqlite3.SQLITE_DBCONFIG_DQS_DDL, sqlite3.SQLITE_DBCONFIG_DEFENSIVE]:
    print('config', op, c.getconfig(op))
old = c.getconfig(sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY)
print('setconfig', c.setconfig(sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY, not old), c.getconfig(sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY))
c.setconfig(sqlite3.SQLITE_DBCONFIG_ENABLE_FKEY, old)
show('config-bad', lambda: c.getconfig(999999))
show('setconfig-bad', lambda: c.setconfig(999999, True))
show('config-keyword', lambda: c.getconfig(op=1002))
`)
}

func TestSQLiteThreadsRecursiveAndWarningsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3, threading, warnings
warnings.simplefilter('always')

# The timeout is a keyword argument only since 3.15.
try:
    sqlite3.connect(':memory:', 1.0)
except TypeError as e:
    print(e)
sqlite3.connect(':memory:', timeout=1.0).close()

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, str(e))

c = sqlite3.connect(':memory:')
c.execute('create table t(x)')
c.execute('insert into t values (1)')
out = []
def use_wrong_thread():
    try:
        out.append(c.execute('select * from t').fetchall())
    except Exception as e:
        msg = str(e)
        fixed = 'SQLite objects created in a thread can only be used in that same thread.'
        out.append((type(e).__name__, msg.startswith(fixed), 'created in thread id' in msg, 'this is thread id' in msg))
th = threading.Thread(target=use_wrong_thread)
th.start(); th.join()
print('wrong-thread', out)
closeout = []
def close_wrong_thread():
    try:
        closeout.append(c.close())
    except Exception as e:
        msg = str(e)
        closeout.append((type(e).__name__, msg.startswith('SQLite objects created')))
th = threading.Thread(target=close_wrong_thread)
th.start(); th.join()
print('wrong-thread-close', closeout)
c.close()
if not out or not out[0][1]:
    raise RuntimeError('wrong-thread probe did not run')

c2 = sqlite3.connect(':memory:', check_same_thread=False)
c2.execute('create table u(x)')
c2.execute('insert into u values (2)')
out2 = []
def use_other_thread():
    try:
        out2.append(c2.execute('select * from u').fetchall())
    except Exception as e:
        out2.append((type(e).__name__, str(e)))
th = threading.Thread(target=use_other_thread)
th.start(); th.join()
print('other-thread-allowed', out2)

# Converters run while a row is being fetched. Reinitializing, closing or
# reentering the cursor there is a recursive use error.
for name, action in [
    ('init', lambda cur: cur.__init__(c2)),
    ('close', lambda cur: cur.close()),
    ('iter', lambda cur: cur.fetchone()),
]:
    cur = c2.cursor()
    cur.execute('create table ' + name + '(x int)')
    cur.execute('insert into ' + name + ' values (3)')
    def conv(data, cur=cur, action=action):
        action(cur)
        return data
    sqlite3.register_converter('CT' + name, conv)
    cur.execute('select x as "x [CT' + name + ']" from ' + name)
    try:
        cur.fetchall()
        print('recursive-' + name, 'no error')
    except Exception as e:
        print('recursive-' + name, type(e).__name__, str(e))
    cur = None

c2.close()
`)
}

func TestSQLiteSharedCachedStatementThreads(t *testing.T) {
	out, errout, status := runOrochi(`
import sqlite3, threading

c = sqlite3.connect(':memory:', check_same_thread=False)
c.execute('create table t(x)')
c.executemany('insert into t values (?)', [(i,) for i in range(4)])
c.commit()
c.create_function('inc', 1, lambda x: x + 1)
barrier = threading.Barrier(4)
counts = []
errs = []

def worker(n):
    try:
        barrier.wait()
        cur = c.cursor()
        total = 0
        for i in range(40):
            total += cur.execute('select inc(x) from t where x=?', (n,)).fetchone()[0]
        counts.append((n, total))
    except Exception as e:
        errs.append((n, type(e).__name__, str(e)))

threads = [threading.Thread(target=worker, args=(i,)) for i in range(4)]
for thread in threads:
    thread.start()
for thread in threads:
    thread.join()
print('counts', sorted(counts))
print('errs', sorted(errs))
`)
	want := "counts [(0, 40), (1, 80), (2, 120), (3, 160)]\nerrs []\n"
	if status != 0 {
		t.Errorf("exit status %d, want 0", status)
	}
	if out != want {
		t.Errorf("stdout differs:\n%s", lineDiff(out, want))
	}
	if errout != "" {
		t.Errorf("stderr %q, want empty", errout)
	}
}

func TestSQLiteLoadExtensionAbsent(t *testing.T) {
	out, errout, status := runOrochi(`
import sqlite3
print('connection-has', hasattr(sqlite3.Connection, 'enable_load_extension'), hasattr(sqlite3.Connection, 'load_extension'))
c = sqlite3.connect(':memory:')
print('object-has', hasattr(c, 'enable_load_extension'), hasattr(c, 'load_extension'))
try:
    c.enable_load_extension(True)
except Exception as e:
    print('enable-error', type(e).__name__, str(e))
try:
    c.load_extension('x')
except Exception as e:
    print('load-error', type(e).__name__, str(e))
`)
	want := "connection-has False False\nobject-has False False\nenable-error AttributeError 'sqlite3.Connection' object has no attribute 'enable_load_extension'\nload-error AttributeError 'sqlite3.Connection' object has no attribute 'load_extension'\n"
	if status != 0 {
		t.Errorf("exit status %d, want 0", status)
	}
	if out != want {
		t.Errorf("stdout differs:\n%s", lineDiff(out, want))
	}
	if errout != "" {
		t.Errorf("stderr %q, want empty", errout)
	}
}

func TestSQLiteArgumentErrorsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3

def show(label, f):
    try:
        r = f()
        print(label, '->', type(r).__name__ if r is not None else r)
    except Exception as e:
        print(label, '!!', type(e).__name__, str(e))

con = sqlite3.connect(':memory:')
cur = con.cursor()
show('execute()', lambda: con.execute())
show('execute(1)', lambda: con.execute(1))
show('executemany(1, [])', lambda: con.executemany(1, []))
show('executescript(1)', lambda: con.executescript(1))
show('executescript(nul)', lambda: con.executescript('select 1;\0'))
show('cursor.executescript(1)', lambda: cur.executescript(1))
show('con(1)', lambda: con(1))
show('con(a, b)', lambda: con('a', 'b'))
show('con(sql=a)', lambda: con(sql='a'))
show('commit(1)', lambda: con.commit(1))
show('close(1)', lambda: con.close(1))
show('create_collation(1, len)', lambda: con.create_collation(1, len))
show('create_function(1, 1, len)', lambda: con.create_function(1, 1, len))
show('create_window_function(1, 1, None)', lambda: con.create_window_function(1, 1, None))
show('fetchmany(2**40)', lambda: cur.fetchmany(2**40))
show('fetchmany(-1)', lambda: cur.fetchmany(-1))
show('setinputsizes(1)', lambda: cur.setinputsizes(1))
show('setinputsizes()', lambda: cur.setinputsizes())
show('complete_statement(1)', lambda: sqlite3.complete_statement(1))
show('complete_statement(statement=x)', lambda: sqlite3.complete_statement(statement='select 1;'))
show('complete_statement(nul)', lambda: sqlite3.complete_statement('select 1;\0'))
show('enable_callback_tracebacks(x)', lambda: sqlite3.enable_callback_tracebacks('x'))
show('PrepareProtocol(1)', lambda: sqlite3.PrepareProtocol(1))
show('PrepareProtocol(x=1)', lambda: sqlite3.PrepareProtocol(x=1))
show('Cursor(con, x=1)', lambda: sqlite3.Cursor(con, x=1))
show('Row(cur, (), x=1)', lambda: sqlite3.Row(cur, (), x=1))

class Cur(sqlite3.Cursor):
    def __init__(self, con, **kw):
        super().__init__(con)
class Row(sqlite3.Row):
    def __init__(self, *args, **kw):
        pass
show('Cursor subclass with keywords', lambda: Cur(con, x=1))
show('Row subclass with keywords', lambda: Row(cur, (), x=1))
show('isolation_level=deferred', lambda: sqlite3.connect(':memory:', isolation_level='deferred').isolation_level)
show('isolation_level=K-sign', lambda: sqlite3.connect(':memory:', isolation_level='EXCLUSIVE'.replace('K', 'K')))

for name in ['execute', 'executescript', 'iterdump', 'create_collation', 'blobopen']:
    print(name, getattr(sqlite3.Connection, name).__text_signature__)
for name in ['fetchmany', 'setinputsizes', 'setoutputsize']:
    print(name, getattr(sqlite3.Cursor, name).__text_signature__)
print('complete_statement', sqlite3.complete_statement.__text_signature__)
print('LEGACY_TRANSACTION_CONTROL', [n for n in dir(sqlite3) if 'TRANSACTION' in n])
con.close()
`)
}

// A connection, cursor, statement or Blob that the program drops is cleaned
// up when it is collected, as CPython's dealloc and finalizer do.
func TestSQLiteCollectedObjectsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3, gc, warnings, os, tempfile

def show(label, f):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        try:
            r = f()
        except Exception as e:
            r = '!! %s %s' % (type(e).__name__, e)
        gc.collect()
    ws = sorted(set('%s: %s' % (x.category.__name__, str(x.message).split(' at 0x')[0]) for x in w))
    print(label, '->', r, ws)

def unclosed():
    cx = sqlite3.connect(':memory:')
    cx.execute('select 1')
    del cx
    gc.collect()
    return 'ok'
show('unclosed connection', unclosed)

def closed():
    cx = sqlite3.connect(':memory:')
    cx.close()
    del cx
    gc.collect()
    return 'ok'
show('closed connection', closed)

# test_regression's table-lock tests: a dropped cursor's statement is reset.
def table_lock(select):
    con = sqlite3.connect(':memory:')
    con.execute('create table t(t)')
    con.executemany('insert into t values(?)', ((v,) for v in range(5)))
    con.commit()
    def dup(v):
        con.execute('insert into t values(?)', (v,))
    con.create_function('dup', 1, dup)
    cur = con.execute(select)
    del cur
    gc.collect()
    con.execute('drop table t')
    con.commit()
    con.close()
    return 'dropped'
show('table lock, select', lambda: table_lock('select t from t'))
show('table lock, non-readonly select', lambda: table_lock('select dup(t) from t'))

def dropped_blob():
    d = tempfile.mkdtemp()
    p = os.path.join(d, 'x.db')
    con = sqlite3.connect(p)
    con.execute('create table t(b blob)')
    con.execute('insert into t values (zeroblob(10))')
    con.commit()
    b = con.blobopen('t', 'b', 1)
    b.write(b'abc')
    del b
    gc.collect()
    con.close()
    con2 = sqlite3.connect(p)
    r = con2.execute('select b from t').fetchone()[0][:4]
    con2.close()
    os.remove(p)
    os.rmdir(d)
    return r
show('dropped blob', dropped_blob)

def many_statements():
    con = sqlite3.connect(':memory:', cached_statements=5)
    for i in range(2000):
        con.execute('select %d' % i).fetchone()
    gc.collect()
    con.close()
    return 'ok'
show('many statements', many_statements)

def with_trace_callback():
    con = sqlite3.connect(':memory:')
    con.set_trace_callback(lambda s: None)
    con.set_progress_handler(lambda: 0, 1)
    con.set_authorizer(lambda *a: sqlite3.SQLITE_OK)
    con.execute('select 1')
    del con
    gc.collect()
    return 'ok'
show('connection with trace, progress and authorizer callbacks', with_trace_callback)

def subclass_del():
    class C(sqlite3.Connection):
        def __del__(self):
            print('  __del__ ran')
    c = C(':memory:')
    del c
    gc.collect()
    return 'ok'
show('subclass with __del__', subclass_del)

def reinit():
    con = sqlite3.connect(':memory:')
    cur = con.execute('select 1 union select 2')
    con.__init__(':memory:')
    print('  old cursor', cur.fetchone())
    print('  new', con.execute('select 42').fetchone())
    con.close()
    return 'ok'
show('reinit', reinit)
`)
}

// The authorizer's arguments are decoded strictly, as CPython's
// PyObject_CallFunction(callable, "issss", ...) does: a schema name that is
// not UTF-8 fails the callback, which denies the access.
func TestSQLiteAuthorizerNonUTF8SameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3, os, tempfile
d = tempfile.mkdtemp()
p = os.path.join(d, 'u.db')
con = sqlite3.connect(p)
con.execute('create table t(x)')
con.execute('insert into t values (1)')
con.execute('create view v as select x from t')
con.commit()
con.execute('pragma writable_schema=on')
# Rename table t to b't\xff' and point the view at it.
con.execute("update sqlite_master set name=cast(x'74ff' as text), tbl_name=cast(x'74ff' as text), "
            "sql=cast(x'435245415445205441424c45202274ff22287829' as text) where name='t'")
con.execute("update sqlite_master set sql=cast(x'435245415445205649455720762041532053454c45435420782046524f4d202274ff22' as text) where name='v'")
con.commit()
con.close()
con = sqlite3.connect(p)
seen = []
class Auth:
    def __repr__(self):
        return '<auth>'
    def __call__(self, action, a1, a2, db, src):
        seen.append((action, a1, a2, db, src))
        return sqlite3.SQLITE_OK
con.set_authorizer(Auth())
for tracebacks in (False, True):
    sqlite3.enable_callback_tracebacks(tracebacks)
    try:
        print('rows', con.execute('select * from v').fetchall())
    except Exception as e:
        print('error', type(e).__name__, e)
print('seen', seen)
con.set_authorizer(None)
try:
    con.execute('select name from sqlite_master').fetchall()
except Exception as e:
    print('names', type(e).__name__, e)
con.text_factory = bytes
print('names', [r[0] for r in con.execute('select name from sqlite_master').fetchall()])
con.close()
os.remove(p)
os.rmdir(d)
`)
}

// A statement that writes and returns rows does not stay active until its
// cursor is collected: SQLite commits nothing in autocommit mode meanwhile.
func TestSQLiteDroppedWritingStatementSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import dbm, dbm.sqlite3, os, shelve, sqlite3, tempfile
d = tempfile.mkdtemp()

fn = os.path.join(d, 'shelf')
s = shelve.open(fn)
s['a'] = [1, 2]
s.close()
print(sorted(os.listdir(d)), os.path.getsize(fn) > 0, dbm.whichdb(fn))
with shelve.open(fn) as s:
    print(dict(s))

# Another connection sees what the first one wrote, with the first one open.
fn = os.path.join(d, 'db')
db = dbm.sqlite3.open(fn, 'c')
db[b'k'] = b'v'
other = dbm.sqlite3.open(fn, 'w')
print(other[b'k'])
other.close(); db.close()

fn = os.path.join(d, 'x.db')
con = sqlite3.connect(fn, autocommit=True)
con.execute('create table t(id integer primary key, a, b)')
con.execute("insert into t(a) values (1), (2), (3) returning id")
con.execute("insert into t(a) values (4) returning id").fetchone()
con2 = sqlite3.connect(fn, timeout=0)
print(con2.execute('select count(*) from t').fetchall())
con2.close(); con.close()

# commit() after a RETURNING whose rows nobody wanted.
con = sqlite3.connect(':memory:')
con.execute('create table t(id integer primary key, a, b)')
con.execute("insert into t(a) values (1), (2) returning id")
con.commit()
try:
    con.executemany("insert into t(a) values (?) returning id", [(3,), (4,)])
except sqlite3.InterfaceError as e:
    print(e, con.in_transaction)
con.commit()
print(con.in_transaction)

# The rows, the row count and the errors of the fetches.
cur = con.execute("""insert into t(a, b) values (null, 1), (2, 2.5), ('text', x'00ff'), ('', x'')
                     returning id, a, b""")
print(cur.rowcount, cur.lastrowid, [c[0] for c in cur.description])
for i in range(6):
    print(cur.fetchone(), cur.rowcount)
cur = con.execute("update t set a = 1 returning id")
print(cur.fetchmany(2), cur.rowcount, cur.fetchall(), cur.rowcount, cur.fetchall())
cur = con.execute("delete from t where id > 6 returning id")
print(next(cur), cur.rowcount, list(cur), cur.rowcount)
cur = con.execute("insert into t(a) values (1), (2) returning a")
cur.execute('select 5')
print(cur.fetchall(), cur.rowcount)
cur = con.execute("insert into t(a) values (1), (2) returning a")
cur.close()
try:
    cur.fetchone()
except sqlite3.Error as e:
    print(type(e).__name__, e)
for rows in [(8,)], [(8,), (9,)]:
    try:
        cur = con.executemany("insert into t(a) values (?) returning a", rows)
        print(cur.rowcount, cur.fetchall(), cur.rowcount)
    except sqlite3.Error as e:
        print(type(e).__name__, e)

# row_factory and text_factory apply when a row is fetched.
cur = con.execute("insert into t(a) values ('x'), ('y'), ('z'), (cast(x'ff' as text)) returning a, 7 as n")
con.text_factory = bytes
print(cur.fetchone())
con.text_factory = bytearray
print(cur.fetchone())
con.text_factory = lambda b: ('text', b)
cur.row_factory = lambda c, r: (c is cur, r)
print(cur.fetchone())
con.text_factory = str
for i in range(2):
    try:
        print(cur.fetchone())
    except sqlite3.Error as e:
        print(type(e).__name__, e)
con.text_factory = bytes
print(cur.fetchone(), cur.fetchone())

# Converters.
sqlite3.register_converter('conv', lambda b: ('conv', b))
con3 = sqlite3.connect(':memory:', detect_types=sqlite3.PARSE_COLNAMES)
con3.execute('create table t(a, b)')
cur = con3.execute("""insert into t values (1, 1), (null, null), ('', ''), ('ab', 'ab'), (x'', 2.5), (1.5, x'41')
                      returning a as "a [conv]", b""")
print(cur.description[0][0], cur.fetchall())
print(con3.execute("pragma user_version = 3").fetchall(), con3.execute("pragma user_version").fetchall())
print(con3.execute("pragma journal_mode = off").fetchall())
con3.close()
cur = con.execute("insert into t(a) values (1), (2) returning a")
con.close()
try:
    cur.fetchone()
except sqlite3.Error as e:
    print(type(e).__name__, e)
`)
}

func TestSQLiteFailedCallsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3, threading
def show(f, *args):
    try: return f(*args)
    except Exception as e: return type(e).__name__, str(e)
def con():
    cn = sqlite3.connect(':memory:')
    cn.executescript("create table t(x); insert into t values(1),(2),(3); create table b(d); insert into b values(x'0001020304')")
    return cn

# execute that fails before it runs anything sets rowcount to -1
cn = con(); cu = cn.execute('insert into t values(4)'); print(cu.rowcount); cu.close()
print(show(cu.execute, 'select 1'), cu.rowcount)
cu = cn.execute('insert into t values(5)'); print(show(cu.executemany, 'insert into t values(?)', 5), cu.rowcount)
cu = cn.execute('select x from t'); print(cu.fetchone())
res = []
th = threading.Thread(target=lambda: res.append(show(cu.execute, 'select 9')[0])); th.start(); th.join()
print(res, show(cu.fetchall), cu.rowcount)
for q in 'insert into t values(7),(8) returning x', 'select x from t':
    for f in cu.execute, lambda q: cu.executemany(q, []):
        cu.execute(q); print(cu.fetchone()); res = []
        th = threading.Thread(target=lambda: res.append(show(f, 'select 9')[0])); th.start(); th.join()
        print(res, show(cu.fetchall), cu.rowcount)
cu = cn.execute('insert into t values(4)'); cu2 = cn.execute('select x from t'); cn.close()
print(show(cu.execute, 'select 1'), cu.rowcount, show(cu2.execute, 'select 1'), cu2.rowcount, show(cu2.fetchone))

# a blob whose row has changed
cn = con(); b = cn.blobopen('b', 'd', 1); b.seek(3)
cn.execute("update b set d = x'00'")
print([show(f) for f in (b.read, b.read, lambda: b.read(2), lambda: b.read(0), lambda: b[0], b.tell, b.__len__)])
b.close()
`)
}

func TestSQLiteRowOfUninitializedCursor(t *testing.T) {
	// CPython crashes here.
	got, errout, _ := runOrochi(`
import sqlite3
class C(sqlite3.Cursor):
    def __init__(self): pass
class D(sqlite3.Cursor):
    def __new__(cls, *args): return super().__new__(cls)
    def __init__(self): pass
for cu in C, D:
    try: hash(sqlite3.Row(cu(), (1,)))
    except sqlite3.ProgrammingError as e: print(e)
`)
	if want := "Base Cursor.__init__ not called.\nBase Cursor.__init__ not called.\n"; got != want || errout != "" {
		t.Errorf("got %q, stderr %q, want %q", got, errout, want)
	}
}

// The rows that execute() keeps do not depend on their statement, which the
// connection finalizes when it is closed or initialized again, and there may
// be many of them.
func TestSQLitePendingRowsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3
def show(f):
    try:
        print(f())
    except sqlite3.Error as e:
        print(type(e).__name__, e)

# The name of the column of a text that is not UTF-8.
con = sqlite3.connect(':memory:')
con.execute('create table t(a)')
cur = con.execute("insert into t(a) values (cast(x'ff' as text)) returning a as named")
con.__init__(':memory:')
show(cur.fetchall)
show(cur.fetchall)

# A connection that no longer has converters gives the values themselves.
sqlite3.register_converter('pending', lambda b: ('converted', b))
con = sqlite3.connect(':memory:', detect_types=sqlite3.PARSE_COLNAMES)
con.execute('create table t(a)')
cur = con.execute("""insert into t(a) values (41), (42), (4.5), ('s'), (x'00'), (null), ('')
                     returning a as 'a [pending]'""")
show(cur.fetchone)
con.__init__(':memory:')
show(cur.fetchall)

# Many rows, some of them long.
con = sqlite3.connect(':memory:')
con.execute('create table t(id integer primary key, a, b)')
values = [(i * 10 ** (i % 16), 'x' * (i % 700) if i % 3 else i / 7) for i in range(3000)]
con.executemany('insert into t(a, b) values (?, ?)', values)
cur = con.execute('update t set id = id returning a, b')
first = cur.fetchmany(1000)
print(cur.rowcount, first + cur.fetchall() == values, cur.rowcount, cur.fetchone())
cur = con.execute('update t set b = zeroblob(100000) where id < 5 returning b, id')
print([(len(b), i) for b, i in cur])

# A converter that uses the connection, and one that fails: its row stays.
con = sqlite3.connect(':memory:', detect_types=sqlite3.PARSE_COLNAMES)
con.execute('create table t(a)')
cur = con.cursor()
sqlite3.register_converter('reenter', lambda b: cur.fetchone())
cur.execute("insert into t(a) values (1), (2) returning a as 'a [reenter]'")
show(cur.fetchone)
show(cur.close)
cur = con.cursor()
sqlite3.register_converter('other', lambda b: con.execute("insert into t values (3), (4) returning a").fetchall())
cur.execute("insert into t(a) values (1), (2) returning a as 'a [other]'")
show(cur.fetchall)
fail = [True]
def once(b):
    if fail.pop():
        fail.append(False)
        raise sqlite3.DataError('once')
    fail.append(False)
    return b
sqlite3.register_converter('once', once)
cur.execute("insert into t(a) values (1), (2) returning a as 'a [once]', a")
show(cur.fetchone)
show(cur.fetchall)

# Rows without columns.
con = sqlite3.connect(':memory:')
con.execute('pragma auto_vacuum = 2')
con.execute('create table t(a)')
con.execute('insert into t values (zeroblob(100000))')
con.execute('delete from t')
con.commit()
print(con.execute('pragma incremental_vacuum(3)').fetchall())
`)
}

// TestSQLiteEmptyStatementSameAsCPython checks SQL text without a statement:
// execute() returns the cursor, and raises the error of an earlier call that
// the database still has.
func TestSQLiteEmptyStatementSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3
c = sqlite3.connect(':memory:')
def t(what, f, *a):
    try:
        cur = f(*a)
        print(what, a, cur.fetchall(), cur.description, cur.rowcount, cur.lastrowid)
    except Exception as e:
        print(what, a, type(e).__name__, e)
for q in '', ' ', '--', '-- comment', '/* c */', ';', '\0':
    t('execute', c.execute, q)
    t('executemany', c.executemany, q, [()])
    t('executescript', c.executescript, q)
    t('parameters', c.execute, q, (1,))
t('error', c.execute, 'select * from missing')
t('after it', c.execute, '')
t('again', c.execute, '')
c.close()
t('closed', c.execute, '')
`)
}

func TestSQLiteBlobOfChangedRowSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3
def show(f, *args):
    try: return f(*args)
    except Exception as e: return type(e).__name__, str(e)
for sql in "update b set d = x'00'", "update b set d = x''", "delete from b":
    cn = sqlite3.connect(':memory:')
    cn.executescript("create table b(d); insert into b values(x'0001020304')")
    b = cn.blobopen('b', 'd', 1); b.seek(3)
    cn.execute(sql)
    print([show(f) for f in (b.read, b.read, lambda: b.read(2), lambda: b.read(0), lambda: b[0], b.tell, b.__len__)])
    b.close()
`)
}

// TestSQLiteCallbackClosesConnection checks a function that closes the
// connection of the statement that calls it. The results are those of CPython
// 3.15.3 with an SQLite that checks its arguments; with another one C calls
// SQLite with NULL or with freed memory.
func TestSQLiteCallbackClosesConnection(t *testing.T) {
	got, errout, _ := runOrochi(`
import os, shutil, sqlite3, tempfile
def show(f):
    try: return f()
    except BaseException as e: return type(e).__name__
path = os.path.join(tempfile.mkdtemp(), 'db')
def prog(name, how, live, bad):
    con = sqlite3.connect(path, timeout=0)
    con.executescript('drop table if exists t; create table t(a); insert into t values(1),(2),(3)')
    cur = con.execute('select a from t') if live else None
    if live: cur.fetchone()
    n = 0
    def f(*a):
        nonlocal n; n += 1
        if a and a[0] != 2: return 0
        con.close()
        if bad: raise ValueError
        return 1
    con.create_function('f', -1, f)
    cu = con.cursor()
    print(name, live, bad, show(lambda: how(cu)), show(lambda: con.total_changes), show(lambda: cur and cur.fetchall()), cu.rowcount, cu.lastrowid, n)
for bad in 0, 1:
    for live in 0, 1:
        prog('script', lambda c: c.executescript('select f()') is c, live, bad)
        prog('scripts', lambda c: c.executescript('select f(); select 1'), live, bad)
        prog('insert', lambda c: c.execute('insert into t values(f())') is c, live, bad)
        prog('many', lambda c: c.executemany('insert into t values(f())', [(), ()]) is c, live, bad)
        prog('returning', lambda c: c.execute('insert into t values(f()) returning a').fetchall(), live, bad)
        prog('rows', lambda c: next(c.execute('select f(a) from t')), live, bad)
shutil.rmtree(os.path.dirname(path))
`)
	want := `
script 0 0 True ProgrammingError None -1 None 1
scripts 0 0 InterfaceError ProgrammingError None -1 None 1
insert 0 0 True ProgrammingError None 0 0 1
many 0 0 True ProgrammingError None 0 None 2
returning 0 0 ProgrammingError ProgrammingError None 0 0 1
rows 0 0 (0,) ProgrammingError None -1 3 2
script 1 0 True ProgrammingError ProgrammingError -1 None 1
scripts 1 0 InterfaceError ProgrammingError ProgrammingError -1 None 1
insert 1 0 True ProgrammingError ProgrammingError 0 0 1
many 1 0 True ProgrammingError ProgrammingError 0 None 2
returning 1 0 ProgrammingError ProgrammingError ProgrammingError 0 0 1
rows 1 0 (0,) ProgrammingError ProgrammingError -1 3 2
script 0 1 InterfaceError ProgrammingError None -1 None 1
scripts 0 1 InterfaceError ProgrammingError None -1 None 1
insert 0 1 MemoryError ProgrammingError None -1 None 1
many 0 1 MemoryError ProgrammingError None -1 None 1
returning 0 1 MemoryError ProgrammingError None -1 None 1
rows 0 1 InternalError ProgrammingError None -1 3 2
script 1 1 InterfaceError ProgrammingError ProgrammingError -1 None 1
scripts 1 1 InterfaceError ProgrammingError ProgrammingError -1 None 1
insert 1 1 MemoryError ProgrammingError ProgrammingError -1 None 1
many 1 1 MemoryError ProgrammingError ProgrammingError -1 None 1
returning 1 1 MemoryError ProgrammingError ProgrammingError -1 None 1
rows 1 1 InternalError ProgrammingError ProgrammingError -1 3 2
`[1:]
	if got != want || errout != "" {
		t.Errorf("got:\n%s\nwant:\n%s\nstderr: %s", got, want, errout)
	}
}

// TestSQLiteArgumentClosesConnection checks an adapter, a sequence or an
// iterator of parameters, and a factory, that close the connection of the call
// that uses them. The results are those of CPython 3.15.3 with an SQLite that
// checks its arguments, but for "iter", where C calls sqlite3_limit with NULL.
func TestSQLiteArgumentClosesConnection(t *testing.T) {
	got, errout, _ := runOrochi(`
import sqlite3
class Closes:
    def __conform__(self, p): con.close(); return 5
    def __len__(self): return 1
    def __getitem__(self, i): con.close(); return 3
    def __iter__(self): con.close(); return iter([(1,)])
def rows(): yield (1,); con.close(); yield (2,)
def factory(*args): con.close(); return args[-1]
def text(sql): con.text_factory = factory; return con.execute(sql).fetchall()
insert = 'insert into t values (?)'
for name, f in {
    'adapter': lambda: cur.execute(insert, (Closes(),)).rowcount,
    'adapter many': lambda: cur.executemany(insert, [(1,), (Closes(),), (2,)]).rowcount,
    'sequence': lambda: cur.execute(insert, Closes()).rowcount,
    'iterator': lambda: cur.executemany(insert, rows()).rowcount,
    'iter': lambda: cur.executemany(insert, Closes()).rowcount,
    'iter new': lambda: cur.executemany(insert + ' ', Closes()).rowcount,
    'text': lambda: text("select 'a' union select 'b'"),
    'text returning': lambda: text("insert into t values ('a'), ('b') returning a"),
}.items():
    for live in 0, 1:
        con = sqlite3.connect(':memory:')
        con.execute('create table t(a)'); con.executemany(insert, [(1,), (2,)])
        if live: other = con.execute('select a from t'); next(other); del other
        cur = con.cursor()
        try: result = f()
        except Exception as e: result = type(e).__name__, str(e)
        try: con.total_changes; result = 'open'
        except sqlite3.ProgrammingError: pass
        print(name, live, result)
`)
	closed := "('ProgrammingError', 'Cannot operate on a closed database.')"
	want := ""
	for _, w := range [][2]string{{"adapter", "0"}, {"adapter many", "1"}, {"sequence", "0"}, {"iterator", "1"},
		{"iter", closed}, {"iter new", closed}, {"text", closed}, {"text returning", closed}} {
		want += w[0] + " 0 " + w[1] + "\n" + w[0] + " 1 " + w[1] + "\n"
	}
	if got != want || errout != "" {
		t.Errorf("got:\n%s\nwant:\n%s\nstderr: %s", got, want, errout)
	}
}

// TestSQLiteFailedExecuteSameAsCPython checks that execute() and
// executemany() that fail before they run anything leave the cursor without
// rows, also those of a RETURNING, and with a rowcount of -1.
func TestSQLiteFailedExecuteSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3, threading
def show(f, *args):
    try: return f(*args)
    except Exception as e: return type(e).__name__, str(e)
def con():
    cn = sqlite3.connect(':memory:')
    cn.executescript("create table t(x); insert into t values(1),(2),(3)")
    return cn

cn = con(); cu = cn.execute('insert into t values(4)'); print(cu.rowcount); cu.close()
print(show(cu.execute, 'select 1'), cu.rowcount)
def in_thread(f):
    res = []
    th = threading.Thread(target=lambda: res.append(show(f)[0])); th.start(); th.join()
    return res
for q in 'insert into t values(7),(8) returning x', 'select x from t':
    cu = cn.cursor()
    for f in (lambda: cu.executemany('insert into t values(?)', 5), lambda: cu.execute('select ?', 5), lambda: cu.execute('nonsense'),
              lambda: in_thread(lambda: cu.execute('select 9')), lambda: in_thread(lambda: cu.executemany('select 9', []))):
        cu.execute(q); print(cu.fetchone(), show(f), show(cu.fetchall), cu.rowcount)
cu = cn.execute('insert into t values(4)'); cu2 = cn.execute('select x from t'); cn.close()
print(show(cu.execute, 'select 1'), cu.rowcount, show(cu2.execute, 'select 1'), cu2.rowcount, show(cu2.fetchone))
`)
}

// TestSqlite3ConnectionCallOverridden runs statements of connections whose
// __call__ returns something else than a statement of the connection, or
// changes the connection. C takes whatever it gets for the statement.
func TestSqlite3ConnectionCallOverridden(t *testing.T) {
	checkChildProgram(t, `
import sqlite3
other = sqlite3.connect(':memory:')
class C(sqlite3.Connection):
    do = None
    def __call__(self, sql):
        return self.do(sql) if self.do else super().__call__(sql)
def run(do):
    c = sqlite3.connect(':memory:', factory=C)
    c.execute('create table t(a)'); c.execute('insert into t values(5)')
    c.do = lambda sql: do(c, sql)
    out = []
    for call in (lambda: c.execute('select a from t').fetchall(), lambda: c.executemany('insert into t values(?)', [(1,), (2,)]).rowcount,
                 lambda: c.execute('select count(*) from t').fetchone(), lambda: c.close()):
        try: out.append(call())
        except (TypeError, sqlite3.Error) as e: out.append(type(e).__name__)
    return out
base = sqlite3.Connection.__call__
def closing(c, sql): r = base(c, sql); c.close(); return r
def again(c, sql):
    r = base(c, sql); c.do = None; c.__init__(':memory:'); return r
def reopened(c, sql):
    c.do = None; c.__init__(':memory:'); return base(c, 'select 1')
print(run(base))
print(run(lambda c, sql: 42), run(lambda c, sql: None), run(lambda c, sql: sql), run(lambda c, sql: c))
print(run(lambda c, sql: other('select 1')))
print(run(closing), run(again)[0], run(reopened)[0])
print(run(lambda c, sql: base(c, 'select 7')))
`, `[[(5,)], 2, (3,), None]
['TypeError', 'TypeError', 'TypeError', None] ['TypeError', 'TypeError', 'TypeError', None] ['TypeError', 'TypeError', 'TypeError', None] ['TypeError', 'TypeError', 'TypeError', None]
['ProgrammingError', 'ProgrammingError', 'ProgrammingError', None]
['ProgrammingError', 'ProgrammingError', 'ProgrammingError', None] ProgrammingError ProgrammingError
[[(7,)], 'ProgrammingError', (7,), None]
`)
}
