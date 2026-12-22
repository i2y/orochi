//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// The locks that an ended interpreter held, which others wait for
// (runtime_end.go and sqlite3end.go in internal/vm).

// execSoon runs code and returns its error; it fails the test when the Run
// takes long. ctx cannot be done, so that nothing but the end of the
// interpreter interrupts a wait.
func execSoon(t *testing.T, it *testInterpreter, code string) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- it.Exec(context.Background(), code) }()
	select {
	case err := <-done:
		return err
	case <-time.After(30 * time.Second):
		buf := make([]byte, 1<<20)
		t.Fatalf("the Run does not return\n%s", buf[:runtime.Stack(buf, true)])
		return nil
	}
}

func noSandbox(o *Options) { o.Sandbox, o.Stdlib = nil, stdlib.FS }

// TestMappedFileCutSharedCache ends an interpreter in a function that a
// statement of SQLite calls, with a cache that it shares with another
// interpreter: the statement holds the mutex of the cache.
func TestMappedFileCutSharedCache(t *testing.T) {
	uri := "file:" + filepath.Join(t.TempDir(), "db") + "?cache=shared"
	open := "import sqlite3\nc = sqlite3.connect(" + pyStr(uri) + ", uri=True, isolation_level=None, check_same_thread=False)\n"
	other := startFaultInterpreter(t, noSandbox)
	defer closeSoon(t, other)
	if err := execSoon(t, other, open+"c.execute('create table t(x)'); c.execute('insert into t values (1)')"); err != nil {
		t.Fatal(err)
	}
	for _, wait := range []string{"", "import threading\nstarted = threading.Event()\n" +
		"threading.Thread(target=lambda: (started.set(), c.execute('select count(*) from t').fetchall())).start(); started.wait()\n"} {
		it := startFaultInterpreter(t, noSandbox)
		code := "import sqlite3\nc = sqlite3.connect(" + pyStr(uri) + ", uri=True, check_same_thread=False)\n" +
			"def f(x):\n    time.sleep(0.05); cut()[0]\nc.create_function('f', 1, f)\n"
		if wait != "" {
			code += "threading.Thread(target=lambda: c.execute('select f(x) from t').fetchall()).start(); time.sleep(0.02)\n" + wait + "time.sleep(60)"
		} else {
			code += "c.execute('select f(x) from t').fetchall()"
		}
		err := execSoon(t, it, code)
		if !errors.Is(err, ErrInterpreterEnded) {
			t.Fatalf("error %v", err)
		}
		// Before Close too.
		if err := execSoon(t, other, "assert c.execute('select count(*) from t').fetchall() == [(1,)]"); err != nil {
			t.Errorf("the other interpreter: %v", err)
		}
		checkEnded(t, it, err)
		if err := execSoon(t, other, open+"c.execute('begin immediate'); c.execute('update t set x = 2'); c.execute('commit')\n"+
			"for _ in range(50): sqlite3.connect(':memory:').execute('select 1').fetchall()"); err != nil {
			t.Errorf("the other interpreter after Close: %v", err)
		}
	}
}

// TestMappedFileCutSharedConnection ends an interpreter in a statement whose
// connection another Run waits for.
func TestMappedFileCutSharedConnection(t *testing.T) {
	it := startFaultInterpreter(t, nil)
	if err := it.Exec(context.Background(), `
import sqlite3
c = sqlite3.connect(':memory:', check_same_thread=False)
inside = threading.Event()
def f():
    inside.set(); time.sleep(0.2); cut()[0]
c.create_function('f', 0, f)
`); err != nil {
		t.Fatal(err)
	}
	waiter := make(chan error, 1)
	go func() {
		waiter <- it.Exec(context.Background(), "inside.wait(); c.execute('select 1').fetchall(); print('no')")
	}()
	err := execSoon(t, it, "c.execute('select f()').fetchall()")
	select {
	case err := <-waiter:
		if !errors.Is(err, ErrInterpreterEnded) {
			t.Errorf("the Run that waits: %v", err)
		}
	case <-time.After(30 * time.Second):
		buf := make([]byte, 1<<20)
		t.Fatalf("the Run that waits for the connection does not return\n%s", buf[:runtime.Stack(buf, true)])
	}
	checkEnded(t, it, err)
}

// TestMappedFileCutSQLiteThreads ends interpreters whose threads are in the
// middle of calls of SQLite, which take the mutexes of the process.
func TestMappedFileCutSQLiteThreads(t *testing.T) {
	other := startFaultInterpreter(t, nil)
	defer closeSoon(t, other)
	for i := range 15 {
		it := startFaultInterpreter(t, nil)
		checkEnded(t, it, execSoon(t, it, fmt.Sprintf(`
import sqlite3
def work():
    while True:
        c = sqlite3.connect(':memory:')
        c.execute('create table t(x)')
        c.executemany('insert into t values (?)', [(b'x' * 3000,)] * 20)
        c.execute('select x from t').fetchmany(3)
        c.close()
for _ in range(6): threading.Thread(target=work).start()
time.sleep(0.02 + %d * 0.001); cut()[0]
`, i)))
		if err := execSoon(t, other, "import sqlite3; c = sqlite3.connect(':memory:'); c.execute('create table t(x)'); c.executemany('insert into t values (?)', [(b'x' * 9000,)] * 50); c.close()"); err != nil {
			t.Fatalf("the other interpreter: %v", err)
		}
	}
}

