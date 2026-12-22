package vm

import (
	"fmt"
	"math"
	"math/big"
	"strings"
	"testing"
)

// The differential tests of bltinmodule.go, rangeobject.go, enumobject.go
// and fileobject.go. bltinT.diff calls the builtins from Go with arguments
// made in Go and compares the outcome of each call with what CPython 3.14
// prints for the same Python expression; bltinProgramDiff runs Python
// statements with the exec() of the builtins module, printing through its
// print() to a sys.stdout written in Python, and compares what they print
// with CPython's output.

// bltinPrelude defines r(), which prints the outcome of a case: the repr of
// its result, or the type and message of the exception it raises.
const bltinPrelude = `def r(f):
    try:
        v = f()
    except Exception as e:
        print(f"{type(e).__name__}: {e}")
    else:
        print(repr(v))
`

// bltinT is a thread state whose interpreter has the builtins module that
// _PyBuiltin_Init makes as its builtins.
type bltinT struct {
	t   *testing.T
	ts  *ThreadState
	mod Value
}

// newBltinT makes the builtins module for a new interpreter.
func newBltinT(t *testing.T) *bltinT {
	t.Helper()
	ts := newTestThreadState(t)
	mod := _PyBuiltin_Init(ts)
	if mod.IsNULL() {
		t.Fatalf("_PyBuiltin_Init: %s", formatExceptionForPanic(ts))
	}
	ts.interp.builtins = _PyModule_GetDict(mod)
	return &bltinT{t: t, ts: ts, mod: mod}
}

// get returns the builtin name.
func (b *bltinT) get(name string) Value {
	b.t.Helper()
	v := PyDict_GetItemWithError(b.ts, b.ts.interp.builtins.value(), PyUnicode_FromString(name))
	if v.IsNULL() {
		b.t.Fatalf("no builtin %s", name)
	}
	return v
}

// call calls the builtin name with the positional arguments args.
func (b *bltinT) call(name string, args ...Value) Value {
	b.t.Helper()
	return PyObject_Vectorcall(b.ts, b.get(name), args, nil)
}

// callKw calls the builtin name with args, whose last len(kwnames) items
// are the values of the keyword arguments named kwnames.
func (b *bltinT) callKw(name string, args []Value, kwnames ...string) Value {
	b.t.Helper()
	return PyObject_Vectorcall(b.ts, b.get(name), args, b.names(kwnames...))
}

// names returns the tuple of the strs names.
func (b *bltinT) names(names ...string) *TupleObject {
	items := make([]Value, len(names))
	for i, n := range names {
		items[i] = PyUnicode_FromString(n)
	}
	return tupleFromSlice(items)
}

// method calls obj.name(*args), or returns NULL when obj is NULL.
func (b *bltinT) method(obj Value, name string, args ...Value) Value {
	if obj.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodObjArgs(b.ts, obj, PyUnicode_FromString(name), args...)
}

// attr returns obj.name, or NULL when obj is NULL.
func (b *bltinT) attr(obj Value, name string) Value {
	if obj.IsNULL() {
		return NULL
	}
	return PyObject_GetAttrString(b.ts, obj, name)
}

// item returns obj[i], or NULL when obj is NULL.
func (b *bltinT) item(obj Value, i int64) Value {
	if obj.IsNULL() {
		return NULL
	}
	return PyObject_GetItem(b.ts, obj, MakeInt(i))
}

// tuple returns the tuple of items, or NULL when one of them is NULL.
func (b *bltinT) tuple(items ...Value) Value {
	for _, v := range items {
		if v.IsNULL() {
			return NULL
		}
	}
	return _PyTuple_FromArray(items).value()
}

// list returns a new list of items.
func (b *bltinT) list(items ...Value) Value {
	return listFromSlice(append([]Value(nil), items...)).value()
}

// dict returns a new dict of the pairs kv: a key given as a Go string,
// then its value.
func (b *bltinT) dict(kv ...any) Value {
	b.t.Helper()
	d := PyDict_New()
	for i := 0; i < len(kv); i += 2 {
		if PyDict_SetItem(b.ts, d, PyUnicode_FromString(kv[i].(string)), kv[i+1].(Value)) < 0 {
			b.t.Fatalf("dict: %s", formatExceptionForPanic(b.ts))
		}
	}
	return d
}

// int returns the int of the decimal digits s.
func (b *bltinT) int(s string) Value {
	b.t.Helper()
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		b.t.Fatalf("bad int %q", s)
	}
	return PyLong_FromBig(n)
}

// contains is `x in seq`, or NULL when seq is NULL.
func (b *bltinT) contains(seq, x Value) Value {
	if seq.IsNULL() {
		return NULL
	}
	switch PySequence_Contains(b.ts, seq, x) {
	case -1:
		return NULL
	case 0:
		return Py_False
	}
	return Py_True
}

// bltinPow2 returns the int 2**n.
func bltinPow2(n uint) Value { return PyLong_FromBig(new(big.Int).Lsh(big.NewInt(1), n)) }

// bltinStr returns the str s.
func bltinStr(s string) Value { return PyUnicode_FromString(s) }

// bltinBytes returns the bytes s.
func bltinBytes(s string) Value { return PyBytes_FromString(s) }

// bltinCase is one line of a differential test: py is a Python
// expression, whose outcome r() prints in CPython, and fn computes the same
// in orochi.
type bltinCase struct {
	py string
	fn func() Value
}

// diff runs the statements src and then the cases in CPython, and compares
// each line it prints with the outcome of the case in orochi.
func (b *bltinT) diff(src string, cases []bltinCase) {
	b.t.Helper()
	var sb strings.Builder
	sb.WriteString(bltinPrelude)
	sb.WriteString(src)
	for _, c := range cases {
		fmt.Fprintf(&sb, "r(lambda: %s)\n", c.py)
	}
	out := runCPython(b.t, sb.String())
	want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(want) != len(cases) {
		b.t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), out)
	}
	for i, c := range cases {
		if got := b.outcome(c.fn()); got != want[i] {
			b.t.Errorf("%s\n got: %s\nwant: %s", c.py, got, want[i])
		}
	}
}

// outcome is what r() prints for the result v: its repr, or the type and
// message of the exception raised when v is NULL.
func (b *bltinT) outcome(v Value) string {
	b.t.Helper()
	ts := b.ts
	if v.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			b.t.Fatal("NULL without an exception")
		}
		name := PyObject_GetAttrString(ts, typeValue(Py_TYPE(exc)), "__name__")
		msg := PyObject_Str(ts, exc)
		if name.IsNULL() || msg.IsNULL() {
			b.t.Fatalf("the name or str() of the exception: %s", formatExceptionForPanic(ts))
		}
		return asStr(name).goString() + ": " + asStr(msg).goString()
	}
	if PyErr_Occurred(ts) != nil {
		b.t.Fatalf("a result with an exception set: %s", formatExceptionForPanic(ts))
	}
	r := PyObject_Repr(ts, v)
	if r.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		return "<repr failed: " + Py_TYPE(exc).TpName + ">"
	}
	return asStr(r).goString()
}

// seq returns the tuple of the results of fns, called in order, or NULL
// as soon as one of them returns NULL, as a tuple display stops at the
// first exception.
func (b *bltinT) seq(fns ...func() Value) Value {
	items := make([]Value, len(fns))
	for i, fn := range fns {
		items[i] = fn()
		if items[i].IsNULL() {
			return NULL
		}
	}
	return _PyTuple_FromArray(items).value()
}

// newObject returns an instance of a new class name (made by calling type,
// so that no Python source is compiled) with the attributes attrs, pairs of
// a name and a value, in its __dict__.
func (b *bltinT) newObject(name string, attrs ...any) Value {
	b.t.Helper()
	ts := b.ts
	cls := mustOK(b.t, ts, PyObject_Vectorcall(ts, typeValue(&PyType_Type), []Value{bltinStr(name), b.tuple(), b.dict()}, nil))
	obj := mustOK(b.t, ts, PyObject_CallNoArgs(ts, cls))
	for i := 0; i < len(attrs); i += 2 {
		if PyObject_SetAttrString(ts, obj, attrs[i].(string), attrs[i+1].(Value)) < 0 {
			b.t.Fatalf("setattr %s: %s", attrs[i], formatExceptionForPanic(ts))
		}
	}
	return obj
}

// newWriter returns a file-like object whose write() appends what it is
// given to its list parts, and whose flush() does nothing that shows.
func (b *bltinT) newWriter() Value {
	b.t.Helper()
	parts := b.list()
	return b.newObject("_BltinWriter", "parts", parts,
		"write", mustOK(b.t, b.ts, b.attr(parts, "append")), "flush", mustOK(b.t, b.ts, b.attr(parts, "copy")))
}

// exec runs the statements src as the module __main__ with the exec() of
// the builtins and returns its globals, or NULL with the exception.
func (b *bltinT) exec(src string) Value {
	b.t.Helper()
	globals := b.dict("__name__", bltinStr("__main__"))
	if b.call("exec", bltinStr(src), globals).IsNULL() {
		return NULL
	}
	return globals
}

