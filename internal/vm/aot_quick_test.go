package vm

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestAOTQuick makes the operations on values of unknown type (aot_quick.go)
// next to those of the interpreter. Where they are done, the result is the
// same, floats by their bits, and the interpreter does not raise; two small
// numbers are always covered, unless the interpreter raises or gives a big int
// or a complex.
func TestAOTQuick(t *testing.T) {
	a := newAttrTest(t)
	ts := a.ts
	a.run(`
class Both:
    def __bool__(self): return False
    def __len__(self): return 3
class Len:
    def __len__(self): return 0
class Plain: pass
class IntOf(int): pass
class FloatOf(float): pass
class Meta(type):
    def __bool__(self): return False
`)
	var pool []Value
	for src := range strings.FieldsFuncSeq(`0; 1; -1; 2; 3; -7; 10; 63; 2**53; 2**53 + 1; -2**53; -2**53 - 1; 2**62; 2**63 - 1; -2**63; 2**63; -2**63 - 1; 2**70
0.0; -0.0; 1.0; -1.0; 0.5; 2.5; -7.0; 1e300; -1e300; 5e-324; 2.0**53; 2.0**63; -2.0**63; 9.3e18; float('inf'); -float('inf'); float('nan'); -float('nan')
True; False; None; ''; 'a'; '12'; ' -7 '; '1_0'; '3.5'; '1e400'; 'nan'; '9' * 30; '\u0663'; b''; b'a'; 1j; 0j
(); (0,); []; [0]; {}; {1: 2}; set(); {1}; frozenset(); frozenset((1,)); range(0); range(3); bytearray(); object(); len; int; Both(); Both; Len(); Plain(); Plain; IntOf(5); IntOf(0); FloatOf(0.0)
Meta('A', (), {}); Meta('A', (), {})(); (x for x in ()); NotImplemented is None; ...`, func(r rune) bool { return r == ';' || r == '\n' }) {
		pool = append(pool, a.eval(strings.TrimSpace(src)))
	}
	number := func(v Value) bool { return v.O == smallIntObject || v.O == floatObject }
	check := func(name string, got Value, ok, must bool, want Value) {
		t.Helper()
		raised := want.IsNULL()
		if raised {
			PyErr_Clear(ts)
		}
		same := func() bool {
			if got.O == floatObject || want.O == floatObject {
				return got.O == want.O && got.N == want.N
			}
			return Is(got, want) || Py_TYPE(got) == Py_TYPE(want) && reprOf(t, ts, got) == reprOf(t, ts, want)
		}
		switch {
		case ok && raised:
			t.Errorf("%s: %s, and the interpreter raises", name, reprOf(t, ts, got))
		case ok && !same():
			t.Errorf("%s: %s, want %s", name, reprOf(t, ts, got), reprOf(t, ts, want))
		case !ok && must && !raised && number(want):
			t.Errorf("%s: not covered, want %s", name, reprOf(t, ts, want))
		}
	}
	for _, x := range pool {
		name := reprOf(t, ts, x)
		r, ok := AOTQuickNegative(x)
		check("-"+name, r, ok, number(x), PyNumber_Negative(ts, x))
		r, ok = AOTQuickAbs(x)
		check("abs of "+name, r, ok, number(x), PyNumber_Absolute(ts, x))
		i, ok := AOTQuickInt(ts, x)
		aotQuiet(t, ts, "int of "+name)
		check("int of "+name, MakeInt(i), ok, x.O == smallIntObject, PyObject_CallOneArg(ts, a.eval("int"), x))
		f, ok := AOTQuickFloat(ts, x)
		aotQuiet(t, ts, "float of "+name)
		check("float of "+name, MakeFloat(f), ok, number(x), PyObject_CallOneArg(ts, a.eval("float"), x))
		if f, ok := AOTAsNumber(x); ok != (x.O == floatObject || x.O == smallIntObject && aotExactInt(x)) || ok && f == f && PyObject_RichCompareBool(ts, x, MakeFloat(f), Py_EQ) != 1 {
			t.Errorf("%s as a number: %v, %t", name, f, ok)
		}
		truth, ok := AOTQuickTruth(x)
		if want := PyObject_IsTrue(ts, x); ok && b2i(truth) != want {
			t.Errorf("the truth of %s: %t, want %d", name, truth, want)
		}
		n, ok := AOTQuickLen(x)
		if want := PyObject_Size(ts, x); ok && n != int64(want) {
			t.Errorf("the length of %s: %d, want %d", name, n, want)
		}
		PyErr_Clear(ts)
		for _, y := range pool {
			for op := bytecode.OpAdd; op <= bytecode.OpXor; op++ {
				switch op {
				case bytecode.OpPower, bytecode.OpLshift, bytecode.OpMultiply:
					// Not what takes too much time or memory.
					if !number(y) || op != bytecode.OpMultiply && math.Abs(PyFloat_AsDouble(ts, y)) > 64 || op == bytecode.OpMultiply && !number(x) {
						continue
					}
				}
				nans := number(x) && number(y) && PyFloat_AsDouble(ts, x) != PyFloat_AsDouble(ts, x) && PyFloat_AsDouble(ts, y) != PyFloat_AsDouble(ts, y)
				wide := op == bytecode.OpTrueDivide && x.O == smallIntObject && y.O == smallIntObject && !(aotExactInt(x) && aotExactInt(y))
				got, ok := AOTQuickBinary(op, x, y)
				check(name+" "+op.String()+" "+reprOf(t, ts, y), got, ok, number(x) && number(y) && !nans && !wide, binaryOps[op-bytecode.OpAdd](ts, x, y))
			}
			got, ok := AOTQuickItem(ts, x, y)
			aotQuiet(t, ts, name+"["+reprOf(t, ts, y)+"]")
			check(name+"["+reprOf(t, ts, y)+"]", got, ok, false, PyObject_GetItem(ts, x, y))
			has, ok := AOTQuickHas(ts, x, y)
			aotQuiet(t, ts, reprOf(t, ts, y)+" in "+name)
			if want := PySequence_Contains(ts, x, y); ok && b2i(has) != want {
				t.Errorf("%s in %s: %t, want %d", reprOf(t, ts, y), name, has, want)
			}
			PyErr_Clear(ts)
		}
		for n := range 3 {
			// Unpacking takes as many items as there are.
			if want := (PyList_CheckExact(x) || PyTuple_CheckExact(x)) && int(PyObject_Size(ts, x)) == n; AOTQuickSeq(x, n) != want {
				t.Errorf("%s as %d items: %t", name, n, !want)
			}
		}
	}
	for _, src := range []string{"[1, 2]", "{1: 2}", "{}", "(1, 2)", "bytearray(b'ab')", "'ab'", "5", "object"} {
		for _, k := range pool {
			o, p, name := a.eval(src), a.eval(src), src+"["+reprOf(t, ts, k)+"] = None"
			ok := AOTQuickStore(ts, o, k, Py_None)
			aotQuiet(t, ts, name)
			err := PyObject_SetItem(ts, p, k, Py_None)
			PyErr_Clear(ts)
			switch want := reprOf(t, ts, p); {
			case ok && err < 0:
				t.Errorf("%s: done, and the interpreter raises", name)
			case ok && reprOf(t, ts, o) != want:
				t.Errorf("%s: %s, want %s", name, reprOf(t, ts, o), want)
			case !ok && reprOf(t, ts, o) != reprOf(t, ts, a.eval(src)):
				t.Errorf("%s: not done, and there is %s", name, reprOf(t, ts, o))
			}
		}
	}
	for _, x := range [][3]string{{"[1, 2.5]", "1", "2.5"}, {"(1, 2.5)", "-1", "2.5"}, {"{'a': 3}", "'a'", "3"}, {"{1: 3}", "1", "3"}, {"'ab'", "-2", "'a'"}} {
		if v, ok := AOTQuickItem(ts, a.eval(x[0]), a.eval(x[1])); !ok || reprOf(t, ts, v) != x[2] {
			t.Errorf("%s[%s] is not covered", x[0], x[1])
		}
	}
	for src, want := range map[string]bool{"object()": true, "Plain()": true, "Plain": true, "len": true, "Both()": false, "Len()": false,
		"Meta('A', (), {})": false, "Meta('A', (), {})()": true, "range(0)": false, "2**70": false, "IntOf(5)": false} {
		if r, ok := AOTQuickTruth(a.eval(src)); r != want || ok != want {
			t.Errorf("the truth of %s: %t, %t", src, r, ok)
		}
	}
}

