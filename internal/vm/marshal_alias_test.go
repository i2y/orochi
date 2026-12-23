package vm

import (
	"testing"
	"unsafe"
)

// TestMarshalKeepsNoData: the bytes objects, strs and code objects that
// marshal.loads makes do not refer to the data that it read, which they would
// keep alive.
func TestMarshalKeepsNoData(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import marshal
data = marshal.dumps((b"bytes of a constant", "a str that is longer than what is inline", compile(
    "def f(a, b, *c): 'a docstring that is longer than what is inline'; return a, b, c", "file", "exec")))
bs, s, mod = marshal.loads(data)
f = mod.co_consts[0]
doc = f.co_consts[0]
`); err != "" {
		t.Fatal(err)
	}
	data := PyBytes_AS_STRING(g.get("data"))
	lo := uintptr(unsafe.Pointer(unsafe.StringData(data)))
	within := func(name, s string) {
		if len(s) == 0 {
			t.Errorf("%s is empty", name)
		} else if p := uintptr(unsafe.Pointer(unsafe.StringData(s))); p >= lo && p < lo+uintptr(len(data)) {
			t.Errorf("%s refers to the data", name)
		}
	}
	within("a bytes object", PyBytes_AS_STRING(g.get("bs")))
	within("a str", asStr(g.get("s")).data)
	within("a docstring", asStr(g.get("doc")).data)
	co := cast[PyCodeObject](g.get("f").O)
	within("the positions", co.coLinetable)
	within("the kinds of the variables", PyBytes_AS_STRING(valueOf(co.coLocalspluskindsObject)))
}
