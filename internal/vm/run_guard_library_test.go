//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"path/filepath"
	"reflect"
	"testing"
	"unsafe"

	"modernc.org/libc"
	"modernc.org/libc/sys/types"
	sqlite3 "modernc.org/sqlite/lib"
)

//go:linkname sqlite_seh_try modernc.org/sqlite/lib._modernc_seh_try
func sqlite_seh_try(tls *libc.TLS, pWal, xBody, pArg, xOnFault uintptr) int32

// TestPanicOriginSQLite checks whose a panic is that SQLite recovers and raises again: a
// mistake in a function of orochi that it calls, or one in its own C code.
func TestPanicOriginSQLite(t *testing.T) {
	tls := libc.NewTLS()
	defer tls.Close()
	for want, body := range map[panicOrigin]func(tls *libc.TLS, _, _ uintptr) int32{
		panicOfOrochi: func(*libc.TLS, uintptr, uintptr) int32 { mistake(); return 0 },
		panicOfSQLite: func(tls *libc.TLS, _, _ uintptr) int32 { return sqlite3.Xsqlite3_value_int(tls, 0) },
	} {
		func() {
			defer func() {
				r := recover()
				if origin, frame := panic_origin(r); origin != want {
					t.Errorf("%v: origin %d, not %d, by %s", r, origin, want, frame.Function)
				}
			}()
			sqlite_seh_try(tls, 0, sqliteCFuncPointer(body), 0, 0)
		}()
	}
}

// TestGuardHostSQLite: a boundary that keeps the panics of the host's leaves one of SQLite's
// C code what it is, for the next one too.
func TestGuardHostSQLite(t *testing.T) {
	ts := newGuardedThreadState(t)
	tls := libc.NewTLS()
	defer tls.Close()
	panics := func() { sqlite3.Xsqlite3_value_int(tls, 0) }
	for name, f := range map[string]func(){
		"thread": func() { PyThreadState_GuardHost(ts, panics) },
		"all":    func() { PyRuntime_GuardHost(panics) },
		"both":   func() { PyRuntime_GuardHost(func() { PyThreadState_GuardHost(ts, panics) }) },
	} {
		func() {
			defer func() {
				r := recover()
				if origin, frame := panic_origin(r); r == nil || origin != panicOfSQLite {
					t.Errorf("%s: %v, origin %d, by %s", name, r, origin, frame.Function)
				}
			}()
			f()
		}()
	}
	if PyInterpreterState_HasEnded(ts.interp) {
		t.Error("the run has ended")
	}
}

// TestSQLiteMistakeRaisedAgain makes a mistake in a function of orochi that SQLite calls
// where it recovers panics and raises them again: the run ends, and another one can use
// the database.
func TestSQLiteMistakeRaisedAgain(t *testing.T) {
	path := PyUnicode_FromString(filepath.Join(t.TempDir(), "x.db"))
	const program = `
import sqlite3
c = sqlite3.connect(module, timeout=60)
here()
c.execute("pragma journal_mode=wal")
c.execute("create table if not exists t (a)")
c.execute("insert into t values (1)")
c.commit()
c.close()
`
	ts := newInitializedGuardedThreadState(t)
	PyEval_SaveThread(ts)
	var mmap uintptr
	within(t, "the thread", codeRun(ts, program, path, func(*ThreadState) {
		mmap = sqliteSyscalls.mmap
		sqliteSyscalls.mmap = sqliteCFuncPointer(func(*libc.TLS, uintptr, types.Size_t, int32, int32, int32, types.Off_t) uintptr {
			mistake()
			return 0
		})
	}))
	sqliteSyscalls.mmap = mmap
	checkMistake(t, ts)
	returns(t, func() { PyRuntime_CloseEnded(ts) })

	other := newInitializedThreadState(t)
	PyEval_SaveThread(other)
	if r := within(t, "another run", codeRun(other, program, path, func(*ThreadState) {})); r != nil {
		t.Errorf("another run: %v", r)
	}
}

// TestCompressorWorkerMistake makes a mistake on a goroutine of a compressor with
// workers, while the thread waits for it: the run ends, and the thread too.
func TestCompressorWorkerMistake(t *testing.T) {
	ts := newInitializedGuardedThreadState(t)
	PyEval_SaveThread(ts)
	compressors := make(chan *zstdCompressor, 1)
	module := PyCFunction_NewEx(&PyMethodDef{MlName: "module", MlFlags: METH_O, MlMeth: methO(func(_ *ThreadState, _, c Value) Value {
		compressors <- zstdCompressor_CAST(c)
		return Py_None
	})}, NULL, NULL)
	r := within(t, "the thread", codeRun(ts, `
import _zstd
c = _zstd.ZstdCompressor(options={_zstd.ZSTD_c_nbWorkers: 2, _zstd.ZSTD_c_checksumFlag: 1})
c.compress(b"x" * 1000, c.CONTINUE)
module(c)
here()
try:
    c.compress(b"x" * 1000, c.FLUSH_BLOCK)
finally:
    module(c)
`, module, func(*ThreadState) {
		// A length that cannot be, in the state of the checksum of the workers.
		serial := reflect.ValueOf((<-compressors).cctx).Elem().FieldByName("mtctx").Elem().FieldByName("serial")
		*(*int)(unsafe.Pointer(serial.FieldByName("xxhState").FieldByName("memsize").UnsafeAddr())) = -1000
	}))
	if len(compressors) != 0 {
		t.Error("Python code ran after the mistake")
	}
	if f := PyInterpreterState_Fault(ts.interp); f == nil || !PyInterpreterState_HasEnded(ts.interp) {
		t.Fatalf("the run has not ended: %v", r)
	} else if want := "zstd.XXH64_update ("; len(f.Where) < len(want) || f.Where[:len(want)] != want {
		t.Errorf("the fault is at %s\n%s", f.Where, f.Stack)
	}
	returns(t, func() { PyRuntime_CloseEnded(ts) })
}