// TestAOTQuickArray takes and stores the items of arrays of every type next to
// the interpreter: where it is done, the array is the same, and where it is not,
// nothing has happened, and there is no exception.
func TestAOTQuickArray(t *testing.T) {
	a := newAttrTest(t)
	ts := a.ts
	a.run(`
from array import array
class IntOf(int): pass
none = array("w")
none.frombytes(b"\xff\xff\xff\x7f")
`)
	values := strings.Split("0; 1; -1; 127; 128; -129; 65536; 2**31 - 1; 2**31; -2**31; -2**31 - 1; 2**32; 2**63 - 1; -2**63; 2**63; 0.0; -0.0; 1.5; 1e300; float('nan'); True; None; 'a'; 'ab'; IntOf(5)", "; ")
	for _, code := range "bBhHiIlLqQfduw" {
		items := "[1, 2]"
		if code == 'u' || code == 'w' {
			items = "'xy'"
		}
		src := fmt.Sprintf("array('%c', %s)", code, items)
		for k := int64(-3); k < 3; k++ {
			o, name := a.eval(src), fmt.Sprintf("%s[%d]", src, k)
			got, ok := AOTQuickItem(ts, o, MakeInt(k))
			aotQuiet(t, ts, name)
			want := PyObject_GetItem(ts, o, MakeInt(k))
			PyErr_Clear(ts)
			if ok == want.IsNULL() || ok && !aotSameValue(got, want) {
				t.Errorf("%s: another item, or none", name)
			}
			for _, value := range values {
				o, p, v, name := a.eval(src), a.eval(src), a.eval(value), name+" = "+value
				ok := AOTQuickStore(ts, o, MakeInt(k), v)
				aotQuiet(t, ts, name)
				err := PyObject_SetItem(ts, p, MakeInt(k), v)
				PyErr_Clear(ts)
				covered := strings.ContainsRune("ilq", code) && v.O == smallIntObject || code == 'd' && v.O == floatObject
				switch {
				case ok && err < 0:
					t.Errorf("%s: done, and the interpreter raises", name)
				case ok && reprOf(t, ts, o) != reprOf(t, ts, p):
					t.Errorf("%s: %s, want %s", name, reprOf(t, ts, o), reprOf(t, ts, p))
				case !ok && reprOf(t, ts, o) != reprOf(t, ts, a.eval(src)):
					t.Errorf("%s: not done, and there is %s", name, reprOf(t, ts, o))
				case !ok && err == 0 && covered && (code != 'l' || runtime.GOOS != "windows"):
					t.Errorf("%s: not covered", name)
				}
			}
		}
	}
	if _, ok := AOTQuickItem(ts, a.eval("none"), MakeInt(0)); ok {
		t.Error("an item that is no character is covered")
	}
	aotQuiet(t, ts, "an item that is no character")
}

// aotQuiet fails the test when an exception is set after what name says, which
// compiled code did or left to the interpreter.
func aotQuiet(t *testing.T, ts *ThreadState, name string) {
	t.Helper()
	if PyErr_Occurred(ts) != nil {
		t.Errorf("%s leaves an exception", name)
		PyErr_Clear(ts)
	}
}

// aotExactInt reports whether the small int v is a float too.
func aotExactInt(v Value) bool { return aotExact53(int64(v.N)) }
