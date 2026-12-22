package vm

import "testing"

// TestIOBaseCloseReleasesFinalizer: IOBase.close() takes the Go finalizer off an
// object of a Python subclass, unless the class has a `closed`, a `__del__` or a
// `__getattribute__` of its own.
func TestIOBaseCloseReleasesFinalizer(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import io, socket
class Plain(io.RawIOBase): pass
class Closed(io.RawIOBase):
    closed = False
class Del(io.RawIOBase):
    def __del__(self): pass
class Sees(io.RawIOBase):
    def __getattribute__(self, name): return super().__getattribute__(name)
a, b = socket.socketpair()
plain, own, dels, sees, sock = Plain(), Closed(), Del(), Sees(), a.makefile("rb", buffering=0)
for f in plain, own, dels, sees, sock: f.close()
a.close(); b.close()
`); err != "" {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"plain": true, "own": false, "dels": false, "sees": false, "sock": true} {
		if got := releasedObjects.has(g.get(name)); got != want {
			t.Errorf("%s: released %v, want %v", name, got, want)
		}
	}
}

func TestIOBaseCloseSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, io
class Plain(io.RawIOBase):
    def close(self):
        print("Plain.close", self.closed)
        super().close()
class Closed(io.RawIOBase):
    closed = False
    def close(self):
        print("Closed.close")
        super().close()
class Del(io.RawIOBase):
    def __del__(self): print("Del.__del__", self.closed); super().__del__()
class Fail(io.RawIOBase):
    def flush(self): raise OSError("flush")
    def close(self):
        print("Fail.close", self.closed)
        super().close()
class Sees(io.RawIOBase):
    def __getattribute__(self, name):
        if name in ("closed", "close"): print("Sees", name)
        return super().__getattribute__(name)
class Open(io.RawIOBase):
    def __getattribute__(self, name):
        return False if name == "closed" else super().__getattribute__(name)
    def close(self):
        print("Open.close")
        super().close()
def f(cls):
    x = cls()
    try: x.close()
    except OSError as e: print("OSError", e)
    x.attr = 1
    print(x.closed, x.attr, gc.is_finalized(x), sorted(vars(x)))
def g(cls): cls()
for cls in Plain, Closed, Del, Fail, Sees, Open:
    print(cls.__name__)
    f(cls); gc.collect()
    print("dropped")
    if cls is not Fail: g(cls); gc.collect()
`)
}
