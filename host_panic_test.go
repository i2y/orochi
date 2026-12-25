//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/stdlib"
)

// What a panic of the host's Go code, which the host recovers, leaves of an
// interpreter that goes on (runtime_unwind.go in internal/vm).

// recovered runs code and returns the panic that leaves the Run, or its error.
func recovered(t *testing.T, it *testInterpreter, code string) (r any, err error) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { r = recover() }()
		err = it.Exec(context.Background(), code)
	}()
	select {
	case <-done:
	case <-time.After(hangTime):
		t.Fatalf("the Run does not return\n%s\n%s", code, goroutineStacks())
	}
	return r, err
}

// panicModule is a module host whose panic function panics with "mine" at the
// call with the number that arm got, counted from 1.
func panicModule() *Module {
	at := 0
	return NewModule("host", Members{
		"arm": FuncOf("arm", func(n int) { at = n }),
		"panic": Func("panic", func(th *Thread, args Args) (Object, error) {
			if at--; at == 0 {
				panic("mine")
			}
			return th.NewInt(0), nil
		}),
	})
}

// sqliteCallbackCases are the ways in which SQLite calls a function of the program,
// f, in statements that read and that write: the set-up and the statement.
var sqliteCallbackCases = []struct{ name, setup, sql string }{
	{"function", "c.create_function('f', 1, f)", "select f(a) from t"},
	{"function in an update", "c.create_function('f', 1, f)", "update t set a = a + 10 + f(b)"},
	{"function in a RETURNING clause", "c.create_function('f', 1, f)", "insert into t values (9, 9) returning f(a)"},
	{"aggregate step", "class A:\n  def step(self, x): f()\n  def finalize(self): return 1\nc.create_aggregate('f', 1, A)", "select f(a) from t"},
	{"aggregate finalize", "class A:\n  def step(self, x): pass\n  def finalize(self): return f()\nc.create_aggregate('f', 1, A)", "select f(a) from t group by b"},
	{"window", "class A:\n  step = inverse = lambda self, x: f()\n  def value(self): return f()\n  finalize = value\nc.create_window_function('f', 1, A)",
		"select f(a) over (order by a rows between 1 preceding and 1 following) from t"},
	{"collation", "c.create_collation('f', f)", "select a from t order by cast(a as text) collate f"},
	{"index with a collation", "c.create_collation('f', f)", "create index j on t(cast(a as text) collate f)"},
	{"trace", "c.set_trace_callback(f)", "insert into t values (9, 9)"},
	{"progress", "c.set_progress_handler(f, 1)", "update t set a = a + 10"},
	{"progress in a VACUUM", "c.set_progress_handler(f, 1)", "vacuum"},
	{"authorizer", "c.set_authorizer(f)", "update t set a = a + 10"},
	{"authorizer of a table", "c.set_authorizer(f)", "create virtual table v using fts5(a)"},
	{"authorizer of ALTER TABLE", "c.set_authorizer(f)", "alter table t rename a to y"},
}

const sqliteCallbackPrelude = `
import gc, host, sqlite3
def connect(): return sqlite3.connect(DB, uri=True, isolation_level=None, check_same_thread=False, timeout=0)
c = connect()
if not c.execute("select 1 from sqlite_schema").fetchall():
    c.executescript("create table t(a, b); create index i on t(b); insert into t values (1, 1), (2, 2), (3, 3), (4, 4)")
def f(*args): return host.panic()
`

// sqliteCallbackAfter uses the database after the panic, with the connection and
// with another one.
const sqliteCallbackAfter = `
host.arm(0)
c.set_trace_callback(None); c.set_progress_handler(None, 0); c.set_authorizer(None); c.create_collation('f', lambda a, b: 0)
def rows(c): return c.execute("select a, b from t order by b").fetchall()
want = [(1, 1), (2, 2), (3, 3), (4, 4)]
assert not c.in_transaction, 'in a transaction'
assert rows(c) == want, rows(c)
o = connect()
assert rows(o) == want, rows(o)
for x in o, c:
    x.execute("begin immediate"); x.execute("insert into t values (5, 5)"); x.execute("rollback")
    assert x.execute("pragma integrity_check").fetchall() == [('ok',)]
c.close(); o.close(); del c, o, x
`