// global returns globals[name].
func (b *bltinT) global(globals Value, name string) Value {
	b.t.Helper()
	v := PyDict_GetItemWithError(b.ts, globals, bltinStr(name))
	if v.IsNULL() {
		b.t.Fatalf("no global %s", name)
	}
	return v
}

// setUpSys gives the interpreter a sys module, in sys.modules with the
// builtins module, whose stdout and stderr collect what is written to them.
// It returns sys.stdout.
func (b *bltinT) setUpSys() Value {
	b.t.Helper()
	ts := b.ts
	sysmod := mustOK(b.t, ts, PyModule_New(ts, "sys"))
	ts.interp.sysdict = asDict(PyModule_GetDict(ts, sysmod))
	modules := b.dict("sys", sysmod, "builtins", b.mod)
	ts.interp.modules = asDict(modules)
	stdout := b.newWriter()
	stderr := b.newWriter()
	if PyDict_SetItem(ts, ts.interp.sysdict.value(), bltinStr("stdout"), stdout) < 0 ||
		PyDict_SetItem(ts, ts.interp.sysdict.value(), bltinStr("stderr"), stderr) < 0 {
		b.t.Fatalf("sys: %s", formatExceptionForPanic(ts))
	}
	// sys.displayhook, which the code of compile()'s 'single' mode calls.
	for i := range sys_methods {
		if ml := &sys_methods[i]; ml.MlName == "displayhook" {
			if PyDict_SetItem(ts, ts.interp.sysdict.value(), bltinStr("displayhook"), PyCFunction_NewEx(ml, sysmod, NULL)) < 0 {
				b.t.Fatalf("sys: %s", formatExceptionForPanic(ts))
			}
		}
	}
	return stdout
}

// written returns what the writer w has collected.
func (b *bltinT) written(w Value) string {
	b.t.Helper()
	parts := mustOK(b.t, b.ts, PyObject_GetAttrString(b.ts, w, "parts"))
	var sb strings.Builder
	for _, p := range asList(parts).ObItem {
		if !PyUnicode_Check(p) {
			b.t.Fatalf("%s written to sys.stdout", Py_TYPE(p).TpName)
		}
		sb.WriteString(asStr(p).goString())
	}
	return sb.String()
}

// uncaught returns the exception raised, with the line of the source where
// its traceback ends, and clears it.
func (b *bltinT) uncaught() string {
	ts := b.ts
	exc := PyErr_GetRaisedException(ts)
	where := ""
	for tb := PyException_GetTraceback(exc); !tb.IsNULL() && !Is(tb, Py_None); {
		if line := PyObject_GetAttrString(ts, tb, "tb_lineno"); !line.IsNULL() {
			where = " (line " + PyUnicode_AsUTF8(asStr(PyObject_Str(ts, line))) + ")"
		}
		next := PyObject_GetAttrString(ts, tb, "tb_next")
		if next.IsNULL() {
			PyErr_Clear(ts)
			break
		}
		tb = next
	}
	PyErr_Clear(ts)
	PyErr_SetRaisedException(ts, exc)
	return b.outcome(NULL) + where
}

// bltinProgramDiff runs bltinPrelude and the statements src with CPython
// and with orochi (through the exec() of the builtins module, with a sys
// module whose stdout collects what print() writes) and compares their
// output.
func bltinProgramDiff(t *testing.T, src string) {
	t.Helper()
	want := runCPython(t, bltinPrelude+src)
	b := newBltinT(t)
	stdout := b.setUpSys()
	ns := b.exec(bltinPrelude + src)
	uncaught := ""
	if ns.IsNULL() {
		uncaught = b.uncaught()
	}
	got := b.written(stdout)
	if uncaught != "" {
		t.Fatalf("uncaught exception: %s\noutput:\n%s", uncaught, lineDiff(got, want))
	}
	if got != want {
		t.Errorf("output differs:\n%s", lineDiff(got, want))
	}
}