// TestMappedFileCutSQLiteLater ends an interpreter while a thread that has not
// used SQLite yet holds the GIL. The thread uses a connection before it looks
// whether the interpreter has ended: the database is still open then, and
// closed when the thread has ended, before Close.
func TestMappedFileCutSQLiteLater(t *testing.T) {
	path := pyStr(filepath.Join(t.TempDir(), "db"))
	other := startFaultInterpreter(t, noSandbox)
	defer closeSoon(t, other)
	if err := execSoon(t, other, "import sqlite3; o = sqlite3.connect("+path+", isolation_level=None, check_same_thread=False); o.execute('create table t(x)')"); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		var it *testInterpreter
		var held atomic.Bool
		goOn, used := make(chan struct{}), make(chan string, 1)
		hold := Func("hold", func(th *Thread, args Args) (Object, error) {
			held.Store(true)
			for !vm.PyInterpreterState_HasEnded(it.vmInterp) {
				time.Sleep(time.Millisecond)
			}
			<-goOn
			v, err := th.Attr(args.Arg(0), "in_transaction")
			if err != nil {
				used <- err.Error()
				return None, nil
			}
			text, _ := th.Repr(v)
			used <- text
			return None, nil
		})
		it = startFaultInterpreter(t, func(o *Options) {
			noSandbox(o)
			o.Modules = []*Module{NewModule("host", Members{"hold": hold})}
		})
		// The thread takes the GIL when the hash releases it, and the fault
		// comes at the half of the memory.
		err := execSoon(t, it, `
import _thread, hashlib, host, sqlite3
db = sqlite3.connect(`+path+`, isolation_level=None, check_same_thread=False)
db.execute('begin exclusive')
size = 128 << 20
f, m = mapped(size // P)
f.truncate(size // 2)
_thread.start_new_thread(host.hold, (db,))
hashlib.sha256(m)
`)
		if !errors.Is(err, ErrInterpreterEnded) {
			t.Fatalf("error %v", err)
		}
		if !held.Load() {
			closeSoon(t, it)
			continue // the thread was late
		}
		if err := execSoon(t, other, "o.execute('pragma busy_timeout = 100')\ntry: o.execute('begin exclusive')\nexcept sqlite3.OperationalError: pass\nelse: o.execute('rollback'); raise Exception('closed')"); err != nil {
			t.Errorf("the database under a thread that can use it: %v", err)
		}
		close(goOn)
		if got := <-used; got != "True" {
			t.Errorf("in_transaction: %s", got)
		}
		if err := execSoon(t, other, "o.execute('pragma busy_timeout = 20000'); o.execute('begin exclusive'); o.execute('rollback')"); err != nil {
			t.Errorf("the database after the thread: %v", err)
		}
		checkEnded(t, it, err)
		return
	}
	t.Error("the thread never had the GIL when the interpreter ended")
}

// TestMappedFileCutSubinterpreterContext ends interpreters in a
// subinterpreter, which has the cancellation of the Run then: nothing of it
// stays.
func TestMappedFileCutSubinterpreterContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	round := func(code string) {
		it := startFaultInterpreter(t, nil)
		if err := it.Exec(context.Background(), "PRELUDE = 'RW = ' + repr(RW) + '\\n' + "+pyStr(faultPrelude)); err != nil {
			t.Fatal(err)
		}
		checkEnded(t, it, it.Exec(ctx, "from concurrent import interpreters; i = interpreters.create(); i.exec(PRELUDE + "+pyStr(code)+")"))
	}
	codes := []string{"time.sleep(0.001); cut()[0]", "import hashlib; hashlib.sha256(cut())",
		"import sqlite3; c = sqlite3.connect(':memory:'); c.create_function('f', 0, lambda: cut()[0]); c.execute('select f()').fetchall()"}
	for _, code := range codes {
		round(code)
	}
	runtime.GC()
	fds, goroutines := openFDs(), runtime.NumGoroutine()
	for range 5 {
		for _, code := range codes {
			round(code)
		}
	}
	for i := 0; i < 200 && (openFDs() > fds || runtime.NumGoroutine() > goroutines); i++ {
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
	if n := openFDs(); n > fds {
		t.Errorf("%d open descriptors, before %d", n, fds)
	}
	if n := runtime.NumGoroutine(); n > goroutines {
		buf := make([]byte, 1<<20)
		t.Errorf("%d goroutines, before %d\n%s", n, goroutines, buf[:runtime.Stack(buf, true)])
	}
}
