package vm

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"
)

const dataPartsSource = `
def f(a, b=2, *c):
    "a docstring that is longer than what a str holds itself"
    return a + b, "a text of several words, kept too", b"bytes that are kept", b"b", "short"
class C:
    a_name_of_more_than_eight_letters = 1
    def method(self): return self.a_name_of_more_than_eight_letters, 77777
` + "text = 'words kept with the constant names'\n"

func dataPartsOf(t *testing.T, ts *ThreadState, version int) string {
	t.Helper()
	src := dataPartsSource + strings.Repeat("def g(p): return p.first + p.second(3)\n", 40)
	return strings.Clone(marshalTestDump(t, ts, marshalTestCompile(t, ts, src, "parts.py").value(), version))
}

// inside reports whether s is a part of memory.
func inside(s, memory string) bool {
	at, from := uintptr(unsafe.Pointer(unsafe.StringData(s))), uintptr(unsafe.Pointer(unsafe.StringData(memory)))
	return at >= from && at < from+uintptr(len(memory))
}

// blockOf returns the block of sharedCode that has the instructions of co.
func blockOf(t *testing.T, co *PyCodeObject) string {
	t.Helper()
	sharedCode.Lock()
	defer sharedCode.Unlock()
	for _, b := range sharedCode.blocks {
		if p := b.p.Value(); p != nil && inside(co.instrsData(), unsafe.String(p, b.n)) {
			return unsafe.String(p, b.n)
		}
	}
	t.Fatal("no block has the instructions")
	return ""
}

// eachDataPart calls f for each part that the objects of co can have of its data.
func eachDataPart(co Value, f func(what, part string)) {
	eachObject(co, map[*Object]bool{}, func(v Value) {
		switch {
		case PyCode_Check(v):
			c := asCode(v)
			f("instructions", c.instrsData())
			f("positions", c.linetableData())
			f("kinds", unsafe.String(c.coKindsAt, len(c.kinds())))
		case PyUnicode_Check(v):
			f("str", asStr(v).data)
		case PyBytes_Check(v):
			f("bytes", asBytes(v).obSval)
		}
	})
}

// TestDataPartsLeaveTheData: the code object of a file keeps nothing of the marshal
// data, but one block, which holds each part once and nothing else, and which other
// interpreters share as long as one of them has it.
func TestDataPartsLeaveTheData(t *testing.T) {
	ts := newInitializedThreadState(t)
	data := dataPartsOf(t, ts, Py_MARSHAL_VERSION)
	view := func(data string) Value { return PyMemoryView_FromObject(ts, PyBytes_FromString(data)) }
	load := func(ts *ThreadState, v Value) Value {
		t.Helper()
		co := marshal_loads(ts, NULL, []Value{v}, nil)
		if co.IsNULL() {
			t.Fatal(formatExceptionForPanic(ts))
		}
		return co
	}
	first := load(ts, view(data))
	block := blockOf(t, asCode(first))
	inBlock := 0
	seen := map[*byte]bool{}
	eachDataPart(first, func(what, part string) {
		switch {
		case inside(part, data):
			t.Errorf("the %s %q are a part of the data", what, part)
		case (what == "instructions" || what == "positions") && !inside(part, block):
			t.Errorf("the %s of a function are not in the block", what)
		case inside(part, block) && !seen[unsafe.StringData(part)]:
			seen[unsafe.StringData(part)] = true
			inBlock += len(part)
		}
	})
	if inBlock != len(block) || len(block) >= len(data)*9/10 {
		t.Errorf("the block has %d bytes, its parts %d, the data %d", len(block), inBlock, len(data))
	}
	for _, text := range []string{"a docstring that is longer than what a str holds itself", "a text of several words, kept too", "bytes that are kept"} {
		if strings.Count(block, text) != 1 {
			t.Errorf("the block has %q %d times", text, strings.Count(block, text))
		}
	}
	if strings.Contains(block, "a_name_of_more_than_eight_letters") {
		t.Error("the block has a name, which only some interpreters need of it")
	}

	other := newInitializedThreadState(t)
	if second := load(other, PyMemoryView_FromObject(other, PyBytes_FromString(strings.Clone(data)))); asCode(second).coInstrsAt != asCode(first).coInstrsAt {
		t.Error("two interpreters have two blocks of equal data")
	}
	runtime.KeepAlive(first)
}