func TestBuiltinFunctions(t *testing.T) {
	b := newBltinT(t)
	i, f, s, by := MakeInt, MakeFloat, bltinStr, bltinBytes
	l, tup, d := b.list, b.tuple, b.dict
	c, ck := b.call, b.callKw
	none := Py_None
	twoTo70 := "1180591620717411303424"
	cases := []bltinCase{
		// abs, all, any, ascii
		{"abs(-5)", func() Value { return c("abs", i(-5)) }},
		{"abs(-2.5)", func() Value { return c("abs", f(-2.5)) }},
		{"abs(-2**70)", func() Value { return c("abs", b.int("-"+twoTo70)) }},
		{"abs('x')", func() Value { return c("abs", s("x")) }},
		{"abs()", func() Value { return c("abs") }},
		{"abs(1, 2)", func() Value { return c("abs", i(1), i(2)) }},
		{"abs(x=1)", func() Value { return ck("abs", []Value{i(1)}, "x") }},
		{"all([])", func() Value { return c("all", l()) }},
		{"all([1, 0])", func() Value { return c("all", l(i(1), i(0))) }},
		{"all((1, 'a'))", func() Value { return c("all", tup(i(1), s("a"))) }},
		{"all(5)", func() Value { return c("all", i(5)) }},
		{"any([])", func() Value { return c("any", l()) }},
		{"any([0, 0.0, 3])", func() Value { return c("any", l(i(0), f(0), i(3))) }},
		{"any('')", func() Value { return c("any", s("")) }},
		{"ascii('é\\n')", func() Value { return c("ascii", s("é\n")) }},
		{"ascii(['ü', 1])", func() Value { return c("ascii", l(s("ü"), i(1))) }},
		// bin, oct, hex
		{"bin(10)", func() Value { return c("bin", i(10)) }},
		{"bin(-10)", func() Value { return c("bin", i(-10)) }},
		{"bin(0)", func() Value { return c("bin", i(0)) }},
		{"oct(8)", func() Value { return c("oct", i(8)) }},
		{"oct(-8)", func() Value { return c("oct", i(-8)) }},
		{"hex(255)", func() Value { return c("hex", i(255)) }},
		{"hex(-2**70)", func() Value { return c("hex", b.int("-"+twoTo70)) }},
		{"bin(2.5)", func() Value { return c("bin", f(2.5)) }},
		{"hex(True)", func() Value { return c("hex", Py_True) }},
		{"oct('1')", func() Value { return c("oct", s("1")) }},
		// callable, chr
		{"callable(len)", func() Value { return c("callable", b.get("len")) }},
		{"callable(1)", func() Value { return c("callable", i(1)) }},
		{"callable(int)", func() Value { return c("callable", b.get("int")) }},
		{"chr(65)", func() Value { return c("chr", i(65)) }},
		{"chr(0x10ffff)", func() Value { return c("chr", i(0x10ffff)) }},
		{"chr(0x110000)", func() Value { return c("chr", i(0x110000)) }},
		{"chr(-1)", func() Value { return c("chr", i(-1)) }},
		{"chr(2**100)", func() Value { return c("chr", bltinPow2(100)) }},
		{"chr(-2**100)", func() Value { return c("chr", b.int("-1267650600228229401496703205376")) }},
		{"chr(2**40)", func() Value { return c("chr", i(1<<40)) }},
		{"chr(-2**40)", func() Value { return c("chr", i(-1<<40)) }},
		{"chr('a')", func() Value { return c("chr", s("a")) }},
		{"chr(True)", func() Value { return c("chr", Py_True) }},
		// divmod, format
		{"divmod(7, 2)", func() Value { return c("divmod", i(7), i(2)) }},
		{"divmod(-7, 2)", func() Value { return c("divmod", i(-7), i(2)) }},
		{"divmod(7.5, 2)", func() Value { return c("divmod", f(7.5), i(2)) }},
		{"divmod(1, 0)", func() Value { return c("divmod", i(1), i(0)) }},
		{"divmod(1)", func() Value { return c("divmod", i(1)) }},
		{"format(3.14159, '.2f')", func() Value { return c("format", f(3.14159), s(".2f")) }},
		{"format(5)", func() Value { return c("format", i(5)) }},
		{"format(255, 'x')", func() Value { return c("format", i(255), s("x")) }},
		{"format('ab', '>4')", func() Value { return c("format", s("ab"), s(">4")) }},
		{"format(1, 2)", func() Value { return c("format", i(1), i(2)) }},
		{"format()", func() Value { return c("format") }},
		{"format(1, '', 3)", func() Value { return c("format", i(1), s(""), i(3)) }},
		// getattr, hasattr, setattr, delattr
		{"getattr(1, 'real')", func() Value { return c("getattr", i(1), s("real")) }},
		{"getattr(1, 'nope')", func() Value { return c("getattr", i(1), s("nope")) }},
		{"getattr(1, 'nope', None)", func() Value { return c("getattr", i(1), s("nope"), none) }},
		{"getattr(1)", func() Value { return c("getattr", i(1)) }},
		{"getattr(1, 2)", func() Value { return c("getattr", i(1), i(2)) }},
		{"getattr(1, 'a', 2, 3)", func() Value { return c("getattr", i(1), s("a"), i(2), i(3)) }},
		{"hasattr(1, 'real')", func() Value { return c("hasattr", i(1), s("real")) }},
		{"hasattr(1, 'nope')", func() Value { return c("hasattr", i(1), s("nope")) }},
		{"hasattr(1, 2)", func() Value { return c("hasattr", i(1), i(2)) }},
		{"setattr(1, 'x', 2)", func() Value { return c("setattr", i(1), s("x"), i(2)) }},
		{"setattr(1, 'x')", func() Value { return c("setattr", i(1), s("x")) }},
		{"delattr(1, 'real')", func() Value { return c("delattr", i(1), s("real")) }},
		{"delattr(1)", func() Value { return c("delattr", i(1)) }},
		// hash, isinstance, issubclass
		{"hash(1)", func() Value { return c("hash", i(1)) }},
		{"hash(-1)", func() Value { return c("hash", i(-1)) }},
		{"hash(2**64)", func() Value { return c("hash", bltinPow2(64)) }},
		{"hash((1, 2))", func() Value { return c("hash", tup(i(1), i(2))) }},
		{"hash(1.5)", func() Value { return c("hash", f(1.5)) }},
		{"hash([])", func() Value { return c("hash", l()) }},
		{"hash()", func() Value { return c("hash") }},
		{"isinstance(1, int)", func() Value { return c("isinstance", i(1), b.get("int")) }},
		{"isinstance(True, int)", func() Value { return c("isinstance", Py_True, b.get("int")) }},
		{"isinstance(1, (str, float))", func() Value { return c("isinstance", i(1), tup(b.get("str"), b.get("float"))) }},
		{"isinstance(1, 1)", func() Value { return c("isinstance", i(1), i(1)) }},
		{"isinstance(1)", func() Value { return c("isinstance", i(1)) }},
		{"issubclass(bool, int)", func() Value { return c("issubclass", b.get("bool"), b.get("int")) }},
		{"issubclass(int, (str, int))", func() Value { return c("issubclass", b.get("int"), tup(b.get("str"), b.get("int"))) }},
		{"issubclass(1, int)", func() Value { return c("issubclass", i(1), b.get("int")) }},
		// iter, next, len
		{"next(iter([1, 2]))", func() Value { return c("next", c("iter", l(i(1), i(2)))) }},
		{"next(iter([]))", func() Value { return c("next", c("iter", l())) }},
		{"next(iter([]), 'd')", func() Value { return c("next", c("iter", l()), s("d")) }},
		{"next(1)", func() Value { return c("next", i(1)) }},
		{"next()", func() Value { return c("next") }},
		{"next(iter([1]), 1, 2)", func() Value { return c("next", c("iter", l(i(1))), i(1), i(2)) }},
		{"iter(1)", func() Value { return c("iter", i(1)) }},
		{"iter(1, 2)", func() Value { return c("iter", i(1), i(2)) }},
		{"iter()", func() Value { return c("iter") }},
		{"len([1, 2, 3])", func() Value { return c("len", l(i(1), i(2), i(3))) }},
		{"len('abc')", func() Value { return c("len", s("abc")) }},
		{"len(5)", func() Value { return c("len", i(5)) }},
		{"len()", func() Value { return c("len") }},
		// max, min
		{"max(1, 2, 3)", func() Value { return c("max", i(1), i(2), i(3)) }},
		{"max([1, 5, 2])", func() Value { return c("max", l(i(1), i(5), i(2))) }},
		{"max('abc')", func() Value { return c("max", s("abc")) }},
		{"max([])", func() Value { return c("max", l()) }},
		{"max([], default=7)", func() Value { return ck("max", []Value{l(), i(7)}, "default") }},
		{"max(1, 2, default=7)", func() Value { return ck("max", []Value{i(1), i(2), i(7)}, "default") }},
		{"max()", func() Value { return c("max") }},
		{"max(default=1)", func() Value { return ck("max", []Value{i(1)}, "default") }},
		{"max(['a', 'bbb', 'cc'], key=len)", func() Value { return ck("max", []Value{l(s("a"), s("bbb"), s("cc")), b.get("len")}, "key") }},
		{"min(['a', 'bbb', 'cc'], key=len)", func() Value { return ck("min", []Value{l(s("a"), s("bbb"), s("cc")), b.get("len")}, "key") }},
		{"max([1, 2], key=None)", func() Value { return ck("max", []Value{l(i(1), i(2)), none}, "key") }},
		{"max(1)", func() Value { return c("max", i(1)) }},
		{"max([1], foo=2)", func() Value { return ck("max", []Value{l(i(1)), i(2)}, "foo") }},
		{"max([1], kee=2)", func() Value { return ck("max", []Value{l(i(1)), i(2)}, "kee") }},
		{"max([1], key=None, default=0, foo=1)", func() Value {
			return ck("max", []Value{l(i(1)), none, i(0), i(1)}, "key", "default", "foo")
		}},
		{"min(3, 1, 2)", func() Value { return c("min", i(3), i(1), i(2)) }},
		{"min([], default=None)", func() Value { return ck("min", []Value{l(), none}, "default") }},
		{"min([2, 1], default=0)", func() Value { return ck("min", []Value{l(i(2), i(1)), i(0)}, "default") }},
		{"max(1, 'a')", func() Value { return c("max", i(1), s("a")) }},
		{"max([1, 1.0])", func() Value { return c("max", l(i(1), f(1))) }},
		{"max([1.0, 1])", func() Value { return c("max", l(f(1), i(1))) }},
		{"min([1, 1.0])", func() Value { return c("min", l(i(1), f(1))) }},
		{"max((), default=None, key=len)", func() Value { return ck("max", []Value{tup(), none, b.get("len")}, "default", "key") }},
		{"min()", func() Value { return c("min") }},
		{"min(1, 2, key=abs, default=0)", func() Value { return ck("min", []Value{i(1), i(2), b.get("abs"), i(0)}, "key", "default") }},
		{"min(-3, 2, key=abs)", func() Value { return ck("min", []Value{i(-3), i(2), b.get("abs")}, "key") }},
		// ord, pow, repr
		{"ord('a')", func() Value { return c("ord", s("a")) }},
		{"ord('€')", func() Value { return c("ord", s("€")) }},
		{"ord('\\U0001f600')", func() Value { return c("ord", s("\U0001f600")) }},
		{"ord('ab')", func() Value { return c("ord", s("ab")) }},
		{"ord('')", func() Value { return c("ord", s("")) }},
		{"ord(b'a')", func() Value { return c("ord", by("a")) }},
		{"ord(b'\\xff')", func() Value { return c("ord", by("\xff")) }},
		{"ord(b'ab')", func() Value { return c("ord", by("ab")) }},
		{"ord(1)", func() Value { return c("ord", i(1)) }},
		{"pow(2, 10)", func() Value { return c("pow", i(2), i(10)) }},
		{"pow(2, 10, 1000)", func() Value { return c("pow", i(2), i(10), i(1000)) }},
		{"pow(2, -1, 7)", func() Value { return c("pow", i(2), i(-1), i(7)) }},
		{"pow(base=2, exp=3)", func() Value { return ck("pow", []Value{i(2), i(3)}, "base", "exp") }},
		{"pow(2, exp=3, mod=5)", func() Value { return ck("pow", []Value{i(2), i(3), i(5)}, "exp", "mod") }},
		{"pow(2)", func() Value { return c("pow", i(2)) }},
		{"pow(2, 3, 4, 5)", func() Value { return c("pow", i(2), i(3), i(4), i(5)) }},
		{"pow(2.0, 3)", func() Value { return c("pow", f(2), i(3)) }},
		{"pow(2, 3, None)", func() Value { return c("pow", i(2), i(3), none) }},
		{"pow(2, 0.5, 3)", func() Value { return c("pow", i(2), f(0.5), i(3)) }},
		{"pow(2, 3, mod=None, base=1)", func() Value { return ck("pow", []Value{i(2), i(3), none, i(1)}, "mod", "base") }},
		{"pow(2, 3, foo=1)", func() Value { return ck("pow", []Value{i(2), i(3), i(1)}, "foo") }},
		{"repr([1, 'a'])", func() Value { return c("repr", l(i(1), s("a"))) }},
		{"repr()", func() Value { return c("repr") }},
		// round
		{"round(2.5)", func() Value { return c("round", f(2.5)) }},
		{"round(3.5)", func() Value { return c("round", f(3.5)) }},
		{"round(2.675, 2)", func() Value { return c("round", f(2.675), i(2)) }},
		{"round(1234, -2)", func() Value { return c("round", i(1234), i(-2)) }},
		{"round(5)", func() Value { return c("round", i(5)) }},
		{"round(5, None)", func() Value { return c("round", i(5), none) }},
		{"round('x')", func() Value { return c("round", s("x")) }},
		{"round(number=1.5)", func() Value { return ck("round", []Value{f(1.5)}, "number") }},
		{"round(1.5, ndigits=None)", func() Value { return ck("round", []Value{f(1.5), none}, "ndigits") }},
		{"round()", func() Value { return c("round") }},
		{"round(1.0, 'a')", func() Value { return c("round", f(1), s("a")) }},
		{"round(1, 2, 3)", func() Value { return c("round", i(1), i(2), i(3)) }},
		// sorted
		{"sorted([3, 1, 2])", func() Value { return c("sorted", l(i(3), i(1), i(2))) }},
		{"sorted('cab')", func() Value { return c("sorted", s("cab")) }},
		{"sorted([3, 1, 2], reverse=True)", func() Value { return ck("sorted", []Value{l(i(3), i(1), i(2)), Py_True}, "reverse") }},
		{"sorted([-3, 1, -2], key=abs)", func() Value { return ck("sorted", []Value{l(i(-3), i(1), i(-2)), b.get("abs")}, "key") }},
		{"sorted()", func() Value { return c("sorted") }},
		{"sorted([1], [2])", func() Value { return c("sorted", l(i(1)), l(i(2))) }},
		{"sorted([1], foo=1)", func() Value { return ck("sorted", []Value{l(i(1)), i(1)}, "foo") }},
		{"sorted(1)", func() Value { return c("sorted", i(1)) }},
		{"sorted([1, 'a'])", func() Value { return c("sorted", l(i(1), s("a"))) }},
		{"sorted(iterable=[1])", func() Value { return ck("sorted", []Value{l(i(1))}, "iterable") }},
		// sum
		{"sum([1, 2, 3])", func() Value { return c("sum", l(i(1), i(2), i(3))) }},
		{"sum([1, 2], 10)", func() Value { return c("sum", l(i(1), i(2)), i(10)) }},
		{"sum([], 5)", func() Value { return c("sum", l(), i(5)) }},
		{"sum([0.1] * 10)", func() Value {
			return c("sum", l(f(0.1), f(0.1), f(0.1), f(0.1), f(0.1), f(0.1), f(0.1), f(0.1), f(0.1), f(0.1)))
		}},
		{"sum([0.1, 0.2, 0.3])", func() Value { return c("sum", l(f(0.1), f(0.2), f(0.3))) }},
		{"sum([1, 0.5])", func() Value { return c("sum", l(i(1), f(0.5))) }},
		{"sum([0.5, 1])", func() Value { return c("sum", l(f(0.5), i(1))) }},
		{"sum([1e308, 1e308])", func() Value { return c("sum", l(f(1e308), f(1e308))) }},
		{"sum([1e100, 1.0, -1e100, 1e-100])", func() Value { return c("sum", l(f(1e100), f(1), f(-1e100), f(1e-100))) }},
		{"sum([float('inf'), float('-inf')])", func() Value { return c("sum", l(f(math.Inf(1)), f(math.Inf(-1)))) }},
		{"sum([-0.0])", func() Value { return c("sum", l(f(math.Copysign(0, -1)))) }},
		{"sum([-0.0], -0.0)", func() Value { return c("sum", l(f(math.Copysign(0, -1))), f(math.Copysign(0, -1))) }},
		{"sum([1.0, 2], -0.0)", func() Value { return c("sum", l(f(1), i(2)), f(math.Copysign(0, -1))) }},
		{"sum([1, 2], 0.5)", func() Value { return c("sum", l(i(1), i(2)), f(0.5)) }},
		{"sum([1.5, 2**70])", func() Value { return c("sum", l(f(1.5), bltinPow2(70))) }},
		{"sum([1.5, 2**2000])", func() Value { return c("sum", l(f(1.5), bltinPow2(2000))) }},
		{"sum([1j, 2])", func() Value { return c("sum", l(PyComplex_FromDoubles(0, 1), i(2))) }},
		{"sum([1, 2j, 0.5])", func() Value { return c("sum", l(i(1), PyComplex_FromDoubles(0, 2), f(0.5))) }},
		{"sum([1.5, 2j])", func() Value { return c("sum", l(f(1.5), PyComplex_FromDoubles(0, 2))) }},
		{"sum([1.5, 2], 1j)", func() Value { return c("sum", l(f(1.5), i(2)), PyComplex_FromDoubles(0, 1)) }},
		{"sum([1j, 2**2000])", func() Value { return c("sum", l(PyComplex_FromDoubles(0, 1), bltinPow2(2000))) }},
		{"sum([1j, 'a'])", func() Value { return c("sum", l(PyComplex_FromDoubles(0, 1), s("a"))) }},
		{"sum([[1], [2]], [])", func() Value { return c("sum", l(l(i(1)), l(i(2))), l()) }},
		{"sum(['a'], '')", func() Value { return c("sum", l(s("a")), s("")) }},
		{"sum([b'a'], b'')", func() Value { return c("sum", l(by("a")), by("")) }},
		{"sum([2**62, 2**62])", func() Value { return c("sum", l(i(1<<62), i(1<<62))) }},
		{"sum([2**63 - 1, 1])", func() Value { return c("sum", l(i(math.MaxInt64), i(1))) }},
		{"sum([-2**63, -1])", func() Value { return c("sum", l(i(math.MinInt64), i(-1))) }},
		{"sum([1, 2**63])", func() Value { return c("sum", l(i(1), bltinPow2(63))) }},
		{"sum([2**63, 1])", func() Value { return c("sum", l(bltinPow2(63), i(1))) }},
		{"sum([2**30, 2**40, -2**35])", func() Value { return c("sum", l(i(1<<30), i(1<<40), i(-1<<35))) }},
		{"sum([1], 2**70)", func() Value { return c("sum", l(i(1)), bltinPow2(70)) }},
		{"sum([True, True, 3])", func() Value { return c("sum", l(Py_True, Py_True, i(3))) }},
		{"sum([1, 'a'])", func() Value { return c("sum", l(i(1), s("a"))) }},
		{"sum([1], start=5)", func() Value { return ck("sum", []Value{l(i(1)), i(5)}, "start") }},
		{"sum(start=5, iterable=[1])", func() Value { return ck("sum", []Value{i(5), l(i(1))}, "start", "iterable") }},
		{"sum((1, 2.5, 3))", func() Value { return c("sum", tup(i(1), f(2.5), i(3))) }},
		{"sum()", func() Value { return c("sum") }},
		{"sum(1)", func() Value { return c("sum", i(1)) }},
		// vars, dir
		{"vars(1)", func() Value { return c("vars", i(1)) }},
		{"vars(1, 2)", func() Value { return c("vars", i(1), i(2)) }},
		{"dir(1, 2)", func() Value { return c("dir", i(1), i(2)) }},
		{"dir(x=1)", func() Value { return ck("dir", []Value{i(1)}, "x") }},
		// eval, exec, compile
		{"eval('1 + 2', {})", func() Value { return c("eval", s("1 + 2"), d()) }},
		{"eval(' \\t1', {})", func() Value { return c("eval", s(" \t1"), d()) }},
		{"eval(b'2 * 3', {})", func() Value { return c("eval", by("2 * 3"), d()) }},
		{"eval('x', {'x': 5})", func() Value { return c("eval", s("x"), d("x", i(5))) }},
		{"eval('x', {}, {'x': 7})", func() Value { return c("eval", s("x"), d(), d("x", i(7))) }},
		{"eval('x', globals={'x': 5})", func() Value { return ck("eval", []Value{s("x"), d("x", i(5))}, "globals") }},
		{"eval('1', {'__builtins__': 5})", func() Value { return c("eval", s("1"), d("__builtins__", i(5))) }},
		{"eval('len', {})", func() Value { return c("eval", s("len"), d()) }},
		{"eval(1, {})", func() Value { return c("eval", i(1), d()) }},
		{"eval('1', [])", func() Value { return c("eval", s("1"), l()) }},
		{"eval('1', {}, 1)", func() Value { return c("eval", s("1"), d(), i(1)) }},
		{"eval('a\\x00', {})", func() Value { return c("eval", s("a\x00"), d()) }},
		{"eval(source='1')", func() Value { return ck("eval", []Value{s("1")}, "source") }},
		{"exec('x = 1', {})", func() Value { return c("exec", s("x = 1"), d()) }},
		{"exec(1, {})", func() Value { return c("exec", i(1), d()) }},
		{"exec('1', 1)", func() Value { return c("exec", s("1"), i(1)) }},
		{"exec('1', {}, 1)", func() Value { return c("exec", s("1"), d(), i(1)) }},
		{"exec('1', {}, closure=1)", func() Value { return ck("exec", []Value{s("1"), d(), i(1)}, "closure") }},
		{"exec('1', {}, None, None)", func() Value { return c("exec", s("1"), d(), none, none) }},
		{"exec(b'y = 1\\nraise KeyError(y)', {})", func() Value { return c("exec", by("y = 1\nraise KeyError(y)"), d()) }},
		{"eval(compile('1+1', 'f', 'eval'), {})", func() Value { return c("eval", c("compile", s("1+1"), s("f"), s("eval")), d()) }},
		{"compile('1', 'f', 'bad')", func() Value { return c("compile", s("1"), s("f"), s("bad")) }},
		{"compile('1', 'f', 'eval', 1 << 30)", func() Value { return c("compile", s("1"), s("f"), s("eval"), i(1<<30)) }},
		{"compile('1', 'f', 'eval', optimize=3)", func() Value { return ck("compile", []Value{s("1"), s("f"), s("eval"), i(3)}, "optimize") }},
		{"compile('1', 'f', 'eval', optimize=-2)", func() Value { return ck("compile", []Value{s("1"), s("f"), s("eval"), i(-2)}, "optimize") }},
		{"compile('1', 'f', 'func_type')", func() Value { return c("compile", s("1"), s("f"), s("func_type")) }},
		{"compile('1', 'f', 'nope', 0x400)", func() Value { return c("compile", s("1"), s("f"), s("nope"), i(0x400)) }},
		{"compile(1, 'f', 'eval')", func() Value { return c("compile", i(1), s("f"), s("eval")) }},
		{"compile('1', 'f', 1)", func() Value { return c("compile", s("1"), s("f"), i(1)) }},
		{"compile('1', 'f', 'ev\\x00al')", func() Value { return c("compile", s("1"), s("f"), s("ev\x00al")) }},
		{"compile('1 +', 'f', 'eval')", func() Value { return c("compile", s("1 +"), s("f"), s("eval")) }},
		{"compile('1', 1, 'eval')", func() Value { return c("compile", s("1"), i(1), s("eval")) }},
		{"compile('1', 'f')", func() Value { return c("compile", s("1"), s("f")) }},
		{"compile('1', 'f', 'eval', 0, False, -1, 14)", func() Value {
			return c("compile", s("1"), s("f"), s("eval"), i(0), Py_False, i(-1), i(14))
		}},
		{"eval(compile('7', 'f', 'eval', dont_inherit=True), {})", func() Value {
			return c("eval", ck("compile", []Value{s("7"), s("f"), s("eval"), Py_True}, "dont_inherit"), d())
		}},
		{"eval(compile('8', b'f', 'eval'), {})", func() Value { return c("eval", c("compile", s("8"), by("f"), s("eval")), d()) }},
		{"eval(compile('3', 'f', 'eval', _feature_version=8), {})", func() Value {
			return c("eval", ck("compile", []Value{s("3"), s("f"), s("eval"), i(8)}, "_feature_version"), d())
		}},
		{"compile('x', 'f', mode='single').co_filename", func() Value {
			return b.attr(ck("compile", []Value{s("x"), s("f"), s("single")}, "mode"), "co_filename")
		}},
		{"exec(compile('1', 'f', 'exec'), {}, closure=(1,))", func() Value {
			return ck("exec", []Value{c("compile", s("1"), s("f"), s("exec")), d(), tup(i(1))}, "closure")
		}},
		{"eval(compile('1', 'f', 'exec'), {})", func() Value { return c("eval", c("compile", s("1"), s("f"), s("exec")), d()) }},
		// __import__
		{"__import__('')", func() Value { return c("__import__", s("")) }},
		{"__import__(1)", func() Value { return c("__import__", i(1)) }},
		{"__import__('x', level=-1)", func() Value { return ck("__import__", []Value{s("x"), i(-1)}, "level") }},
		{"__import__()", func() Value { return c("__import__") }},
		{"__import__('x', None, None, (), 'a')", func() Value { return c("__import__", s("x"), none, none, tup(), s("a")) }},
	}
	b.diff("", cases)
}

