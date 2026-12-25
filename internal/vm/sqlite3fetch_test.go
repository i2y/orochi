//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"runtime"
	"strings"
	"testing"
)

// waitsInColumnType reports whether a thread waits for the mutex of its connection in
// sqlite3_column_type.
func waitsInColumnType() bool {
	buf := make([]byte, 1<<22)
	for stack := range strings.SplitSeq(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(stack, ".Xsqlite3_column_type(") && strings.Contains(stack, ".sqliteMutexWait(") {
			return true
		}
	}
	return false
}

// TestSqliteFetchReleasesGIL reads a row while another thread is in a function that a
// statement of the same connection calls, and which returns only after the fetch
// waits for the mutex of the connection in sqlite3_column_type. The function needs
// the GIL to return and so to give the mutex up: the wait has released it, in a
// thread, in a finalizer, in a subinterpreter with a GIL of its own and in one that
// shares it, and when the interpreter ends meanwhile.
func TestSqliteFetchReleasesGIL(t *testing.T) {
	const setup = `
import gc, sqlite3, sys, threading
con = sqlite3.connect(':memory:', check_same_thread=False, isolation_level=None)
con.execute('create table t(a, b)')
con.executemany('insert into t values (?, ?)', [(1, 'x'), (None, b'y'), (2.5, 'z')])
rows = con.execute('select a, b from t')
con.create_function('hold', 0, hold)
got = []
def fetch(): got.append(rows.fetchone())
class D:
    def __del__(self): fetch()
def drop():
    d = D(); del d
    while not got: gc.collect()
holder = threading.Thread(target=lambda: con.execute('select hold()').fetchall(), daemon=DAEMON)
holder.start(); inside()
`
	const check = `
holder.join()
assert got + rows.fetchall() == [(1, 'x'), (None, b'y'), (2.5, 'z')], got
`
	isolated, shared := _PyInterpreterConfig_INIT(), _PyInterpreterConfig_LEGACY_INIT()
	for _, test := range []struct {
		name string
		sub  *PyInterpreterConfig
		ends bool
		src  string
	}{
		{name: "thread", src: "other = threading.Thread(target=fetch); other.start(); other.join()"},
		{name: "main thread", src: "fetch()"},
		{name: "finalizer", src: "drop()"},
		{name: "isolated subinterpreter", sub: &isolated, src: "fetch()"},
		{name: "subinterpreter that shares the GIL", sub: &shared, src: "fetch()"},
		{name: "end of the interpreter", ends: true, src: "threading.Thread(target=fetch, daemon=True).start(); waits()"},
	} {
		t.Run(test.name, func(t *testing.T) {
			main, _ := newSubinterpRun(t)
			ts := main
			if test.sub != nil {
				ts = newSubinterp(t, main, *test.sub)
			}
			inside, leave := make(chan struct{}), make(chan struct{})
			blocks := func(f func()) methNoargs {
				return func(ts *ThreadState, _ Value) Value {
					save := PyEval_SaveThread(ts)
					defer PyEval_RestoreThread(save)
					f()
					return Py_None
				}
			}
			waits := func() {
				if !comesTrue(waitsInColumnType) {
					t.Error("the fetch does not wait in sqlite3_column_type")
				}
			}
			for _, ml := range []*PyMethodDef{
				{MlName: "hold", MlFlags: METH_NOARGS, MlMeth: blocks(func() { close(inside); <-leave })},
				{MlName: "inside", MlFlags: METH_NOARGS, MlMeth: blocks(func() { <-inside })},
				{MlName: "waits", MlFlags: METH_NOARGS, MlMeth: blocks(waits)},
			} {
				if PyDict_SetItemString(ts, PyEval_GetBuiltins(ts), ml.MlName, PyCFunction_NewEx(ml, NULL, NULL)) < 0 {
					t.Fatal(formatExceptionForPanic(ts))
				}
			}
			daemon := "False"
			if test.ends {
				daemon = "True"
			}
			if exc := subinterpExec(ts, strings.Replace(setup, "DAEMON", daemon, 1)); exc != "" {
				t.Fatal(exc)
			}
			opened := make(chan struct{})
			go func() {
				defer close(opened)
				if !test.ends {
					waits()
					close(leave)
				}
			}()
			if exc := subinterpExec(ts, test.src); exc != "" {
				t.Error(exc)
			}
			<-opened
			if test.ends {
				Py_FinalizeEx(main) // with both threads where they are
				close(leave)
				return
			}
			if exc := subinterpExec(ts, check); exc != "" {
				t.Error(exc)
			}
			if test.sub != nil {
				Py_EndInterpreter(ts)
				_PyThreadState_Swap(main.interp.runtime, nil, main)
			}
		})
	}
}
