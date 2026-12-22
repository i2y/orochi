//go:build (darwin || linux) && !orochi_nosqlite && !orochi_nossl

package vm

import (
	"fmt"
	"runtime"
	"testing"
	"time"
	"weak"
)

// interpStatesUse is code that makes the states of the modules that keep one
// per interpreter, and changes what some of them hold.
const interpStatesUse = `
import array, csv, functools, io, lzma, os, queue, select, socket, sqlite3, ssl, struct, sys, time, zlib
import xml.etree.ElementTree as ET, xml.parsers.expat as expat
errors = (struct.error, zlib.error, csv.Error, lzma.LZMAError, queue.Empty, sqlite3.Error, ssl.SSLEOFError,
    ET.ParseError, expat.ExpatError, io.UnsupportedOperation)
def held():
    return (csv.field_size_limit(), csv.list_dialects(), socket.getdefaulttimeout(), len(sqlite3.adapters),
        sys.gettrace() is None)
before = held()
csv.field_size_limit(77)
csv.register_dialect('mine', delimiter=';')
socket.setdefaulttimeout(2.5)
sqlite3.register_adapter(complex, lambda c, errors=errors: str(c))
sys.settrace(lambda *args, errors=errors: None)
after = held()
sys.settrace(None)
class Partial(functools.partial): pass
assert Partial(int, base=2)('11') == 3
assert array.array('i', [1, 2])[1:] == array.array('i', [2])
assert list(csv.reader(['a;b'], 'mine')) == [['a', 'b']]
assert zlib.decompress(zlib.compress(b'x' * 99)) == b'x' * 99
assert lzma.decompress(lzma.compress(b'x' * 99)) == b'x' * 99
assert struct.unpack('<i', struct.pack('<i', -5)) == (-5,)
assert ET.fromstring('<a><b/></a>')[0].tag == 'b'
assert os.stat('/').st_mode and time.localtime(0).tm_year in (1969, 1970)
q = queue.SimpleQueue(); q.put(errors); q.get()
con = sqlite3.connect(':memory:'); assert con.execute('select ?', (1j,)).fetchone() == ('1j',); con.close()
assert select.select([], [], [], 0) == ([], [], [])
os.register_at_fork(after_in_child=lambda errors=errors: None)
`

// TestInterpreterModuleStates checks that each interpreter has its own states
// of the extension modules, and that they end with it: the objects in them,
// which lead back to the modules, do not keep the interpreter in memory.
func TestInterpreterModuleStates(t *testing.T) {
	var ended []weak.Pointer[Interpreter]
	func() {
		main, _ := newSubinterpRun(t)
		run := main.interp.runtime
		for i := range 2 {
			sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
			if e := subinterpExec(sub, interpStatesUse); e != "" {
				t.Fatalf("subinterpreter %d: %s", i, e)
			}
			for _, c := range [][2]string{
				{"before", "(131072, ['excel', 'excel-tab', 'unix'], None, 2, True)"},
				{"after", "(77, ['excel', 'excel-tab', 'unix', 'mine'], 2.5, 3, False)"},
			} {
				if got := subinterpEval(t, sub, c[0]); got != c[1] {
					t.Errorf("subinterpreter %d: the states %s the change: %s, want %s", i, c[0], got, c[1])
				}
			}
			ended = append(ended, weak.Make(sub.interp))
			Py_EndInterpreter(sub)
			if _PyThreadState_Swap(run, nil, main) != nil {
				t.Fatal("_PyThreadState_Swap returned a thread state for none")
			}
		}
	}()
	alive := func() (ids []string) {
		for i, w := range ended {
			if w.Value() != nil {
				ids = append(ids, fmt.Sprint(i))
			}
		}
		return ids
	}
	for range 50 {
		if runtime.GC(); alive() == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("the ended subinterpreters %v are still in memory", alive())
}
