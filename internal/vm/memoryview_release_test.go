//go:build darwin || linux

package vm

import "testing"

// TestMemoryviewReleaseMethod: __release_buffer__ of a program's class is called when the
// last view of an object is dropped without release().
func TestMemoryviewReleaseMethod(t *testing.T) {
	checkSameAsCPython(t, `
import gc, struct
log = []
class E:
    def __init__(self, name): self.name = name; self.data = bytearray(b"abcdef")
    def __buffer__(self, flags): return memoryview(self.data)
    def __release_buffer__(self, view): log.append((self.name, view.tobytes()[:2]))
class B(bytearray):
    def __buffer__(self, flags): return super().__buffer__(flags)
    def __release_buffer__(self, view): log.append(("B", view.tobytes()[:2])); super().__release_buffer__(view)
class P(bytearray):
    def __release_buffer__(self, view): log.append(("P", view.tobytes()[:2])); super().__release_buffer__(view)
def show(what): gc.collect(); print(what, log); log.clear()
def drop(o): memoryview(o)
for o in E("one"), B(b"two"), P(b"three"):
    drop(o); show("dropped")
    m = memoryview(o); s = m[1:]; del m; show("a slice is left"); del s; show("none is left")
    m = memoryview(o); m.release(); del m; show("released")
    with memoryview(o) as m: pass
    del m; show("with")
    def f(): m = memoryview(o); return [m, m.cast("B"), m.toreadonly()]
    l = f(); l.pop(); show("two of three are left"); l.clear(); show("none is left")
for o in B(b"four"), P(b"five"):
    drop(o); gc.collect(); o.append(1); print(o); log.clear()
def last(): return memoryview(E("last"))
last(); show("with its object")
class Bad(E):
    def __release_buffer__(self, view): log.append("bad"); raise ValueError("bad")
drop(Bad("bad")); show("raises")
class Print(E):
    def __release_buffer__(self, view): print("at the exit", self.name)
atexit = memoryview(Print("kept"))
`)
}

// TestMemoryviewReleaseAtExit: the __del__ of an object whose view is alive at the exit
// runs before its __release_buffer__, as CPython's collector calls every __del__ first.
func TestMemoryviewReleaseAtExit(t *testing.T) {
	checkSameAsCPython(t, `
class B:
    data = bytearray(8)
    def __buffer__(self, flags, memoryview=memoryview): return memoryview(self.data)
    def __release_buffer__(self, view, print=print): print("release")
    def __del__(self, print=print): print("del")
b = B(); view = memoryview(b)
`)
}

// A view that release() has ended says no more than that, whatever has become
// of the bytearray since.
func TestReleasedViewText(t *testing.T) {
	checkSameAsCPython(t, lendPrologue+`
def f():
    b = bytearray(range(20)); m = memoryview(b); x = memoryview(b)
    with x: x[2:6] = x[4:8]
    m.release()
    b.clear()
    print(t(len, x)); print(t(lambda: x[0])); print(t(x.tobytes))
f()
`)
}