// TestBuiltinClasses runs class statements (__build_class__) with
// metaclasses, __prepare__, __mro_entries__ and the __class__ cell.
func TestBuiltinClasses(t *testing.T) {
	bltinProgramDiff(t, `class A:
    x = 1
    def f(self):
        return __class__
r(lambda: A.f(A()) is A)
r(lambda: (A.__name__, A.__qualname__, A.__module__, A.x))
class M(type):
    @classmethod
    def __prepare__(mcls, name, bases, **kw):
        return {'prepared': (name, bases, kw)}
    def __new__(mcls, name, bases, ns, **kw):
        return type.__new__(mcls, name, bases, ns)
    def __init__(cls, name, bases, ns, **kw):
        type.__init__(cls, name, bases, ns)
class B(A, metaclass=M, flag=1):
    pass
r(lambda: B.prepared)
r(lambda: type(B).__name__)
class E:
    def __mro_entries__(self, bases):
        return (A,)
e = E()
class C(e, int):
    pass
r(lambda: C.__bases__)
r(lambda: C.__orig_bases__[0] is e)
r(lambda: C.__mro__)
class C2(A):
    pass
r(lambda: '__orig_bases__' in C2.__dict__)
def meta(name, bases, ns, **kw):
    return (name, bases, sorted(ns), kw)
class D(1, 2, metaclass=meta, k='v'):
    y = 2
r(lambda: D)
r(lambda: __build_class__())
r(lambda: __build_class__(1, 'x'))
r(lambda: __build_class__(lambda: None, 1))
r(lambda: __build_class__(lambda: None, 'Z'))
r(lambda: __build_class__(lambda: None, 'Z', metaclass=meta))
r(lambda: __build_class__(lambda: None, 'Z', 1, metaclass=meta))
class BadEntries:
    def __mro_entries__(self, bases):
        return [A]
def bad1():
    class X(BadEntries()):
        pass
r(bad1)
class BadPrepare(type):
    @classmethod
    def __prepare__(mcls, name, bases):
        return 42
def bad2():
    class X(metaclass=BadPrepare):
        pass
r(bad2)
class NotAClass:
    def __prepare__(self, name, bases):
        return 42
    def __call__(self, *a):
        return a
def bad3():
    class X(metaclass=NotAClass()):
        pass
r(bad3)
class DropCell(type):
    def __new__(mcls, name, bases, ns):
        ns.pop('__classcell__', None)
        return type.__new__(mcls, name, bases, ns)
def bad4():
    class X(metaclass=DropCell):
        def f(self):
            return __class__
r(bad4)
class Other:
    pass
class WrongCell(type):
    def __new__(mcls, name, bases, ns):
        cell = ns.pop('__classcell__')
        cls = type.__new__(mcls, name, bases, ns)
        cell.cell_contents = Other
        return cls
def bad5():
    class X(metaclass=WrongCell):
        def f(self):
            return __class__
r(bad5)
class Conflict1(type):
    pass
class Conflict2(type):
    pass
class P1(metaclass=Conflict1):
    pass
class P2(metaclass=Conflict2):
    pass
def bad6():
    class X(P1, P2):
        pass
r(bad6)
def bad7():
    class X(metaclass=M, **{1: 2}):
        pass
r(bad7)
class Raises:
    def __mro_entries__(self, bases):
        raise KeyError('entries')
def bad8():
    class X(Raises()):
        pass
r(bad8)
`)
}