// TestDataPartsOfOtherData: a block is taken only for equal parts, whatever the hash
// of the data is.
func TestDataPartsOfOtherData(t *testing.T) {
	const h = 0x1234567890abcdef
	ts := newInitializedThreadState(t)
	content := "bytes"
	keep := func(texts ...string) []*StrObject {
		d := newDataParts(0)
		for _, text := range texts {
			d.addStr(newStrData(text, PyUnicode_1BYTE_KIND, true))
		}
		d.addBytes(newBytesObject(content))
		if d.keep(ts, h) != 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		if got := d.bytes[0].obSval; got != content {
			t.Errorf("the bytes %q are %q now", content, got)
		}
		return d.strs
	}
	a := keep("one text", "another text")
	for _, texts := range [][]string{{"one text", "another text"}, {"one text", "another tex_"}, {"one tex_", "another text"}, {"one text"}, {"one text", "another text", "a third"}} {
		b := keep(texts...)
		for i, s := range b {
			if s.data != texts[i] {
				t.Errorf("the text %q is %q now", texts[i], s.data)
			}
		}
		if same := unsafe.StringData(a[0].data) == unsafe.StringData(b[0].data); same != (len(texts) == 2 && texts[0] == a[0].data && texts[1] == a[1].data) {
			t.Errorf("%q shares the block of %q: %v", texts, []string{a[0].data, a[1].data}, same)
		}
		a = b
	}
	a = keep("one text")
	content = "Bytes"
	if b := keep("one text"); unsafe.StringData(a[0].data) == unsafe.StringData(b[0].data) {
		t.Error("parts with other bytes share a block")
	}
}

// TestDataPartsOfMemoryThatChanges: what marshal.loads has read does not change with
// the memory that it was given.
func TestDataPartsOfMemoryThatChanges(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, sharedCodeSource+`
for given in (bytearray, lambda d: memoryview(bytearray(d)), lambda d: memoryview(bytearray(b"16 bytes before." + d))[16:]):
    memory = given(data)
    mod = marshal.loads(memory)
    memory[:] = b"\xff" * len(memory)
    assert compare() > 35
released = memoryview(data)
released.release()
for wrong, error in ((released, ValueError), (memoryview(data)[::2], BufferError), (memoryview(data)[:-1], EOFError), ("text", TypeError)):
    try:
        marshal.loads(wrong)
    except error:
        continue
    assert False, wrong
`); err != "" {
		t.Error(err)
	}
}

// TestDataPartsReferredToTwice: a bytes object of the data that is the instructions of
// a code object and a constant too moves to the block once, for both.
func TestDataPartsReferredToTwice(t *testing.T) {
	ts := newInitializedThreadState(t)
	data := []byte(dataPartsOf(t, ts, 2)) // without references
	const at = 1 + 5*4
	constant := strings.Index(string(data), "i\xd1\x2f\x01\x00") // 77777
	if data[at] != TYPE_STRING || constant < 0 {
		t.Fatalf("the data has no instructions at %d or no constant (%d)", at, constant)
	}
	data[at] |= FLAG_REF
	copy(data[constant:], "r\x00\x00\x00\x00")
	given := string(data)
	v := marshal_loads_impl(ts, NULL, given, 1)
	if v.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	found := false
	eachObject(v, map[*Object]bool{}, func(o Value) {
		if PyBytes_Check(o) && asBytes(o).obSval == asCode(v).instrsData() {
			found = true
			if inside(asBytes(o).obSval, given) || unsafe.StringData(asBytes(o).obSval) != asCode(v).coInstrsAt {
				t.Error("the instructions and the constant are not one part")
			}
		}
	})
	if !found {
		t.Error("no constant has the instructions")
	}
	if n := strings.Count(blockOf(t, asCode(v)), asCode(v).instrsData()); n != 1 {
		t.Errorf("the block has the instructions %d times", n)
	}
}

// TestDataPartsUnderALimit: the block is asked for like other large memory.
func TestDataPartsUnderALimit(t *testing.T) {
	ts := newInitializedThreadState(t)
	d := newDataParts(0)
	text := newStrData(strings.Repeat("x", 40<<20), PyUnicode_1BYTE_KIND, true)
	d.addStr(text)
	limitMemory(t, 16<<20)
	before := unsafe.StringData(text.data)
	if d.keep(ts, 1) == 0 || formatExceptionForPanic(ts) != "MemoryError" {
		t.Error("a block of 40 MB fits into 16")
	}
	PyErr_Clear(ts)
	if unsafe.StringData(text.data) != before {
		t.Error("the text has moved")
	}
}

// TestCodeDataShared: the interpreters of a process that read the same data
// refer to one copy, which goes when none does.
func TestCodeDataShared(t *testing.T) {
	// Not the data of another test, whose interpreter may not be collected yet.
	source := strings.ReplaceAll(sharedCodeSource, "a constant that", "another constant that")
	data := func() weak.Pointer[byte] {
		var first *byte
		for range 2 {
			g := newGILTest(t)
			if err := g.run(g.ts, source); err != "" {
				t.Fatal(err)
			}
			p := unsafe.StringData(asCode(g.get("mod")).instrsData())
			if first == nil {
				first = p
			} else if p != first {
				t.Error("two interpreters have two copies of the same data")
			}
			if err := g.run(g.ts, "del mod, compare, codes, view; mod2 = marshal.loads(data)"); err != "" {
				t.Fatal(err)
			}
			if p := unsafe.StringData(asCode(g.get("mod2")).instrsData()); p != first {
				t.Error("marshal.loads of a bytes object has another copy of the same data")
			}
			if err := g.run(g.ts, "del mod2, data"); err != "" {
				t.Fatal(err)
			}
		}
		w := weak.Make(first)
		runtime.KeepAlive(first)
		return w
	}()
	for range 20 {
		runtime.GC()
		if data.Value() == nil {
			return
		}
	}
	t.Error("the data is alive when nothing refers to it")
}
