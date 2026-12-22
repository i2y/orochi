package vm

import "testing"

// TestGetterRecursion reads attributes whose getters ask the object that the
// object holds, which is the object itself. orochi: CPython has no check
// there and crashes; before the getters were counted as recursive calls, Go
// ended the process ("goroutine stack exceeds 1000000000-byte limit").
func TestGetterRecursion(t *testing.T) {
	got, gotErr, status := runOrochi(`
import gc, io, weakref
class O:
    closed = False
    def readable(self): return True
    writable = readable
    def close(self): pass
    flush = close
class Methods:
    def readable(self): return True
    writable = readable
    def seekable(self): return False
    def tell(self): return 0
class Reader(Methods, io.BufferedReader): pass
class Writer(Methods, io.BufferedWriter): pass
class Pair(Methods, io.BufferedRWPair): pass
class Text(Methods, io.TextIOWrapper): pass
def reader():
    r = Reader(O()); r.__init__(r); return r
def writer():
    w = Writer(O()); w.__init__(w); return w
def pair():
    p = Pair(O(), O()); p.__init__(p, p); return p
def text():
    t = Text(io.BytesIO(), encoding='utf-8'); t.__init__(t, encoding='utf-8'); return t
def prop():
    p = property(len); p.__init__(p); return p
for make, names in [(reader, ('closed', 'name', 'mode')), (writer, ('closed', 'name', 'mode')),
                    (pair, ('closed',)), (text, ('closed', 'name')), (prop, ('__name__',))]:
    for name in names:
        x = make()
        try:
            print(getattr(x, name))
        except RecursionError as e:
            print(make.__name__, name, e)
        if make not in (prop, pair):
            # The finalizer asks for closed, and lets the object go. (A pair
            # is a cycle of three objects with finalizers, which stay until
            # the exit.)
            r = weakref.ref(x)
            del x
            gc.collect()
            if r() is not None: print('kept', make.__name__, name)
`)
	want := `reader closed maximum recursion depth exceeded
reader name maximum recursion depth exceeded
reader mode maximum recursion depth exceeded
writer closed maximum recursion depth exceeded
writer name maximum recursion depth exceeded
writer mode maximum recursion depth exceeded
pair closed maximum recursion depth exceeded
text closed maximum recursion depth exceeded
text name maximum recursion depth exceeded
prop __name__ maximum recursion depth exceeded
`
	if got != want || gotErr != "" || status != 0 {
		t.Errorf("exit status %d, stderr:\n%s\ngot:\n%s\nwant:\n%s", status, gotErr, got, want)
	}
}