// TestBuiltinPrintInputBreakpoint runs print(), input() and breakpoint()
// with the sys.stdout, sys.stdin and sys.breakpointhook they look up.
func TestBuiltinPrintInputBreakpoint(t *testing.T) {
	bltinProgramDiff(t, `import sys
class W:
    def __init__(self):
        self.parts = []
    def write(self, s):
        self.parts.append(s)
    def flush(self):
        self.parts.append('<flush>')
w = W()
print(1, 'a', None)
print(1, 2, sep='-', end='!\n')
print()
print(sep=None, end=None)
print('x', 'y', sep='', end='')
print()
print('é', [1, 'b'], sep=' | ')
print(1, 2, file=w, flush=True)
print(file=w, end='')
print('z', file=w, flush=0)
print(file=w, sep='-')
r(lambda: w.parts)
r(lambda: print('x', sep=1))
r(lambda: print('x', end=1))
r(lambda: print(1, file=1))
r(lambda: print(1, foo=2))
r(lambda: print(1, sep='', sep2=''))
class S:
    def __str__(self):
        raise ValueError('no str')
r(lambda: print(S(), file=w))
class BadFlush:
    def write(self, s):
        pass
    def flush(self):
        raise OSError('flush failed')
r(lambda: print(1, file=BadFlush(), flush=True))
r(lambda: print(1, file=BadFlush()))
class BadWrite:
    def write(self, s):
        raise KeyError(s)
r(lambda: print(1, 2, file=BadWrite()))
saved = sys.stdout
sys.stdout = None
print('lost')
sys.stdout = saved
del sys.stdout
try:
    print('x')
except RuntimeError as e:
    msg = str(e)
sys.stdout = saved
print(msg)
class In:
    def __init__(self, lines):
        self.lines = list(lines)
    def readline(self, *args):
        return self.lines.pop(0) if self.lines else ''
sys.stdin = In(['hello\n', 'world', b'x\n', 1, ''])
r(lambda: input('> '))
r(lambda: input())
r(lambda: input())
r(lambda: input())
r(lambda: input())
r(lambda: input(1, 2))
sys.stdin = In(['a\n'])
r(lambda: input(S()))
r(lambda: input(42))
sys.stdin = None
r(lambda: input())
del sys.stdin
r(lambda: input())
sys.breakpointhook = lambda *a, **k: ('hook', a, k)
r(lambda: breakpoint(1, x=2))
r(lambda: breakpoint())
del sys.breakpointhook
r(lambda: breakpoint())
`)
}