// TestSQLiteHostPanic checks a panic of the host in each function that SQLite calls:
// the statement is undone, and its connection, the others of the database and the end
// of the interpreter go on as after an exception.
func TestSQLiteHostPanic(t *testing.T) {
	for _, db := range []string{"%s/%d.db", "file:%s/%d.db?cache=shared"} {
		it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
		dir := t.TempDir()
		for i, tt := range sqliteCallbackCases {
			setup := "DB = " + pyStr(fmt.Sprintf(db, dir, i)) + sqliteCallbackPrelude + tt.setup + "\n"
			panics := 0
			for n := 1; ; n++ {
				if n > 20 {
					n += n / 4
				}
				r, err := recovered(t, it, setup+fmt.Sprintf(`
host.arm(%d)
try: c.execute("begin") if "vacuum" != %q else None; c.execute(%q).fetchall(); c.execute("rollback") if c.in_transaction else None
except BaseException as e: print("handler", repr(e), flush=True)
finally: print("finally", flush=True)
`, n, tt.sql, tt.sql))
				if r == nil {
					if err != nil || it.stdout.String() != "finally\n" {
						t.Errorf("%s, call %d: %v\n%s", tt.name, n, err, it.stdout.String())
					}
					it.stdout.Reset()
					break
				}
				panics++
				if r != "mine" || it.stdout.Len() != 0 || it.stderr.Len() != 0 {
					t.Errorf("%s, call %d: panic %v\n%s%s", tt.name, n, r, it.stdout.String(), it.stderr.String())
				}
				it.stdout.Reset()
				it.stderr.Reset()
				if r, err := recovered(t, it, "if c.in_transaction: c.execute('rollback')\n"+sqliteCallbackAfter); r != nil || err != nil {
					t.Fatalf("%s, after the panic of call %d: panic %v, error %v", tt.name, n, r, err)
				}
			}
			if panics == 0 {
				t.Errorf("%s: the function is not called", tt.name)
			}
		}
		closeSoon(t, it)
	}
}

// TestSQLiteHostPanicLeftOpen checks the end of an interpreter after such a panic
// when nothing has closed the connection.
func TestSQLiteHostPanicLeftOpen(t *testing.T) {
	db := pyStr("file:" + t.TempDir() + "/db?cache=shared")
	other := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
	defer closeSoon(t, other)
	if err := other.Exec(context.Background(), "DB = "+db+sqliteCallbackPrelude); err != nil {
		t.Fatal(err)
	}
	for _, after := range []string{"pass", "del c; gc.collect()", "class D:\n  def __del__(self, c=c): c.execute('select 1').fetchall()\nd = D()"} {
		it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
		r, err := recovered(t, it, "DB = "+db+sqliteCallbackPrelude+"c.execute('begin'); c.create_function('f', 1, f); host.arm(3); c.execute('update t set a = f(b)')")
		if r != "mine" {
			t.Errorf("panic %v, error %v", r, err)
		}
		if _, err := recovered(t, it, after); err != nil {
			t.Errorf("%s: %v", after, err)
		}
		closeSoon(t, it)
		if r, err := recovered(t, other, "import gc\nc = connect()"+sqliteCallbackAfter); r != nil || err != nil {
			t.Errorf("%s: another interpreter: panic %v, error %v", after, r, err)
		}
	}
}

// TestSQLiteHostPanicOfThread calls SQLite with the Thread, without Python code
// around the call: the panic leaves the call of the Thread.
func TestSQLiteHostPanicOfThread(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
	defer closeSoon(t, it)
	var r any
	err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec("DB = ':memory:'" + sqliteCallbackPrelude + "c.create_function('f', 1, f)\nhost.arm(2)\nexecute = c.execute"); err != nil {
			return err
		}
		execute, err := th.Eval("execute")
		if err != nil {
			return err
		}
		func() {
			defer func() { r = recover() }()
			_, err := th.Call(execute, th.NewStr("update t set a = f(b)"))
			t.Errorf("the call returns: %v", err)
		}()
		return th.Exec("host.arm(0)\nassert c.execute('select a from t order by a').fetchall() == [(1,), (2,), (3,), (4,)]")
	})
	if r != "mine" || err != nil {
		t.Errorf("panic %v, error %v", r, err)
	}
}

// TestSQLiteInternalError makes a mistake in each function that SQLite calls: the
// interpreter ends, and another one goes on with the database, whose cache they
// share.
func TestSQLiteInternalError(t *testing.T) {
	other := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
	defer closeSoon(t, other)
	dir := t.TempDir()
	for i, tt := range sqliteCallbackCases {
		for _, n := range []int{1, 2} {
			db := "DB = " + pyStr(fmt.Sprintf("file:%s/%d.db?cache=shared", dir, i)) + sqliteCallbackPrelude
			if err := other.Exec(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			it := startTestInterpreter(t, func(o *Options) { o.Stdlib, o.Modules = stdlib.FS, []*Module{panicModule()} })
			_, err := recovered(t, it, db+fmt.Sprintf(`
import _mistake
calls = 0
def f(*args):
    global calls
    calls += 1
    if calls == %d: _mistake.pointer()
    return 0
%s
c.execute(%q).fetchall()
_mistake.fatal() # it is not called as often
`, n, tt.setup, tt.sql))
			var mistake *InternalError
			if !errors.As(err, &mistake) || !strings.Contains(err.Error(), "nil pointer") && n == 1 {
				t.Errorf("%s: %v", tt.name, err)
			}
			if strings.Contains(err.Error(), "nil pointer") {
				// Before Close too.
				if r, err := recovered(t, other, sqliteCallbackAfter); r != nil || err != nil {
					t.Fatalf("%s: another interpreter: panic %v, error %v", tt.name, r, err)
				}
			}
			closeSoon(t, it)
		}
	}
}
