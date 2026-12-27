package vm

import (
	"strings"
	"testing"
)

// TestMarshalTupleSizes: a tuple that marshal reads grows with its items, and has
// no more room than for them at the end.
func TestMarshalTupleSizes(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, n := range []int{0, 1, 16, 17, 255, 256, 1023, 1024, 1025, 2047, 2048, 2049, 3000, 4096, 4097, 10000} {
		want := newTupleObject(n)
		for i := range want.ObItem {
			want.ObItem[i] = MakeInt(int64(i))
		}
		data := marshalTestDump(t, ts, want.value(), Py_MARSHAL_VERSION)
		read := func(from string, v Value) {
			if v.IsNULL() {
				t.Fatalf("%d items from %s: %s", n, from, marshalTestError(ts))
			}
			got := asTuple(v).ObItem
			if len(got) != n || n > 16 && cap(got) != n {
				t.Fatalf("%d items from %s: %d with room for %d", n, from, len(got), cap(got))
			}
			for i, item := range got {
				if !Is(item, want.ObItem[i]) {
					t.Fatalf("%d items from %s: item %d is another", n, from, i)
				}
			}
		}
		read("a str", PyMarshal_ReadObjectFromString(ts, data))
		read("a file", PyMarshal_ReadObjectFromFile(ts, strings.NewReader(data)))
	}
}

// TestMarshalTuplesInTuples: large tuples in a large tuple are read whole, both the
// one for which the data that is left can hold all items and the last one, which
// seems to claim more than that.
func TestMarshalTuplesInTuples(t *testing.T) {
	ts := newInitializedThreadState(t)
	long := func(n int, item Value) Value {
		v := newTupleObject(n)
		for i := range v.ObItem {
			v.ObItem[i] = item
		}
		return v.value()
	}
	v := long(5000, Py_None)
	asTuple(v).ObItem[0], asTuple(v).ObItem[4999] = long(3000, Py_True), long(4000, Py_False)
	data := marshalTestDump(t, ts, v, Py_MARSHAL_VERSION)
	read, msg := marshalTestLoad(ts, data)
	if read.IsNULL() {
		t.Fatal(msg)
	}
	if marshalTestDump(t, ts, read, Py_MARSHAL_VERSION) != data {
		t.Error("what was read is written differently")
	}
	for _, i := range []int{0, 4999} {
		if items := asTuple(asTuple(read).ObItem[i]).ObItem; cap(items) != len(items) {
			t.Errorf("item %d has room for %d items and holds %d", i, cap(items), len(items))
		}
	}
}

// TestMarshalCodeUnderALimit: the memory for the check of a code object is asked
// for, that of small data with many variables that live over many blocks too.
func TestMarshalCodeUnderALimit(t *testing.T) {
	ts := newInitializedThreadState(t)
	var src strings.Builder
	src.WriteString("def f(a):\n")
	names := make([]string, 1000)
	for i := range names {
		names[i] = "v" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676))
		src.WriteString(" " + names[i] + " = a\n")
	}
	src.WriteString(strings.Repeat(" if a: a()\n", 1000) + " return " + strings.Join(names, ", ") + "\n")
	data := marshalTestDump(t, ts, marshalTestCompile(t, ts, src.String(), "wide.py").value(), Py_MARSHAL_VERSION)
	if v, msg := marshalTestLoad(ts, data); v.IsNULL() {
		t.Fatalf("without a limit: %s", msg)
	}
	limitMemory(t, 16<<20)
	if v, msg := marshalTestLoad(ts, data); !v.IsNULL() || !strings.HasPrefix(msg, "MemoryError") {
		t.Errorf("%d bytes of data under a limit of 16 MiB: %q, want MemoryError", len(data), msg)
	}
}