// TestBuiltinEvalExec runs eval(), exec() and compile() with code objects,
// closures, mappings as locals and the frames they run in, and globals(),
// locals(), vars() and dir().
func TestBuiltinEvalExec(t *testing.T) {
	bltinProgramDiff(t, `r(lambda: eval('a + 1', {'a': 1}))
r(lambda: eval(1))
r(lambda: exec(1))
ns = {}
exec('def h(): return 42', ns)
r(lambda: ns['h']())
r(lambda: sorted(k for k in ns if k != '__builtins__'))
r(lambda: '__builtins__' in ns)
r(lambda: exec('raise ValueError(5)', {}))
code = compile('y = 2', 'f', 'exec')
g = {}
exec(code, g)
r(lambda: g['y'])
r(lambda: eval(compile('1 + 1', 'f', 'eval')))
r(lambda: eval(compile('1 + 1', 'f', 'single')))
r(lambda: exec(compile('1 + 1', 'f', 'single'), {}))
def outer():
    v = 1
    def inner():
        return v
    return inner
fn = outer()
r(lambda: eval(fn.__code__))
r(lambda: exec(fn.__code__))
r(lambda: exec(fn.__code__, {}, closure=fn.__closure__))
r(lambda: exec(fn.__code__, {}, closure=(1,)))
r(lambda: exec(fn.__code__, {}, closure=[fn.__closure__[0]]))
r(lambda: exec(fn.__code__, {}, closure=()))
r(lambda: exec(compile('1', 'f', 'exec'), {}, closure=fn.__closure__))
r(lambda: exec(compile('1', 'f', 'exec'), {}, closure=None))
class Mapping:
    def __getitem__(self, k):
        if k == 'q':
            return 10
        raise KeyError(k)
    def keys(self):
        return []
r(lambda: eval('1', Mapping()))
r(lambda: eval('q', {}, Mapping()))
r(lambda: eval('qq', {}, Mapping()))
r(lambda: exec('z = q', {}, Mapping()))
r(lambda: exec('1', Mapping()))
def ev():
    q = 5
    return eval('q + 1')
r(ev)
def ev2():
    q = 5
    return eval('q', None, None)
r(ev2)
def ex():
    l = {}
    exec('w = 3', globals(), l)
    return l
r(ex)
def ex2():
    exec('u = 4')
    return 'u' in globals()
r(ex2)
exec('gv = 9')
r(lambda: gv)
x_g = globals() is locals()
r(lambda: x_g)
r(lambda: vars() is globals())
r(lambda: globals() is globals())
r(lambda: 'r' in globals())
r(lambda: locals())
def f():
    a = 1
    b = 2
    return sorted(locals().items())
r(f)
def g2():
    a = 1
    return dir()
r(g2)
def g3(p):
    return vars()
r(lambda: g3(7))
r(lambda: vars(1))
class K:
    def __init__(self):
        self.z = 3
r(lambda: vars(K()))
r(lambda: [n for n in dir(K()) if not n.startswith('_')])
r(lambda: dir(K) == sorted(dir(K)))
r(lambda: [n for n in dir(K) if not n.startswith('__')])
class WithDir:
    def __dir__(self):
        return ['b', 'a']
r(lambda: dir(WithDir()))
class BadDir:
    def __dir__(self):
        return 1
r(lambda: dir(BadDir()))
r(lambda: eval('__name__'))
r(lambda: eval('__name__', {}))
r(lambda: exec('import sys', {'__builtins__': {}}))
r(lambda: eval('len("ab")', {'__builtins__': {'len': lambda s: 'mine'}}))
r(lambda: eval('ab', {}, {'ab': 1}))
r(lambda: eval('[x for x in range(3)]', {}))
r(lambda: eval('lambda: 1', {}).__name__)
r(lambda: exec('def k(): return 1', {}, 1))
r(lambda: compile('x = 1', 'f', 'eval'))
r(lambda: compile('x', 'f', 'exec').co_name)
def comp(src):
    ns = {}
    exec(compile(src, 'f', 'exec'), ns)
    return ns['x']
r(lambda: comp(b'# coding: latin-1\nx = "\xe9"'))
r(lambda: comp('# coding: latin-1\nx = "\xe9"'))
r(lambda: comp(b'x = "\xc3\xa9"'))
r(lambda: comp(b'\xef\xbb\xbfx = 1'))
r(lambda: compile('a\x00', 'f', 'exec'))
`)
}

// TestBuiltinIterators runs map, filter, zip, iter(), aiter(), anext(),
// reversed() and enumerate() and the other builtins with functions and
// classes written in Python.
func TestBuiltinIterators(t *testing.T) {
	bltinProgramDiff(t, `vals = [3, 2, 1, 0, 5]
r(lambda: list(iter(lambda: vals.pop(0), 0)))
r(lambda: vals)
r(lambda: list(map(lambda x, y: x * y, [1, 2, 3], (4, 5))))
r(lambda: list(map(lambda x: x, [1, 2], strict=True)))
r(lambda: list(map(lambda *a: a, [1, 2], [3], strict=True)))
r(lambda: list(map(lambda *a: a, [1], [3, 4], strict=True)))
r(lambda: list(map(lambda *a: a, [1], [2], [3, 4], strict=True)))
r(lambda: list(map(lambda *a: a, [1, 2], [3, 4], [5], strict=True)))
r(lambda: list(map(lambda *a: a, [1, 2], [3, 4], strict=False)))
r(lambda: map(abs, [1], strict=1, x=2))
r(lambda: map(abs, [1], x=2))
r(lambda: map(abs))
r(lambda: map(abs, 1))
r(lambda: list(map(lambda x: 1 / x, [1, 0])))
def gen_err():
    yield 1
    raise KeyError('g')
r(lambda: list(map(lambda *a: a, [1, 2], gen_err(), strict=True)))
r(lambda: list(map(lambda *a: a, gen_err(), [1, 2, 3], strict=True)))
r(lambda: list(map(lambda *a: a, [1], gen_err(), strict=True)))
r(lambda: list(zip([1, 2], gen_err(), strict=True)))
r(lambda: list(zip(gen_err(), [1, 2, 3], strict=True)))
r(lambda: list(zip([1], gen_err(), strict=True)))
m = map(abs, [-1, -2])
r(lambda: (m.__reduce__()[0], len(m.__reduce__()[1]), m.__reduce__()[1][0]))
m2 = map(abs, [1], strict=True)
r(lambda: m2.__reduce__()[2])
r(lambda: m2.__setstate__(False))
r(lambda: len(m2.__reduce__()))
r(lambda: list(filter(lambda x: x % 2, range(10))))
r(lambda: list(filter(None, [0, 1, '', 'a', [], [0]])))
r(lambda: list(filter(bool, [0, 2])))
r(lambda: filter(None))
r(lambda: filter(None, [1], x=1))
fl = filter(None, [1])
r(lambda: (fl.__reduce__()[0], fl.__reduce__()[1][0]))
r(lambda: list(filter(lambda x: 1 / x, [1, 0])))
class BadBool:
    def __bool__(self):
        raise ValueError('bool')
r(lambda: list(filter(None, [BadBool()])))
r(lambda: list(zip('ab', range(3), [None] * 5)))
r(lambda: list(zip()))
r(lambda: list(zip([1, 2], [3], strict=True)))
r(lambda: list(zip([1], [3, 4], strict=True)))
r(lambda: list(zip([1], [3], [4, 5], strict=True)))
r(lambda: list(zip([1, 2], [3, 4], [5], strict=True)))
r(lambda: list(zip([1, 2], strict=True)))
r(lambda: zip([1], x=1))
r(lambda: zip(1))
z = zip([1], [2], strict=True)
r(lambda: (z.__reduce__()[0], len(z.__reduce__())))
r(lambda: z.__setstate__(0))
r(lambda: len(z.__reduce__()))
zz = zip([1, 2], [3, 4])
r(lambda: [t for t in zz])
class MyMap(map):
    pass
class MyFilter(filter):
    pass
class MyZip(zip):
    pass
r(lambda: list(MyMap(abs, [-1])))
r(lambda: list(MyFilter(None, [0, 1])))
r(lambda: list(MyZip([1], [2])))
r(lambda: MyFilter(None, [1], x=1))
r(lambda: MyFilter(None))
r(lambda: list(MyZip([1], [2, 3], strict=True)))
r(lambda: list(MyMap(pow, [2], [3, 4], strict=True)))
r(lambda: MyMap(abs))
class InitFilter(filter):
    def __init__(self, *args, **kw):
        self.kw = kw
r(lambda: InitFilter(None, [1], x=1).kw)
r(lambda: type(MyMap(abs, [1])).__name__)
class AI:
    def __init__(self):
        self.i = 0
    def __aiter__(self):
        return self
    async def __anext__(self):
        self.i += 1
        if self.i > 2:
            raise StopAsyncIteration
        return self.i
def run(coro):
    try:
        coro.send(None)
    except StopIteration as e:
        return e.value
a = AI()
r(lambda: aiter(a) is a)
r(lambda: run(anext(a)))
r(lambda: run(anext(a)))
r(lambda: run(anext(a, 'd')))
r(lambda: run(anext(a)))
r(lambda: anext(1))
r(lambda: aiter(1))
r(lambda: anext())
r(lambda: anext(a, 1, 2))
class O:
    pass
o = O()
r(lambda: setattr(o, 'a', 1))
r(lambda: o.a)
r(lambda: getattr(o, 'a'))
r(lambda: hasattr(o, 'a'))
r(lambda: delattr(o, 'a'))
r(lambda: hasattr(o, 'a'))
r(lambda: delattr(o, 'a'))
r(lambda: getattr(o, 'a', 'dflt'))
class Prop:
    @property
    def p(self):
        raise KeyError('k')
    @property
    def q(self):
        raise AttributeError('q missing')
r(lambda: hasattr(Prop(), 'p'))
r(lambda: hasattr(Prop(), 'q'))
r(lambda: getattr(Prop(), 'q', 5))
r(lambda: getattr(Prop(), 'p', 5))
class Rnd:
    def __round__(self, n=None):
        return ('round', n)
r(lambda: round(Rnd()))
r(lambda: round(Rnd(), 3))
r(lambda: round(Rnd(), None))
class Sm:
    def __add__(self, o):
        return 'S+' + repr(o)
    def __radd__(self, o):
        return repr(o) + '+S'
r(lambda: sum([Sm()]))
r(lambda: sum([1, Sm()]))
r(lambda: sum([2.5, Sm()]))
r(lambda: sum([1j, Sm()]))
r(lambda: sum([Sm(), 1]))
def bad():
    yield 1
    raise ValueError('boom')
r(lambda: max(bad()))
r(lambda: min([1, 2], key=lambda x: 1 / 0))
r(lambda: sum(bad()))
r(lambda: sum(bad(), 0.5))
r(lambda: sum(bad(), 1j))
r(lambda: sum(bad(), []))
r(lambda: any(bad()))
r(lambda: all(bad()))
r(lambda: all(x for x in [1, 2]))
r(lambda: sorted([3, 1, 2], key=lambda x: -x))
r(lambda: sorted([3, 1, 2], key=lambda x: -x, reverse=True))
r(lambda: next(bad(), 'x'))
def bad_next():
    raise ValueError('first')
    yield
r(lambda: next(bad_next(), 'x'))
class NoRev:
    __reversed__ = None
    def __len__(self):
        return 1
    def __getitem__(self, i):
        return i
r(lambda: reversed(NoRev()))
class Seq:
    def __len__(self):
        return 3
    def __getitem__(self, i):
        return i * 10
r(lambda: list(reversed(Seq())))
class BadLen:
    def __len__(self):
        raise ValueError('len')
    def __getitem__(self, i):
        return i
r(lambda: reversed(BadLen()))
class OnlyGetitem:
    def __getitem__(self, i):
        return i
r(lambda: reversed(OnlyGetitem()))
class ShortSeq:
    def __len__(self):
        return 3
    def __getitem__(self, i):
        if i == 1:
            raise IndexError(i)
        return i
r(lambda: list(reversed(ShortSeq())))
class ErrSeq:
    def __len__(self):
        return 2
    def __getitem__(self, i):
        raise KeyError(i)
r(lambda: list(reversed(ErrSeq())))
class OwnRev:
    def __reversed__(self):
        return 'own'
r(lambda: reversed(OwnRev()))
class MyRev(reversed):
    pass
r(lambda: list(MyRev([1, 2])))
r(lambda: list(MyRev((1, 2))))
r(lambda: MyRev((1, 2), x=1))
class InitRev(reversed):
    def __init__(self, *a, **k):
        pass
r(lambda: list(InitRev((1, 2), x=1)))
class MyEnum(enumerate):
    pass
r(lambda: list(MyEnum('ab', start=1)))
r(lambda: MyEnum('ab', foo=1))
class InitEnum(enumerate):
    def __init__(self, *a, **k):
        pass
r(lambda: list(InitEnum('ab', 1)))
def tryrange():
    class MyRange(range):
        pass
r(tryrange)
class Idx:
    def __index__(self):
        return 3
r(lambda: list(enumerate('ab', Idx())))
r(lambda: list(range(Idx())))
r(lambda: range(Idx())[Idx()])
r(lambda: chr(Idx() and 65))
r(lambda: hex(Idx()))
r(lambda: list(enumerate(iter(bad()), 1)))
r(lambda: callable(O))
r(lambda: callable(o))
r(lambda: isinstance(o, O))
r(lambda: issubclass(O, object))
r(lambda: id(o) == id(o))
r(lambda: hash(O) == hash(O))
r(lambda: len(O()))
class L:
    def __len__(self):
        return -1
r(lambda: len(L()))
class BigLen:
    def __len__(self):
        return 2**70
r(lambda: len(BigLen()))
`)
}

