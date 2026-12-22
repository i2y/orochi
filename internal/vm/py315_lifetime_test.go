package vm

import "testing"

// TestSuspendedYieldTemporaries checks that a suspended generator keeps no
// object that CPython's evaluation stack has dropped: the arguments of the
// call whose result it yields, below handlers of every kind. The iterator
// of concurrent.futures.Executor.map is such a generator.
func TestSuspendedYieldTemporaries(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
class O:
    pass
class Box:
    def __init__(self, v):
        self.v = v
    def get(self):
        return self.v
def ident(x):
    return x
def get(box):
    try:
        return box.get()
    finally:
        del box
def boxes():
    return [Box(O()) for i in range(3)]
def plain():
    fs = boxes()
    while fs:
        yield get(fs.pop())
def try_finally():
    fs = boxes()
    try:
        while fs:
            yield get(fs.pop())
    finally:
        fs.clear()
def try_except():
    fs = boxes()
    while fs:
        try:
            yield get(fs.pop())
        except ValueError as e:
            print('ValueError', e)
def nested():
    fs = boxes()
    try:
        try:
            while fs:
                yield get(fs.pop())
        except KeyError:
            pass
        finally:
            x = 1
    finally:
        fs.clear()
class CM:
    def __enter__(self):
        return self
    def __exit__(self, *a):
        return False
def with_():
    fs = boxes()
    with CM():
        while fs:
            yield get(fs.pop())
def expression():
    fs = boxes()
    try:
        while fs:
            yield ident(get(fs.pop())), len(fs), [len(fs)]
    finally:
        fs.clear()
def from_():
    try:
        yield from try_finally()
    finally:
        pass
def handler():
    fs = boxes()
    while fs:
        try:
            raise KeyError
        except KeyError:
            try:
                yield get(fs.pop())
            finally:
                pass
for f in plain, try_finally, try_except, nested, with_, expression, from_, handler:
    alive = []
    for obj in f():
        if type(obj) is tuple:
            obj = obj[0]
        r = weakref.ref(obj)
        del obj
        gc.collect()
        alive.append(r() is not None)
    print(f.__name__, alive)
# throw() and close() still find what the handlers read.
g = try_except()
r = weakref.ref(next(g))
print(type(g.throw(ValueError('thrown'))).__name__)
g.close()
g = nested()
next(g)
try:
    g.throw(OSError('out'))
except OSError as e:
    print(e)
print(list(g))
import concurrent.futures
with concurrent.futures.ThreadPoolExecutor(2) as ex:
    alive = []
    for obj in ex.map(lambda i: O(), range(5)):
        r = weakref.ref(obj)
        del obj
        gc.collect()
        alive.append(r() is not None)
    print(alive)
`)
}

// TestSqliteCloseReleasesLocks checks that close() releases the locks of the
// database when the program has dropped a cursor with rows still to fetch,
// and what the cursors do after the connection is closed: by the program,
// by a function that their statement calls, or by a converter.
func TestSqliteCloseReleasesLocks(t *testing.T) {
	checkSameAsCPython(t, `
import os, shutil, sqlite3, tempfile
d = tempfile.mkdtemp()
path = os.path.join(d, 'a.db')
def show(f):
    try:
        print(f())
    except Exception as e:
        print(type(e).__name__, e)
def second(what):
    c = sqlite3.connect(path, timeout=0)
    try:
        c.execute('create table if not exists u%s(x)' % what)
        c.execute('insert into t values (9)')
        c.commit()
        print(what, 'ok')
    except sqlite3.Error as e:
        print(what, type(e).__name__, e)
    c.close()
try:
    c = sqlite3.connect(path)
    c.execute('create table t(x)')
    c.executemany('insert into t values (?)', [(i,) for i in range(100)])
    c.commit()
    c.execute('select x from t')
    c.close()
    second('select')
    c = sqlite3.connect(path)
    c.execute('PRAGMA journal_mode = wal')
    c.close()
    second('wal')
    c = sqlite3.connect(path)
    c.execute('begin immediate')
    c.execute('insert into t values (1000)')
    next(c.execute('select x from t'))
    c.close()
    second('begin')

    c = sqlite3.connect(path)
    cur = c.execute('select x from t')
    print(next(cur))
    c.close()
    for f in (cur.fetchone, cur.fetchall, cur.close, lambda: next(cur), lambda: cur.execute('select 1')):
        show(f)
    c = sqlite3.connect(path, detect_types=sqlite3.PARSE_COLNAMES)
    def converter(b):
        c.close()
        return b
    sqlite3.register_converter('cc', converter)
    show(lambda: c.execute('select x as "x [cc]", x + 1 from t limit 3').fetchone())
    second('last')

    c = sqlite3.connect(':memory:')
    cur = c.execute('select 1 union select 2 union select 3')
    print(next(cur))
    c.__init__(':memory:')
    show(cur.fetchall)
finally:
    shutil.rmtree(d)
`)
	// CPython crashes here on linux: its connection is gone when the
	// function returns to SQLite.
	out, errOut, _ := runOrochi(`
import os, shutil, sqlite3, tempfile
d = tempfile.mkdtemp()
path = os.path.join(d, 'a.db')
def function(x):
    c.close()
    return x
try:
    c = sqlite3.connect(path)
    c.execute('create table t(x)')
    c.execute('insert into t values (1), (2), (3)')
    c.commit()
    c.close()
    for sql in 'select f(x) from t', 'insert into t values (f(1))':
        c = sqlite3.connect(path)
        c.create_function('f', 1, function)
        try:
            print(c.execute(sql).fetchall())
        except sqlite3.ProgrammingError as e:
            print(e)
        c = sqlite3.connect(path, timeout=0)
        c.execute('delete from t where x = 3')
        c.commit()
        print(c.execute('select count(*) from t').fetchone())
        c.close()
finally:
    shutil.rmtree(d)
`)
	const closed = "Cannot operate on a closed database.\n(2,)\n"
	if want := closed + closed; out != want || errOut != "" {
		t.Errorf("a function closes the connection: %q and %q, want %q", out, errOut, want)
	}
}