// TestBuiltinModule compares the names of the builtins module, the
// docstrings and text signatures of its functions and types, and the
// sizes of the objects of its types.
func TestBuiltinModule(t *testing.T) {
	bltinProgramDiff(t, `import builtins
funcs = sorted(n for n, v in vars(builtins).items() if type(v) is type(len) and n != 'open')
r(lambda: funcs)
for n in funcs:
    f = getattr(builtins, n)
    print(n, repr(f.__doc__), repr(f.__text_signature__), repr(f.__qualname__), repr(f.__module__), repr(f.__self__ is builtins))
types_ = sorted(n for n, v in vars(builtins).items()
                if isinstance(v, type) and not issubclass(v, BaseException) and n not in ('bytearray', 'memoryview')
                and not n.startswith('__'))
r(lambda: types_)
for n in ['filter', 'map', 'zip', 'range', 'enumerate', 'reversed']:
    tp = getattr(builtins, n)
    print(n, repr(tp.__doc__), repr(tp.__text_signature__), tp.__flags__ & (1 << 10), tp.__flags__ & (1 << 14))
    print(' ', sorted(vars(tp)))
    for m in sorted(vars(tp)):
        if not m.startswith('__') or m in ('__reduce__', '__setstate__', '__length_hint__', '__reversed__', '__class_getitem__'):
            print(' ', m, repr(getattr(vars(tp)[m], '__doc__', None)))
for it in [iter(range(1)), iter(range(2**64)), enumerate([]), reversed((1,)), filter(None, []), map(abs, []), zip(), range(3)]:
    tp = type(it)
    print(tp.__name__, it.__sizeof__(), repr(tp.__doc__), tp.__flags__ & (1 << 10))
    print(' ', sorted(vars(tp)))
    for m in sorted(vars(tp)):
        if m in ('__reduce__', '__setstate__', '__length_hint__'):
            print(' ', m, repr(vars(tp)[m].__doc__))
r(lambda: [vars(builtins)[n] for n in ('None', 'Ellipsis', 'NotImplemented', 'False', 'True', '__debug__')])
r(lambda: builtins.__name__)
r(lambda: builtins.__doc__)
excs = sorted(n for n, v in vars(builtins).items() if isinstance(v, type) and issubclass(v, BaseException))
r(lambda: excs)
r(lambda: sorted(n for n in vars(builtins) if n.startswith('__') and n not in ('__loader__', '__spec__', '__package__')))
r(lambda: enumerate[int])
r(lambda: (enumerate.__class_getitem__.__name__, enumerate.__class_getitem__.__self__ is enumerate))
r(lambda: range.start.__doc__)
`)
}

// TestBuiltinID checks that id() tells objects apart as `is` does: the ints
// and floats held in values have ids made of their values, which no object
// has.
func TestBuiltinID(t *testing.T) {
	b := newBltinT(t)
	ts := b.ts
	id := func(v Value) *big.Int {
		t.Helper()
		return longBig(mustOK(t, ts, b.call("id", v)))
	}
	l := b.list()
	s := bltinStr("abc")
	values := []Value{
		MakeInt(0), MakeInt(1), MakeInt(-1), MakeInt(1 << 62), MakeInt(math.MinInt64), MakeInt(math.MaxInt64),
		MakeFloat(0), MakeFloat(math.Copysign(0, -1)), MakeFloat(1), MakeFloat(-1), MakeFloat(math.Inf(1)),
		MakeFloat(math.NaN()), bltinPow2(70), l, s, Py_None, Py_True, Py_False,
	}
	for _, v := range values {
		for _, w := range values {
			same := id(v).Cmp(id(w)) == 0
			if same != Is(v, w) {
				t.Errorf("id(%s) == id(%s) is %v, but `is` gives %v", reprOf(t, ts, v), reprOf(t, ts, w), same, Is(v, w))
			}
		}
	}
	if id(MakeInt(5)).Cmp(id(MakeInt(5))) != 0 || id(MakeFloat(2.5)).Cmp(id(MakeFloat(2.5))) != 0 {
		t.Error("equal inline values have different ids")
	}
	if id(l).Cmp(id(l)) != 0 || id(l).Cmp(id(b.list())) == 0 {
		t.Error("the ids of lists do not follow their identity")
	}
	for _, v := range []Value{l, s, Py_None} {
		if id(v).Bit(0) != 0 {
			t.Errorf("the id of %s is odd", reprOf(t, ts, v))
		}
	}
}

// TestFileObject checks PyFile_GetLine with a size, which no builtin uses,
// and PyObject_AsFileDescriptor, whose errors are compared with what
// CPython's select.select() raises for the same objects.
func TestFileObject(t *testing.T) {
	b := newBltinT(t)
	ts := b.ts
	// newF returns an object whose fileno() returns v.
	newF := func(v Value) Value {
		next := mustOK(t, ts, b.attr(PyObject_GetIter(ts, b.list(v)), "__next__"))
		return b.newObject("F", "fileno", next)
	}
	fd := func(o Value) Value {
		n := PyObject_AsFileDescriptor(ts, o)
		if n == -1 {
			return NULL
		}
		return MakeInt(int64(n))
	}
	sel := func(py string) string { return "select.select([" + py + "], [], [], 0)" }
	b.diff("import select\nclass F:\n    def __init__(self, v):\n        self.v = v\n    def fileno(self):\n        return self.v\n", []bltinCase{
		{sel("-1"), func() Value { return fd(MakeInt(-1)) }},
		{sel("'x'"), func() Value { return fd(bltinStr("x")) }},
		{sel("F('x')"), func() Value { return fd(newF(bltinStr("x"))) }},
		{sel("F(-3)"), func() Value { return fd(newF(MakeInt(-3))) }},
		{sel("2**40"), func() Value { return fd(MakeInt(1 << 40)) }},
		{sel("F(2**40)"), func() Value { return fd(newF(MakeInt(1 << 40))) }},
		{sel("1.5"), func() Value { return fd(MakeFloat(1.5)) }},
	})
	for _, c := range []struct {
		o    Value
		want int
	}{{MakeInt(5), 5}, {newF(MakeInt(7)), 7}, {newF(Py_False), 0}} {
		if got := PyObject_AsFileDescriptor(ts, c.o); got != c.want || PyErr_Occurred(ts) != nil {
			t.Errorf("PyObject_AsFileDescriptor(%s) = %d, want %d", reprOf(t, ts, c.o), got, c.want)
			PyErr_Clear(ts)
		}
	}

	// The readline of lines is the pop of a list: readline() takes its
	// last item and readline(2) its item 2.
	items := b.list(bltinStr(""), bltinStr(""), bltinStr("abc\n"), MakeInt(1), bltinStr("xy"), bltinStr("fg\n"), bltinBytes("de\n"))
	lines := b.newObject("Lines", "readline", mustOK(t, ts, b.attr(items, "pop")))
	for _, c := range []struct {
		n    int
		want string
	}{
		{2, "'abc\\n'"}, // no newline is stripped with a size
		{-1, "b'de'"},
		{-1, "'fg'"},
		{-1, "'xy'"},
		{-1, "TypeError: object.readline() returned non-string"},
		{0, "''"}, // no EOFError without a negative size
		{-1, "EOFError: EOF when reading a line"},
	} {
		if got := b.outcome(PyFile_GetLine(ts, lines, c.n)); got != c.want {
			t.Errorf("PyFile_GetLine(f, %d) = %s, want %s", c.n, got, c.want)
		}
	}
	if got := b.outcome(PyFile_GetLine(ts, MakeInt(1), -1)); got != "AttributeError: 'int' object has no attribute 'readline'" {
		t.Errorf("PyFile_GetLine of an int: %s", got)
	}
	if PyFile_WriteString(ts, "x", NULL) != -1 || b.outcome(NULL) != "SystemError: null file for PyFile_WriteString" {
		t.Error("PyFile_WriteString with a NULL file")
	}
	if PyFile_WriteObject(ts, MakeInt(1), NULL, 0) != -1 || b.outcome(NULL) != "TypeError: writeobject with NULL file" {
		t.Error("PyFile_WriteObject with a NULL file")
	}
	w := b.newWriter()
	if PyFile_WriteObject(ts, bltinStr("a"), w, 0) != 0 || PyFile_WriteObject(ts, bltinStr("b"), w, Py_PRINT_RAW) != 0 ||
		PyFile_WriteString(ts, "c", w) != 0 || _PyFile_Flush(ts, w) != 0 {
		t.Fatalf("writing: %s", formatExceptionForPanic(ts))
	}
	if got := b.written(w); got != "'a'bc" {
		t.Errorf("written: %q, want %q", got, "'a'bc")
	}
}

// TestBuiltinPrintNoArgs calls print() through vectorcall with no argument
// array (C's NULL args), as PyObject_CallNoArgs does.
func TestBuiltinPrintNoArgs(t *testing.T) {
	b := newBltinT(t)
	stdout := b.setUpSys()
	if v := PyObject_CallNoArgs(b.ts, b.get("print")); v.IsNULL() {
		t.Fatalf("print(): %s", b.outcome(v))
	}
	if got := b.written(stdout); got != "\n" {
		t.Errorf("print() wrote %q, want a newline", got)
	}
}

// compile() with PyCF_ALLOW_TOP_LEVEL_AWAIT makes the code of a coroutine of a
// module that awaits, as python -m asyncio runs what is typed.
func TestCompileTopLevelAwaitSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import ast, asyncio, inspect, re, sys, types
F = ast.PyCF_ALLOW_TOP_LEVEL_AWAIT
def show(v):
    return re.sub(' at 0x[0-9a-f]+', '', repr(v))
sys.displayhook = lambda v: print('shown', show(v))

async def f(x=5):
    await asyncio.sleep(0)
    return x
async def agen(n):
    for i in range(n):
        yield i
class CM:
    async def __aenter__(self): print('enter'); return self
    async def __aexit__(self, *exc): print('exit', exc[0])

def run(src, mode, flags=F, how='eval'):
    ns = {'f': f, 'agen': agen, 'CM': CM}
    try:
        code = compile(src, '<top>', mode, flags)
        r = eval(code, ns) if how == 'eval' else types.FunctionType(code, ns)()
        print(mode, hex(code.co_flags), type(r).__name__, end=' ')
        if inspect.iscoroutine(r):
            r = asyncio.run(r)
        print(show(r), {k: v for k, v in ns.items() if k in 'abxy'})
    except BaseException as e:
        print(mode, type(e).__name__, e, getattr(e, 'text', None))

for src in ('await f()', 'f', '[await f(i) for i in range(2)]', '[i async for i in agen(3)]',
            '{i: await f(i) async for i in agen(2)}', '(i async for i in agen(3))',
            'await f(await f(2)) + 1', 'lambda: await f()', 'yield 1'):
    for mode in ('eval', 'exec', 'single'):
        run(src, mode)
        run(src, mode, how='call')
    run(src, 'eval', 0)
for src in ('a = await f()', 'async for x in agen(3): y = x', 'async with CM() as c: b = 1; await f()',
            'async with CM(): 1/0', 'assert not await f(0); a = 1', 'def g(): await f()',
            'class C: await f()', 'if 0: await f()\na = 1', 'raise StopIteration(3)',
            'await f(); raise StopIteration(3)', 'return await f()',
            'import asyncio\nx = await asyncio.gather(f(1), f(2))', 'x: int = await f()',
            'async def h(): yield 1\na = [i async for i in h()]', 'try:\n  await f()\nfinally:\n  a = 2'):
    run(src, 'exec')
    run(src, 'exec', how='call')
    run(src, 'exec', 0)
`)
}

// TestTopLevelAwait covers await in code compiled with
// PyCF_ALLOW_TOP_LEVEL_AWAIT, and the errors of await and yield in every place
// where they are not allowed.
func TestTopLevelAwait(t *testing.T) {
	checkSameAsCPython(t, `
import ast, types
f = ast.PyCF_ALLOW_TOP_LEVEL_AWAIT
samples = [
    'a = await sleep(0, result=1)', 'await x', 'a = [await sleep(0, x) async for x in arange(2)][1]',
    'a = [await sleep(0, 1) for _ in [0]][0]', 'a = {await sleep(0, 1) for _ in [0]}.pop()',
    'a = {0: await sleep(0, 1) for _ in [0]}[0]', 'a = (lambda x=[await sleep(0, 1) for _ in [0]]: x)()[0]',
    'a = await sleep(0, 1) if await sleep(0, 1) else 0', 'x: int = await sleep(0, 3); a = x',
    'assert not await sleep(0); a = 1', 'async for x in arange(3): a = x', 'def f(): await x',
    'async def f(): return await x\na = f', 'class A: await x', 'class A:\n  a = [await x for y in z]',
    'def f(): [await x for y in z]', 'lambda: await x', 'a = (await sleep(0, i) for i in (1, 2))',
    'def f(a=await sleep(0, 5)): return a\na = f()', '@(await sleep(0, lambda f: 6))\ndef a(): pass',
    'yield 1', 'yield from x', 'async def f(): yield from x', 'await x; yield 1',
]
async def sleep(delay, result=None): return result
async def arange(n):
    for i in range(n): yield i
for flags in (0, f):
    for mode in ('exec', 'single', 'eval'):
        for s in samples:
            for tree in (0, ast.PyCF_ONLY_AST):
                try:
                    c = compile(s, '?', mode, flags=flags | tree)
                    if tree:
                        c = compile(c, '?', mode, flags=flags)
                except SyntaxError as e:
                    print(flags, mode, s.encode(), e, e.offset, e.end_offset)
                    continue
                ns = {'sleep': sleep, 'arange': arange}
                try:
                    r = eval(c, ns)
                    if isinstance(r, types.CoroutineType): r.send(None)
                except StopIteration: pass
                except NameError as e: print(e)
                a = ns.get('a')
                print(flags, mode, s.encode(), c.co_flags, a if isinstance(a, (int, list)) else type(a))
`)
}
