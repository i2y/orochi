package vm

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// The differential tests of str (unicodeobject.go, unicode_methods.go,
// stringlib.go, unicode_codecs.go, unicode_format.go). Each case is a
// Python expression, which CPython 3.15 evaluates (runCPython), and the
// same computation in orochi through the slots and the methods of
// PyUnicode_Type (see ucTest.callMethod). What they give must print the
// same: the result, with its type and the code points of each str escaped
// (show), or the type and the message of the exception raised.

// ucPrelude defines r(), which prints the outcome of a case, show() and
// esc(), which render its value with only ASCII characters, and S, a
// subclass of str.
const ucPrelude = `def esc(s):
    out = []
    for c in s:
        o = ord(c)
        if c == '\\':
            out.append('\\\\')
        elif 0x20 <= o < 0x7f:
            out.append(c)
        elif o < 0x100:
            out.append('\\x%02x' % o)
        elif o < 0x10000:
            out.append('\\u%04x' % o)
        else:
            out.append('\\U%08x' % o)
    return ''.join(out)
def show(v):
    if isinstance(v, str):
        return type(v).__name__ + "'" + esc(v) + "'"
    if v is None or isinstance(v, (int, float, bytes)):
        return repr(v)
    if isinstance(v, tuple):
        return '(' + ', '.join(map(show, v)) + ')'
    if isinstance(v, list):
        return '[' + ', '.join(map(show, v)) + ']'
    if isinstance(v, dict):
        return '{' + ', '.join(show(k) + ': ' + show(x) for k, x in v.items()) + '}'
    if isinstance(v, type):
        return '<' + v.__name__ + '>'
    return '?' + type(v).__name__
def r(f):
    try:
        print(show(f()))
    except Exception as e:
        print(f"{type(e).__name__}: {esc(str(e))}")
class S(str):
    pass
`

// ucCase is one line of a differential test: py is a Python expression,
// whose outcome r() prints in CPython, and fn computes the same in
// orochi.
type ucCase struct {
	py string
	fn func() Value
}

// ucArg is a value of a case: its Python expression, its value in orochi
// and, for a keyword argument, its keyword.
type ucArg struct {
	py string
	v  Value
	kw string
}

// ucTest holds the thread state of a test and orochi's S, the subclass
// of str that the prelude defines.
type ucTest struct {
	t     *testing.T
	ts    *ThreadState
	sType Value
}

// ucSubType is S. It is a static type, as a C extension would define it,
// so that making it runs no Python code (type() calls
// __init_subclass__); its instances are those of class S(str) as far as
// str is concerned.
var ucSubType = TypeObject{
	TpName:  "S",
	TpBase:  &PyUnicode_Type,
	TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
}

// newUCTest returns the ucTest of t, whose interpreter has the builtins
// module if it can be made (the __reduce__ of the iterators returns the
// builtin iter; only those cases need it).
func newUCTest(t *testing.T) *ucTest {
	ts := newTestThreadState(t)
	if mod := _PyBuiltin_Init(ts); !mod.IsNULL() {
		ts.interp.builtins = _PyModule_GetDict(mod)
	} else {
		t.Logf("no builtins module: _PyBuiltin_Init: %s", formatExceptionForPanic(ts))
		PyErr_Clear(ts)
	}
	if PyType_Ready(ts, &ucSubType) < 0 {
		t.Fatalf("PyType_Ready: %s", formatExceptionForPanic(ts))
	}
	return &ucTest{t: t, ts: ts, sType: typeValue(&ucSubType)}
}

// diff runs the cases in CPython and compares each line it prints with
// the outcome of the case in orochi.
func (u *ucTest) diff(cases []ucCase) {
	u.diffAs(cases, runCPython)
}

// diffAs runs the cases with the CPython of run and compares each line it
// prints with the outcome of the case in orochi.
func (u *ucTest) diffAs(cases []ucCase, run func(testing.TB, string) string) {
	t := u.t
	t.Helper()
	var b strings.Builder
	b.WriteString(ucPrelude)
	for _, c := range cases {
		fmt.Fprintf(&b, "r(lambda: %s)\n", c.py)
	}
	out := run(t, b.String())
	want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), out)
	}
	for i, c := range cases {
		if got := u.run(c); got != want[i] {
			t.Errorf("%s\n got: %s\nwant: %s", c.py, got, want[i])
		}
	}
}

// run returns the outcome of the case c in orochi, or the panic it
// raises.
func (u *ucTest) run(c ucCase) (outcome string) {
	defer func() {
		if r := recover(); r != nil {
			PyErr_Clear(u.ts)
			outcome = fmt.Sprint("panic: ", r)
		}
	}()
	return u.outcome(c.fn())
}

// outcome is what r() prints for the result v: show(v), or the type and
// message of the exception raised when v is NULL.
func (u *ucTest) outcome(v Value) string {
	t, ts := u.t, u.ts
	t.Helper()
	if v.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			return "NULL without an exception"
		}
		msg := PyObject_Str(ts, exc)
		if msg.IsNULL() {
			t.Fatalf("str() of the exception: %s", formatExceptionForPanic(ts))
		}
		return _PyType_Name(Py_TYPE(exc)) + ": " + ucEsc(asStr(msg))
	}
	if PyErr_Occurred(ts) != nil {
		return "a result with an exception set: " + formatExceptionForPanic(ts)
	}
	return u.show(v)
}

// show is show(v) of ucPrelude.
func (u *ucTest) show(v Value) string {
	t, ts := u.t, u.ts
	t.Helper()
	var items []Value
	var open, close string
	switch {
	case PyUnicode_Check(v):
		return _PyType_Name(Py_TYPE(v)) + "'" + ucEsc(asStr(v)) + "'"
	case Is(v, Py_None) || PyLong_Check(v) || PyFloat_Check(v) || PyBytes_Check(v):
		return reprOf(t, ts, v)
	case PyTuple_Check(v):
		items, open, close = asTuple(v).ObItem, "(", ")"
	case PyList_Check(v):
		items, open, close = asList(v).ObItem, "[", "]"
	case PyDict_Check(v):
		var parts []string
		var pos int
		var key, value Value
		for PyDict_Next(v, &pos, &key, &value) {
			parts = append(parts, u.show(key)+": "+u.show(value))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case PyType_Check(v):
		return "<" + _PyType_Name(cast[TypeObject](v.O)) + ">"
	default:
		return "?" + _PyType_Name(Py_TYPE(v))
	}
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = u.show(item)
	}
	return open + strings.Join(parts, ", ") + close
}

// ucEsc is esc(s) of ucPrelude.
func ucEsc(s *StrObject) string {
	var b strings.Builder
	for i := range PyUnicode_GET_LENGTH(s) {
		c := PyUnicode_READ_CHAR(s, i)
		switch {
		case c == '\\':
			b.WriteString(`\\`)
		case 0x20 <= c && c < 0x7f:
			b.WriteRune(c)
		case c < 0x100:
			fmt.Fprintf(&b, `\x%02x`, c)
		case c < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, c)
		default:
			fmt.Fprintf(&b, `\U%08x`, c)
		}
	}
	return b.String()
}

// ucQuote returns the Python literal of the str of the code points cps.
func ucQuote(cps []rune) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, c := range cps {
		switch {
		case c == '\\' || c == '\'':
			b.WriteByte('\\')
			b.WriteRune(c)
		case 0x20 <= c && c < 0x7f:
			b.WriteRune(c)
		case c < 0x100:
			fmt.Fprintf(&b, `\x%02x`, c)
		case c < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, c)
		default:
			fmt.Fprintf(&b, `\U%08x`, c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// The values of the cases.

// ucS is the str s.
func ucS(s string) ucArg { return ucArg{py: ucQuote([]rune(s)), v: PyUnicode_FromString(s)} }

// ucR is the str of the code points cps, which may be surrogates.
func ucR(cps ...rune) ucArg { return ucArg{py: ucQuote(cps), v: PyUnicode_FromRunes(cps)} }

// ucI is the int i.
func ucI(i int64) ucArg { return ucArg{py: strconv.FormatInt(i, 10), v: MakeInt(i)} }

// ucF is the float f, which is finite.
func ucF(f float64) ucArg {
	py := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(py, ".e") {
		py += ".0"
	}
	return ucArg{py: py, v: PyFloat_FromDouble(f)}
}

// ucB is the bytes b.
func ucB(b string) ucArg {
	var q strings.Builder
	q.WriteString("b'")
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == '\\' || c == '\'':
			q.WriteByte('\\')
			q.WriteByte(c)
		case 0x20 <= c && c < 0x7f:
			q.WriteByte(c)
		default:
			fmt.Fprintf(&q, `\x%02x`, c)
		}
	}
	q.WriteByte('\'')
	return ucArg{py: q.String(), v: PyBytes_FromString(b)}
}

// ucT is the tuple of items.
func ucT(items ...ucArg) ucArg {
	pys := make([]string, len(items))
	vs := make([]Value, len(items))
	for i, item := range items {
		pys[i], vs[i] = item.py, item.v
	}
	py := "(" + strings.Join(pys, ", ") + ")"
	if len(items) == 1 {
		py = "(" + pys[0] + ",)"
	}
	return ucArg{py: py, v: PyTuple_Pack(vs...)}
}

// ucL is the list of items.
func ucL(items ...ucArg) ucArg {
	pys := make([]string, len(items))
	vs := make([]Value, len(items))
	for i, item := range items {
		pys[i], vs[i] = item.py, item.v
	}
	return ucArg{py: "[" + strings.Join(pys, ", ") + "]", v: listFromSlice(vs).value()}
}

// ucX is the value v of the Python expression py.
func ucX(py string, v Value) ucArg { return ucArg{py: py, v: v} }

// ucKw is the keyword argument kw=a.
func ucKw(kw string, a ucArg) ucArg {
	a.kw = kw
	return a
}

var (
	ucNone  = ucArg{py: "None", v: Py_None}
	ucTrue  = ucArg{py: "True", v: Py_True}
	ucFalse = ucArg{py: "False", v: Py_False}
	ucStr   = ucArg{py: "str", v: typeValue(&PyUnicode_Type)}
)

// d is the dict of the keys and values kv.
func (u *ucTest) d(kv ...ucArg) ucArg {
	d := PyDict_New()
	var pys []string
	for i := 0; i < len(kv); i += 2 {
		if PyDict_SetItem(u.ts, d, kv[i].v, kv[i+1].v) != 0 {
			u.t.Fatalf("PyDict_SetItem: %s", formatExceptionForPanic(u.ts))
		}
		pys = append(pys, kv[i].py+": "+kv[i+1].py)
	}
	return ucArg{py: "{" + strings.Join(pys, ", ") + "}", v: d}
}

// sub is S(s), an instance of the subclass of str.
func (u *ucTest) sub(s string) ucArg {
	v := mustOK(u.t, u.ts, PyObject_Vectorcall(u.ts, u.sType, []Value{PyUnicode_FromString(s)}, nil))
	return ucArg{py: "S(" + ucQuote([]rune(s)) + ")", v: v}
}

// subType is the subclass S itself.
func (u *ucTest) subType() ucArg { return ucArg{py: "S", v: u.sType} }

// The cases.

// ucArgList is the Python argument list of args.
func ucArgList(args []ucArg) string {
	pys := make([]string, len(args))
	for i, a := range args {
		pys[i] = a.py
		if a.kw != "" {
			pys[i] = a.kw + "=" + a.py
		}
	}
	return strings.Join(pys, ", ")
}

// vectorcall calls callable with args, the keyword arguments last.
func (u *ucTest) vectorcall(callable Value, args []ucArg) Value {
	stack, kwnames := u.stack(args)
	return PyObject_Vectorcall(u.ts, callable, stack, kwnames)
}

// stack returns the arguments of the vectorcall protocol for args.
func (u *ucTest) stack(args []ucArg) ([]Value, *TupleObject) {
	var stack, names []Value
	for _, a := range args {
		if a.kw == "" {
			stack = append(stack, a.v)
		}
	}
	for _, a := range args {
		if a.kw != "" {
			stack = append(stack, a.v)
			names = append(names, internedValue(u.ts, a.kw))
		}
	}
	var kwnames *TupleObject
	if len(names) > 0 {
		kwnames = asTuple(PyTuple_Pack(names...))
	}
	return stack, kwnames
}

// call is the case fn(args...).
func (u *ucTest) call(fn ucArg, args ...ucArg) ucCase {
	return ucCase{fn.py + "(" + ucArgList(args) + ")", func() Value {
		return u.vectorcall(fn.v, args)
	}}
}

// m is the case recv.name(args...).
func (u *ucTest) m(recv ucArg, name string, args ...ucArg) ucCase {
	return ucCase{recv.py + "." + name + "(" + ucArgList(args) + ")", func() Value {
		return u.callMethod(recv.v, name, args)
	}}
}

// callMethod calls the method name of recv with args as the method
// descriptors of descrobject.c call a method (method_vectorcall_*): the C
// function of the PyMethodDef name, found along the MRO of the type of
// recv, with recv as self, or for a static method of the type recv, with
// a NULL self. The descriptor, which the type's dict holds, names the
// method in the messages of a wrong number of arguments. A name that no
// PyMethodDef has is looked up and called as Python does.
func (u *ucTest) callMethod(recv Value, name string, args []ucArg) Value {
	ts := u.ts
	typ, isType := Py_TYPE(recv), PyType_Check(recv)
	if isType {
		typ = cast[TypeObject](recv.O)
	}
	for _, base := range typ.TpMro.ObItem {
		bt := cast[TypeObject](base.O)
		for i := range bt.TpMethods {
			def := &bt.TpMethods[i]
			if def.MlName != name || (isType && def.MlFlags&METH_STATIC == 0) {
				continue
			}
			self := recv
			if isType {
				self = NULL
			}
			callable := _PyType_Lookup(ts, bt, asStr(internedValue(ts, name)))
			stack, kwnames := u.stack(args)
			return callMethodDef(ts, def, self, callable, stack, kwnames)
		}
	}
	meth := PyObject_GetAttr(ts, recv, internedValue(ts, name))
	if meth.IsNULL() {
		return NULL
	}
	return u.vectorcall(meth, args)
}

// op is the case (a op b) for a binary operator, a comparison or in.
func (u *ucTest) op(a ucArg, op string, b ucArg) ucCase {
	return ucCase{"(" + a.py + " " + op + " " + b.py + ")", func() Value {
		ts := u.ts
		switch op {
		case "+":
			return PyNumber_Add(ts, a.v, b.v)
		case "*":
			return PyNumber_Multiply(ts, a.v, b.v)
		case "%":
			return PyNumber_Remainder(ts, a.v, b.v)
		case "in", "not in":
			r := PySequence_Contains(ts, b.v, a.v)
			if r < 0 {
				return NULL
			}
			return PyBool_FromLong((r != 0) == (op == "in"))
		}
		cmp := map[string]int{"<": Py_LT, "<=": Py_LE, "==": Py_EQ, "!=": Py_NE, ">": Py_GT, ">=": Py_GE}
		return PyObject_RichCompare(ts, a.v, b.v, cmp[op])
	}}
}

// f is the case name(a), which fn computes in orochi.
func (u *ucTest) f(name string, fn func(Value) Value, a ucArg) ucCase {
	return ucCase{name + "(" + a.py + ")", func() Value { return fn(a.v) }}
}

// item is the case a[key].
func (u *ucTest) item(a, key ucArg) ucCase {
	return ucCase{a.py + "[" + key.py + "]", func() Value { return PyObject_GetItem(u.ts, a.v, key.v) }}
}

// slice is the case a[start:stop:step], an empty bound being None.
func (u *ucTest) slice(a ucArg, start, stop, step string) ucCase {
	bound := func(s string) Value {
		if s == "" {
			return Py_None
		}
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			u.t.Fatal(err)
		}
		return MakeInt(i)
	}
	return ucCase{a.py + "[" + start + ":" + stop + ":" + step + "]", func() Value {
		return PyObject_GetItem(u.ts, a.v, PySlice_New(bound(start), bound(stop), bound(step)))
	}}
}

// typeName is the case type(c).__name__.
func (u *ucTest) typeName(c ucCase) ucCase {
	return ucCase{"type(" + c.py + ").__name__", func() Value {
		v := c.fn()
		if v.IsNULL() {
			return NULL
		}
		return PyUnicode_FromString(_PyType_Name(Py_TYPE(v)))
	}}
}

func (u *ucTest) repr(v Value) Value  { return PyObject_Repr(u.ts, v) }
func (u *ucTest) ascii(v Value) Value { return PyObject_ASCII(u.ts, v) }
func (u *ucTest) str(v Value) Value   { return PyObject_Str(u.ts, v) }
func (u *ucTest) list(v Value) Value  { return PySequence_List(u.ts, v) }
func (u *ucTest) iter(v Value) Value  { return PyObject_GetIter(u.ts, v) }

func (u *ucTest) len(v Value) Value {
	n := PyObject_Size(u.ts, v)
	if n < 0 {
		return NULL
	}
	return PyLong_FromSsize_t(n)
}

func (u *ucTest) hash(v Value) Value {
	h := PyObject_Hash(u.ts, v)
	if h == -1 && PyErr_Occurred(u.ts) != nil {
		return NULL
	}
	return PyLong_FromLongLong(h)
}

// ucSamples are strs of each kind, with case, digits, spaces, line
// breaks and code points special to the methods.
var ucSamples = []string{
	"", "a", "abc", "ABC", "Abc", "aBC", "Hello World", "hello world", "they're bill's friends",
	" \t\n\r\x0b\x0c\x1c\x1d\x1e\x1f", "\u0085\u00a0", "a\u00a0b", "　abc　",
	"123", "١٢٣", "²³", "½", "一二", "𝟘𝟙", "Ⅻ",
	"é", "Éa", "ß", "ﬁ", "ŉ", "ǰ", "ǅungla", "ǆa", "İstanbul", "ΣΑΣ", "ΑΣ ΑΣ", "aΣ", "Σ", "Σa", "ΑΣ.", "ὈΔΥΣΣΕΎΣ",
	"𐐀𐐨", "a😀b", "日本語", "x̀", "_a1", "1a", "a·", "℘", "ⅰ", "\x00", "\x7f", " ", "\U000e0001",
	"A1a", "1A", "ǈ", "ῼ",
}

func TestUnicodeNew(t *testing.T) {
	u := newUCTest(t)
	S := u.subType()
	cases := []ucCase{
		u.call(ucStr),
		u.call(ucStr, ucS("abc")),
		u.call(ucStr, ucI(5)),
		u.call(ucStr, ucF(1.5)),
		u.call(ucStr, ucNone),
		u.call(ucStr, ucB("abc")),
		u.call(ucStr, ucT(ucS("a"), ucI(1))),
		u.call(ucStr, ucB("abc"), ucS("utf-8")),
		u.call(ucStr, ucB("abc"), ucS("ascii")),
		u.call(ucStr, ucB("\xc3\xa9"), ucS("utf-8")),
		u.call(ucStr, ucB("\xc3\xa9"), ucS("latin-1")),
		u.call(ucStr, ucB("\xff"), ucS("latin1")),
		u.call(ucStr, ucB("\xff"), ucS("utf-8")),
		u.call(ucStr, ucB("\xc3"), ucS("utf-8")),
		u.call(ucStr, ucB("\xe0\x80"), ucS("utf-8")),
		u.call(ucStr, ucB("a\xed\xa0\x80b"), ucS("utf-8")),
		u.call(ucStr, ucB("\xff"), ucS("ascii")),
		u.call(ucStr, ucB("\xff"), ucS("utf-8"), ucS("replace")),
		u.call(ucStr, ucB("\xff"), ucS("utf-8"), ucS("ignore")),
		u.call(ucStr, ucB("\xff"), ucS("utf-8"), ucS("backslashreplace")),
		u.call(ucStr, ucB("\xff"), ucS("utf-8"), ucS("surrogateescape")),
		u.call(ucStr, ucB("a\xed\xa0\x80b"), ucS("utf-8"), ucS("surrogatepass")),
		u.call(ucStr, ucB("\xff"), ucS("ascii"), ucS("replace")),
		u.call(ucStr, ucB("ab\xffc\xfe"), ucS("utf_8"), ucS("replace")),
		u.call(ucStr, ucB("\xf0\x9f\x98\x80"), ucS("UTF8")),
		u.call(ucStr, ucB("\xe6\x97\xa5"), ucS("utf-8")),
		u.call(ucStr, ucB("abc"), ucKw("errors", ucS("strict"))),
		u.call(ucStr, ucB("\xff"), ucKw("errors", ucS("replace"))),
		u.call(ucStr, ucKw("object", ucB("x")), ucKw("encoding", ucS("ascii"))),
		u.call(ucStr, ucKw("object", ucI(7))),
		u.call(ucStr, ucKw("encoding", ucS("utf-8"))),
		u.call(ucStr, ucS("abc"), ucS("utf-8")),
		u.call(ucStr, ucI(5), ucS("utf-8")),
		u.call(ucStr, ucB("a"), ucI(1)),
		u.call(ucStr, ucB("a"), ucS("utf-8"), ucI(1)),
		u.call(ucStr, ucB("a"), ucKw("encoding", ucI(1))),
		u.call(ucStr, ucB("a"), ucS("utf-8"), ucKw("errors", ucI(1))),
		u.call(ucStr, ucB("a"), ucS("utf-8\x00")),
		u.call(ucStr, ucB("a"), ucS("utf-8"), ucS("strict"), ucI(1)),
		u.call(ucStr, ucKw("x", ucI(1))),
		u.call(ucStr, ucI(1), ucKw("object", ucI(2))),
		u.call(S),
		u.call(S, ucS("abc")),
		u.call(S, ucI(5)),
		u.call(S, ucB("\xc3\xa9"), ucS("utf-8")),
		u.call(S, ucKw("object", ucS("é"))),
		u.call(S, ucS("日本")),
		u.call(S, ucS("a😀")),
		u.call(S, ucB("\xff"), ucS("utf-8")),
		u.call(S, u.sub("xyz")),
		u.call(ucStr, u.sub("xyz")),
	}
	u.diff(cases)
}

func TestUnicodeRepr(t *testing.T) {
	u := newUCTest(t)
	var cases []ucCase
	reprSamples := []ucArg{
		ucS(""), ucS("abc"), ucS("it's"), ucS(`a"b`), ucS(`a'b"c`), ucS("\n\t\r\\"),
		ucS("\x00\x01\x1f\x7f\u0080\u009f\u00a0\u00ad\u00ff"), ucS("é"), ucS("日本"), ucS("  "),
		ucS("😀"), ucS("\U000e0001"), ucS("\U0010ffff"), ucS("\ufeff￾"), ucR(0xd800), ucR('a', 0xdcff, 'b'),
		ucS("x̀"), ucS("͸"), ucS("a​b"), ucS("　"),
	}
	for _, a := range reprSamples {
		cases = append(cases,
			u.f("repr", u.repr, a), u.f("ascii", u.ascii, a), u.f("str", u.str, a),
			u.f("len", u.len, a), u.f("hash", u.hash, a))
	}
	sub := u.sub("a'b")
	cases = append(cases,
		u.f("repr", u.repr, sub), u.f("str", u.str, sub), u.f("ascii", u.ascii, sub),
		u.f("hash", u.hash, sub), u.f("len", u.len, sub),
		u.f("hash", u.hash, u.sub("")), u.f("hash", u.hash, ucS("")),
	)
	u.diff(cases)
}

func TestUnicodeOperators(t *testing.T) {
	u := newUCTest(t)
	cases := []ucCase{
		u.op(ucS("ab"), "+", ucS("cd")),
		u.op(ucS(""), "+", ucS("cd")),
		u.op(ucS("ab"), "+", ucS("")),
		u.op(ucS("ab"), "+", ucS("é")),
		u.op(ucS("é"), "+", ucS("日")),
		u.op(ucS("日"), "+", ucS("😀")),
		u.op(ucS("😀"), "+", ucS("a")),
		u.op(ucS("ab"), "+", ucI(5)),
		u.op(ucI(5), "+", ucS("ab")),
		u.op(u.sub("ab"), "+", ucS("c")),
		u.op(ucS("c"), "+", u.sub("ab")),
		u.op(u.sub(""), "+", ucS("c")),
		u.op(ucS("ab"), "*", ucI(3)),
		u.op(ucS("ab"), "*", ucI(1)),
		u.op(ucS("ab"), "*", ucI(0)),
		u.op(ucS("ab"), "*", ucI(-1)),
		u.op(ucS(""), "*", ucI(100)),
		u.op(ucS("a"), "*", ucI(5)),
		u.op(ucS("日"), "*", ucI(3)),
		u.op(ucS("😀é"), "*", ucI(2)),
		u.op(ucI(3), "*", ucS("ab")),
		u.op(ucS("ab"), "*", ucS("c")),
		u.op(ucS("ab"), "*", ucF(2.0)),
		u.op(ucS("ab"), "*", ucTrue),
		u.op(u.sub("ab"), "*", ucI(1)),
		u.op(ucS("a"), "in", ucS("abc")),
		u.op(ucS("bc"), "in", ucS("abc")),
		u.op(ucS("ac"), "in", ucS("abc")),
		u.op(ucS(""), "in", ucS("abc")),
		u.op(ucS(""), "in", ucS("")),
		u.op(ucS("é"), "in", ucS("abc")),
		u.op(ucS("日"), "in", ucS("日本")),
		u.op(ucS("a"), "in", ucS("日本")),
		u.op(ucS("😀"), "in", ucS("a😀")),
		u.op(ucS("本語"), "not in", ucS("日本語")),
		u.op(ucI(5), "in", ucS("abc")),
		u.op(ucNone, "in", ucS("abc")),
		u.op(ucS("a"), "<", ucS("b")),
		u.op(ucS("a"), "<", ucS("ab")),
		u.op(ucS("ab"), "<=", ucS("ab")),
		u.op(ucS("abc"), "==", ucS("abc")),
		u.op(ucS("abc"), "!=", ucS("abd")),
		u.op(ucS("é"), ">", ucS("z")),
		u.op(ucS("日"), "<", ucS("😀")),
		u.op(ucS("日本"), ">=", ucS("日")),
		u.op(ucS("￿"), "<", ucS("\U00010000")),
		u.op(ucS("a"), "==", ucI(5)),
		u.op(ucS("a"), "!=", ucI(5)),
		u.op(ucS("a"), "<", ucI(5)),
		u.op(u.sub("abc"), "==", ucS("abc")),
		u.op(u.sub("abc"), "<", ucS("abd")),
		u.op(ucS("%s-%d"), "%", ucT(ucS("a"), ucI(5))),
		u.op(ucS("%s"), "%", ucS("x")),
		u.op(ucS("%r|%a"), "%", ucT(ucS("é"), ucS("é"))),
		u.op(ucS("%(a)s %(b)r"), "%", u.d(ucS("a"), ucI(1), ucS("b"), ucS("x"))),
		u.op(ucS("%5.2f|%-4d|%x|%c|%c"), "%", ucT(ucF(1.5), ucI(7), ucI(255), ucI(65), ucS("日"))),
		u.op(ucS("abc"), "%", ucT()),
		u.op(ucS("abc"), "%", ucI(5)),
		u.op(ucS("abc"), "%", ucL()),
		u.op(ucS("%s"), "%", ucT()),
		u.op(ucS("%"), "%", ucT()),
		u.op(ucS("%d"), "%", ucS("x")),
		u.op(u.sub("%s!"), "%", ucS("x")),
	}
	u.diff(cases)
}

func TestUnicodeSubscript(t *testing.T) {
	u := newUCTest(t)
	var cases []ucCase
	for _, a := range []ucArg{ucS("abcdef"), ucS("aé日😀b"), ucS("日本語"), ucS("aé"), ucS("😀a"), ucS(""), u.sub("abc")} {
		for _, i := range []int64{0, 1, -1, 2, 5, -7, 100} {
			cases = append(cases, u.item(a, ucI(i)))
		}
		for _, s := range [][3]string{
			{"", "", ""}, {"1", "", ""}, {"", "-1", ""}, {"", "", "-1"}, {"", "", "2"}, {"1", "4", "2"},
			{"-2", "", ""}, {"3", "1", ""}, {"", "", "3"}, {"4", "0", "-2"}, {"0", "1", ""}, {"1", "2", ""},
			{"0", "100", ""}, {"-100", "2", ""}, {"", "", "100"}, {"2", "", "-1"},
		} {
			cases = append(cases, u.slice(a, s[0], s[1], s[2]))
		}
	}
	cases = append(cases,
		u.item(ucS("abc"), ucTrue),
		u.item(ucS("abc"), ucS("a")),
		u.item(ucS("abc"), ucF(1.5)),
		u.item(ucS("abc"), ucNone),
		u.item(ucS("abc"), ucX("2**100", PyNumber_Lshift(newTestThreadState(t), MakeInt(1), MakeInt(100)))),
		u.slice(ucS("abc"), "", "", "0"),
		u.typeName(u.slice(u.sub("abc"), "", "", "")),
		u.typeName(u.slice(u.sub("abc"), "1", "", "")),
		u.typeName(u.item(u.sub("abc"), ucI(0))),
	)
	u.diff(cases)
}

func TestUnicodeIter(t *testing.T) {
	u := newUCTest(t)
	ts := u.ts
	var cases []ucCase
	for _, a := range []ucArg{ucS(""), ucS("abc"), ucS("é\u00ff"), ucS("日本"), ucS("a😀"), u.sub("ab"), u.sub("é")} {
		cases = append(cases,
			u.f("list", u.list, a),
			u.typeName(u.f("iter", u.iter, a)),
			u.m(u.iterOf(a), "__length_hint__"),
			u.m(u.iterOf(a), "__reduce__"),
		)
	}
	// it.__setstate__(n) then list(it); __reduce__ of an exhausted iterator.
	for _, a := range []ucArg{ucS("abcd"), ucS("日本語")} {
		for _, n := range []int64{0, 2, -5, 100} {
			cases = append(cases, ucCase{
				fmt.Sprintf("(lambda it: (it.__setstate__(%d), list(it), it.__length_hint__()))(iter(%s))", n, a.py),
				func() Value {
					it := mustOK(t, ts, PyObject_GetIter(ts, a.v))
					st := u.callMethod(it, "__setstate__", []ucArg{ucI(n)})
					if st.IsNULL() {
						return NULL
					}
					l := PySequence_List(ts, it)
					if l.IsNULL() {
						return NULL
					}
					h := u.callMethod(it, "__length_hint__", nil)
					if h.IsNULL() {
						return NULL
					}
					return PyTuple_Pack(st, l, h)
				},
			})
		}
		cases = append(cases, ucCase{
			fmt.Sprintf("(lambda it: (list(it), it.__reduce__(), it.__setstate__(0), list(it)))(iter(%s))", a.py),
			func() Value {
				it := mustOK(t, ts, PyObject_GetIter(ts, a.v))
				l := PySequence_List(ts, it)
				if l.IsNULL() {
					return NULL
				}
				red := u.callMethod(it, "__reduce__", nil)
				if red.IsNULL() {
					return NULL
				}
				st := u.callMethod(it, "__setstate__", []ucArg{ucI(0)})
				if st.IsNULL() {
					return NULL
				}
				l2 := PySequence_List(ts, it)
				if l2.IsNULL() {
					return NULL
				}
				return PyTuple_Pack(l, red, st, l2)
			},
		})
	}
	cases = append(cases, u.m(u.iterOf(ucS("abc")), "__setstate__", ucS("x")))
	u.diff(cases)
}

// iterOf is iter(a).
func (u *ucTest) iterOf(a ucArg) ucArg {
	return ucArg{py: "iter(" + a.py + ")", v: mustOK(u.t, u.ts, PyObject_GetIter(u.ts, a.v))}
}

func TestUnicodeCase(t *testing.T) {
	u := newUCTest(t)
	var cases []ucCase
	for _, s := range ucSamples {
		a := ucS(s)
		for _, name := range []string{"lower", "upper", "capitalize", "casefold", "swapcase", "title"} {
			cases = append(cases, u.m(a, name))
		}
	}
	sub := u.sub("aBc")
	for _, name := range []string{"lower", "upper", "capitalize", "casefold", "swapcase", "title"} {
		cases = append(cases, u.m(sub, name), u.m(u.sub(""), name))
	}
	cases = append(cases, u.m(ucS("abc"), "upper", ucI(1)), u.m(ucS("abc"), "lower", ucKw("x", ucI(1))))
	u.diff(cases)
}

func TestUnicodePredicates(t *testing.T) {
	u := newUCTest(t)
	var cases []ucCase
	samples := append([]string{"Ab Cd", "AB CD", "ab cd", "a1", "١a", "Ǆ", "ǅ", "ǆ", "1", "\x1c", "\ufeff"}, ucSamples...)
	for _, s := range samples {
		a := ucS(s)
		for _, name := range []string{"isascii", "islower", "isupper", "istitle", "isspace", "isdecimal",
			"isdigit", "isnumeric", "isalpha", "isalnum", "isidentifier", "isprintable"} {
			cases = append(cases, u.m(a, name))
		}
	}
	cases = append(cases, u.m(ucR(0xd800), "isprintable"), u.m(ucR(0xd800), "isidentifier"),
		u.m(u.sub("abc"), "isalpha"), u.m(ucS("abc"), "isalpha", ucI(1)))
	u.diff(cases)
}

func TestUnicodeSearch(t *testing.T) {
	u := newUCTest(t)
	long := strings.Repeat("ab", 2500) + "abc"
	longNeedle := strings.Repeat("ab", 75) + "c"
	longArg := ucX("('ab'*2500 + 'abc')", PyUnicode_FromString(long))
	needleArg := ucX("('ab'*75 + 'c')", PyUnicode_FromString(longNeedle))
	wide := strings.Repeat("日本", 1500) + "日語"
	wideArg := ucX("('\\u65e5\\u672c'*1500 + '\\u65e5\\u8a9e')", PyUnicode_FromString(wide))
	wideNeedle := ucX("('\\u65e5\\u672c'*60 + '\\u65e5\\u8a9e')", PyUnicode_FromString(strings.Repeat("日本", 60)+"日語"))
	var cases []ucCase
	haystacks := []ucArg{ucS("abcabc"), ucS(""), ucS("aaa"), ucS("日本日本"), ucS("a😀b😀"), ucS("é\u00ffé")}
	needles := []ucArg{ucS("a"), ucS("bc"), ucS(""), ucS("abcabcd"), ucS("日"), ucS("本日"), ucS("😀"), ucS("é"), ucS("\u00ff"), ucS("aa"), ucS("z")}
	for _, h := range haystacks {
		for _, n := range needles {
			for _, name := range []string{"find", "rfind", "index", "rindex", "count", "startswith", "endswith"} {
				cases = append(cases, u.m(h, name, n))
			}
			cases = append(cases, u.m(h, "find", n, ucI(1)), u.m(h, "rfind", n, ucI(1), ucI(-1)),
				u.m(h, "count", n, ucI(-3)), u.m(h, "startswith", n, ucI(1)), u.m(h, "endswith", n, ucI(0), ucI(-1)))
		}
	}
	cases = append(cases,
		u.m(longArg, "find", needleArg), u.m(longArg, "rfind", needleArg), u.m(longArg, "count", needleArg),
		u.m(longArg, "index", needleArg), u.m(longArg, "count", ucS("ab")), u.m(longArg, "find", ucS("abd")),
		u.m(longArg, "count", ucS("bab")), u.m(longArg, "rfind", ucS("ba")), u.m(longArg, "find", ucS("c")),
		u.m(wideArg, "find", wideNeedle), u.m(wideArg, "rfind", wideNeedle), u.m(wideArg, "count", wideNeedle),
		u.m(wideArg, "count", ucS("日本")), u.m(wideArg, "find", ucS("語")), u.m(wideArg, "find", ucS("a")),
		u.m(ucS("abc"), "find", ucS(""), ucI(3)),
		u.m(ucS("abc"), "find", ucS(""), ucI(4)),
		u.m(ucS("abc"), "rfind", ucS(""), ucI(4)),
		u.m(ucS("abc"), "count", ucS(""), ucI(10)),
		u.m(ucS("abc"), "count", ucS(""), ucI(1), ucI(2)),
		u.m(ucS("abc"), "find", ucS("b"), ucNone, ucNone),
		u.m(ucS("abc"), "find", ucS("b"), ucNone, ucI(1)),
		u.m(ucS("abc"), "find", ucS("c"), ucI(-1)),
		u.m(ucS("abc"), "find", ucS("c"), ucI(-100), ucI(100)),
		u.m(ucS("abc"), "find", ucS("c"), ucTrue),
		u.m(ucS("abc"), "find", ucS("c"), ucX("2**100", PyNumber_Lshift(u.ts, MakeInt(1), MakeInt(100)))),
		u.m(ucS("abc"), "find", ucS("c"), ucF(1.0)),
		u.m(ucS("abc"), "find", ucI(1)),
		u.m(ucS("abc"), "find"),
		u.m(ucS("abc"), "find", ucS("a"), ucI(0), ucI(1), ucI(2)),
		u.m(ucS("abc"), "find", ucKw("sub", ucS("a"))),
		u.m(ucS("abc"), "index", ucS("d")),
		u.m(ucS("abc"), "rindex", ucS("d")),
		u.m(ucS("abc"), "count", ucI(1)),
		u.m(ucS("abc"), "startswith", ucT(ucS("x"), ucS("ab"))),
		u.m(ucS("abc"), "startswith", ucT()),
		u.m(ucS("abc"), "endswith", ucT(ucS("x"), ucS("bc"))),
		u.m(ucS("abc"), "startswith", ucI(1)),
		u.m(ucS("abc"), "endswith", ucI(1)),
		u.m(ucS("abc"), "startswith", ucT(ucS("x"), ucI(1))),
		u.m(ucS("abc"), "endswith", ucT(ucI(1))),
		u.m(ucS("abc"), "startswith", ucS(""), ucI(3)),
		u.m(ucS("abc"), "startswith", ucS(""), ucI(4)),
		u.m(ucS("abc"), "endswith", ucS(""), ucI(4)),
		u.m(ucS("abc"), "startswith", ucS("b"), ucI(1), ucNone),
		u.m(ucS("abc"), "startswith", ucS("b"), ucS("x")),
		u.m(u.sub("abc"), "find", u.sub("c")),
		u.m(ucS("abc"), "find", u.sub("c")),
	)
	u.diff(cases)
}

func TestUnicodeSplit(t *testing.T) {
	u := newUCTest(t)
	var cases []ucCase
	for _, s := range []ucArg{
		ucS(""), ucS("  a  b  "), ucS("a b c"), ucS("a,b,,c,"), ucS(",a,b"), ucS("　a　b　"),
		ucS("a\x1cb\x1dc\x1ed\x1fe"), ucS("a\u0085b\u00a0c"), ucS("日 本\t語"), ucS("a😀b😀c"), ucS("a\nb\r\nc\rd\x0be\x0cf"),
		ucS(" "), ucS("abc"),
	} {
		for _, sep := range []ucArg{ucNone, ucS(","), ucS(" "), ucS("😀"), ucS("b"), ucS("ab")} {
			cases = append(cases, u.m(s, "split", sep), u.m(s, "rsplit", sep),
				u.m(s, "split", sep, ucI(1)), u.m(s, "rsplit", sep, ucI(1)), u.m(s, "split", sep, ucI(0)))
		}
		cases = append(cases, u.m(s, "split"), u.m(s, "rsplit"), u.m(s, "splitlines"),
			u.m(s, "splitlines", ucTrue), u.m(s, "partition", ucS(",")), u.m(s, "rpartition", ucS(",")),
			u.m(s, "partition", ucS("b")), u.m(s, "rpartition", ucS("b")))
	}
	lines := ucS("a\nb\r\nc\rd\x0be\x0cf\x1cg\x1dh\x1ei\u0085j k l\n\n\r\r\n")
	cases = append(cases,
		u.m(lines, "splitlines"), u.m(lines, "splitlines", ucTrue), u.m(lines, "splitlines", ucKw("keepends", ucTrue)),
		u.m(lines, "splitlines", ucKw("keepends", ucI(1))), u.m(lines, "splitlines", ucKw("keepends", ucS(""))),
		u.m(ucS("a\n"), "splitlines"), u.m(ucS("\n"), "splitlines", ucTrue), u.m(ucS("a"), "splitlines"),
		u.m(u.sub("a\nb"), "splitlines"), u.m(u.sub("ab"), "splitlines"), u.m(u.sub("ab"), "split"),
		u.m(u.sub("ab"), "split", ucS("x")), u.m(u.sub("ab"), "partition", ucS("x")), u.m(u.sub("ab"), "rpartition", ucS("x")),
		u.m(ucS("a b c"), "split", ucKw("sep", ucS(" ")), ucKw("maxsplit", ucI(1))),
		u.m(ucS("a b c"), "rsplit", ucKw("maxsplit", ucI(1))),
		u.m(ucS("a b c"), "split", ucNone, ucI(-1)),
		u.m(ucS("a b c"), "split", ucS("")),
		u.m(ucS("a b c"), "rsplit", ucS("")),
		u.m(ucS("a b c"), "split", ucI(1)),
		u.m(ucS("a b c"), "split", ucS(" "), ucS("x")),
		u.m(ucS("a b c"), "split", ucS(" "), ucI(1), ucI(2)),
		u.m(ucS("a b c"), "partition", ucS("")),
		u.m(ucS("a b c"), "rpartition", ucS("")),
		u.m(ucS("a b c"), "partition", ucI(1)),
		u.m(ucS("a b c"), "rpartition", ucNone),
		u.m(ucS("a b c"), "partition", ucS("日")),
		u.m(ucS("日 b c"), "partition", ucS("b")),
		u.m(ucS("aXbXc"), "split", ucS("X"), ucX("2**100", PyNumber_Lshift(u.ts, MakeInt(1), MakeInt(100)))),
	)
	u.diff(cases)
}

func TestUnicodeTransform(t *testing.T) {
	u := newUCTest(t)
	var cases []ucCase
	for _, s := range []ucArg{ucS(""), ucS("abc"), ucS("aaa"), ucS("日本日本"), ucS("a😀a"), ucS("é\u00ffé"), u.sub("abc")} {
		for _, rep := range [][2]ucArg{
			{ucS("a"), ucS("x")}, {ucS("a"), ucS("")}, {ucS(""), ucS("-")}, {ucS("aa"), ucS("b")}, {ucS("a"), ucS("日")},
			{ucS("日"), ucS("a")}, {ucS("😀"), ucS("é")}, {ucS("本日"), ucS("😀😀")}, {ucS("abc"), ucS("abc")}, {ucS("z"), ucS("y")},
		} {
			cases = append(cases, u.m(s, "replace", rep[0], rep[1]), u.m(s, "replace", rep[0], rep[1], ucI(1)),
				u.m(s, "replace", rep[0], rep[1], ucKw("count", ucI(0))))
		}
		for _, w := range []int64{-1, 0, 3, 6, 7} {
			cases = append(cases, u.m(s, "center", ucI(w)), u.m(s, "ljust", ucI(w)), u.m(s, "rjust", ucI(w)),
				u.m(s, "zfill", ucI(w)), u.m(s, "center", ucI(w), ucS("*")), u.m(s, "ljust", ucI(w), ucS("é")),
				u.m(s, "rjust", ucI(w), ucS("日")), u.m(s, "center", ucI(w), ucS("😀")))
		}
		for _, chars := range []ucArg{ucNone, ucS("a"), ucS("ac"), ucS("日"), ucS("é😀"), ucS("")} {
			cases = append(cases, u.m(s, "strip", chars), u.m(s, "lstrip", chars), u.m(s, "rstrip", chars))
		}
		cases = append(cases, u.m(s, "strip"), u.m(s, "removeprefix", ucS("a")), u.m(s, "removesuffix", ucS("a")),
			u.m(s, "removeprefix", ucS("")), u.m(s, "removesuffix", ucS("")), u.m(s, "removeprefix", ucS("日本")),
			u.m(s, "removesuffix", ucS("日本")), u.m(s, "expandtabs"))
	}
	for _, s := range []ucArg{ucS(" \t\n\x1c\u00a0　abc　\u0085 "), ucS("  "), ucS("xyx"), ucS(" a ")} {
		cases = append(cases, u.m(s, "strip"), u.m(s, "lstrip"), u.m(s, "rstrip"), u.m(s, "strip", ucS("x")))
	}
	cases = append(cases,
		u.m(ucS("abc"), "replace", ucS("b"), ucS("x"), ucI(-1)),
		u.m(ucS("abc"), "replace", ucS("b"), ucS("x"), ucKw("count", ucI(-5))),
		u.m(ucS("abc"), "replace", ucS(""), ucS("-"), ucI(2)),
		u.m(ucS("abc"), "replace", ucS(""), ucS("日"), ucI(2)),
		u.m(ucS("abc"), "replace", ucS("b")),
		u.m(ucS("abc"), "replace", ucI(1), ucS("x")),
		u.m(ucS("abc"), "replace", ucS("b"), ucI(1)),
		u.m(ucS("abc"), "replace", ucS("b"), ucS("x"), ucS("1")),
		u.m(ucS("abc"), "center", ucI(5), ucS("ab")),
		u.m(ucS("abc"), "center", ucI(5), ucS("")),
		u.m(ucS("abc"), "center", ucI(5), ucI(1)),
		u.m(ucS("abc"), "center", ucS("5")),
		u.m(ucS("abc"), "center", ucF(5.0)),
		u.m(ucS("abc"), "ljust"),
		u.m(ucS("abc"), "zfill", ucS("5")),
		u.m(ucS("ab"), "center", ucI(5)),
		u.m(ucS("abc"), "center", ucI(6)),
		u.m(ucS("42"), "zfill", ucI(5)),
		u.m(ucS("-42"), "zfill", ucI(5)),
		u.m(ucS("+42"), "zfill", ucI(5)),
		u.m(ucS("-"), "zfill", ucI(3)),
		u.m(ucS("日"), "zfill", ucI(3)),
		u.m(ucS("abc"), "strip", ucI(1)),
		u.m(ucS("abc"), "lstrip", ucS("a"), ucS("b")),
		u.m(ucS("a\tb\tc"), "expandtabs"),
		u.m(ucS("a\tb\tc"), "expandtabs", ucI(4)),
		u.m(ucS("a\tb\tc"), "expandtabs", ucKw("tabsize", ucI(2))),
		u.m(ucS("a\tb\tc"), "expandtabs", ucI(0)),
		u.m(ucS("a\tb\tc"), "expandtabs", ucI(-1)),
		u.m(ucS("ab\t\ncd\te\r\tf"), "expandtabs", ucI(3)),
		u.m(ucS("日\t😀\tb"), "expandtabs", ucI(4)),
		u.m(ucS("abc"), "expandtabs", ucS("4")),
		u.m(ucS(""), "join", ucL()),
		u.m(ucS(","), "join", ucL(ucS("a"), ucS("b"), ucS("c"))),
		u.m(ucS(","), "join", ucL(ucS("a"))),
		u.m(ucS(","), "join", ucL(u.sub("a"))),
		u.m(ucS(","), "join", ucT(ucS("a"), ucS("é"))),
		u.m(ucS(","), "join", ucS("abc")),
		u.m(ucS("日"), "join", ucL(ucS("a"), ucS("b"))),
		u.m(ucS(" "), "join", ucL(ucS("😀"), ucS("a"), ucS(""))),
		u.m(ucS(""), "join", ucL(ucS("a"), ucS("日"), ucS("😀"))),
		u.m(ucS(","), "join", ucL(ucS("a"), ucI(1))),
		u.m(ucS(","), "join", ucL(ucB("a"))),
		u.m(ucS(","), "join", ucI(5)),
		u.m(ucS(","), "join", ucL(ucS("a"), ucS("b")), ucS("c")),
		u.m(u.sub("-"), "join", ucL(ucS("a"), ucS("b"))),
		u.m(ucS("abc"), "removeprefix", ucI(1)),
		u.m(ucS("abc"), "removesuffix", ucNone),
		u.m(ucS("abc"), "removeprefix", ucS("abc")),
		u.m(ucS("abc"), "removesuffix", ucS("bc")),
		// maketrans and translate.
		u.m(ucStr, "maketrans", u.d(ucS("a"), ucS("b"), ucI(98), ucNone, ucS("日"), ucI(0x1F600))),
		u.m(ucStr, "maketrans", ucS("ab"), ucS("cd")),
		u.m(ucStr, "maketrans", ucS("ab"), ucS("cd"), ucS("ef")),
		u.m(ucStr, "maketrans", ucS("日本"), ucS("😀é")),
		u.m(ucStr, "maketrans", ucS("ab"), ucS("c")),
		u.m(ucStr, "maketrans", ucS(""), ucS(""), ucS("")),
		u.m(ucStr, "maketrans", u.d(ucS("ab"), ucI(1))),
		u.m(ucStr, "maketrans", u.d(ucF(1.5), ucI(1))),
		u.m(ucStr, "maketrans", ucI(1)),
		u.m(ucStr, "maketrans", ucS("a")),
		u.m(ucStr, "maketrans", ucS("a"), ucI(1)),
		u.m(ucStr, "maketrans", ucI(1), ucS("a")),
		u.m(ucStr, "maketrans", ucS("a"), ucS("b"), ucI(1)),
		u.m(ucStr, "maketrans"),
		u.m(ucS("xyz"), "maketrans", ucS("x"), ucS("y")),
		u.m(ucS("abc"), "translate", u.d(ucI(97), ucS("x"))),
		u.m(ucS("abc"), "translate", u.d(ucI(97), ucNone)),
		u.m(ucS("abc"), "translate", u.d(ucI(97), ucI(120))),
		u.m(ucS("abc"), "translate", u.d(ucI(97), ucS("xyz"), ucI(99), ucS(""))),
		u.m(ucS("abc"), "translate", u.d(ucI(97), ucS("日"))),
		u.m(ucS("abc"), "translate", u.d(ucI(97), ucI(0x1F600))),
		u.m(ucS("日本"), "translate", u.d(ucI(26085), ucS("a"))),
		u.m(ucS("a😀"), "translate", u.d(ucI(0x1F600), ucNone)),
		u.m(ucS("abc"), "translate", u.d()),
		u.m(ucS("abc"), "translate", u.d(ucI(97), ucF(1.5))),
		u.m(ucS("abc"), "translate", u.d(ucI(97), ucI(0x110000))),
		u.m(ucS("abc"), "translate", u.d(ucI(97), ucI(-1))),
		u.m(ucS("abc"), "translate", ucL(ucS("x"))),
		u.m(ucS("abc"), "translate", ucS("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789abcdefghijklmnopqrstuvwxyz")),
		u.m(ucS("abc"), "translate", ucI(1)),
		u.m(u.sub("abc"), "translate", u.d()),
		u.m(ucS("aaaa\u00ff"), "translate", u.d(ucI(97), ucI(98), ucI(255), ucS("é"))),
	)
	u.diff(cases)
}

func TestUnicodeEncode(t *testing.T) {
	u := newUCTest(t)
	var cases []ucCase
	for _, s := range []ucArg{ucS(""), ucS("abc"), ucS("é\u00ff"), ucS("a日b"), ucS("😀"), ucR('a', 0xd800, 'b'), ucR(0xdcff, 0xdc80)} {
		cases = append(cases, u.m(s, "encode"))
		for _, enc := range []string{"utf-8", "UTF8", "utf_8", "latin-1", "Latin1", "iso-8859-1", "ascii", "US-ASCII"} {
			cases = append(cases, u.m(s, "encode", ucS(enc)))
		}
		// Not namereplace, which imports unicodedata for its names
		// (_PyUnicode_GetNameCAPI): this interpreter has no sys.modules.
		// unicode_namecapi_test.go encodes with it.
		for _, errors := range []string{"strict", "ignore", "replace", "xmlcharrefreplace", "backslashreplace",
			"surrogateescape", "surrogatepass"} {
			cases = append(cases, u.m(s, "encode", ucS("ascii"), ucS(errors)), u.m(s, "encode", ucS("latin-1"), ucS(errors)),
				u.m(s, "encode", ucS("utf-8"), ucS(errors)))
		}
	}
	cases = append(cases,
		u.m(ucS("abc"), "encode", ucKw("encoding", ucS("ascii"))),
		u.m(ucS("é"), "encode", ucKw("errors", ucS("replace"))),
		u.m(ucS("é"), "encode", ucKw("encoding", ucS("ascii")), ucKw("errors", ucS("replace"))),
		u.m(ucS("é"), "encode", ucI(1)),
		u.m(ucS("é"), "encode", ucS("ascii"), ucI(1)),
		u.m(ucS("é"), "encode", ucS("utf-8\x00")),
		u.m(ucS("é"), "encode", ucS("utf-8"), ucS("strict"), ucS("x")),
		u.m(ucS("é"), "encode", ucS("ascii"), ucS("no-such-handler")),
		u.m(u.sub("é"), "encode"),
		u.m(ucS(strings.Repeat("a", 200)+"日"+strings.Repeat("b", 50)), "encode", ucS("ascii"), ucS("xmlcharrefreplace")),
		u.m(ucR('a', 0xd800, 0xdfff, 'b', 0xdbff), "encode", ucS("utf-8"), ucS("surrogatepass")),
		u.m(ucR('a', 0xd800, 'b', 0xdc00), "encode", ucS("utf-8"), ucS("backslashreplace")),
		u.m(ucR('a', 0xdcff, 'b'), "encode", ucS("ascii"), ucS("surrogateescape")),
		u.m(ucR('a', 0xdcff, 'b'), "encode", ucS("latin-1"), ucS("surrogateescape")),
		u.m(ucR('a', 0xdc7f, 'b'), "encode", ucS("ascii"), ucS("surrogateescape")),
	)
	u.diff(cases)
}

func TestUnicodeMisc(t *testing.T) {
	u := newUCTest(t)
	var cases []ucCase
	for _, a := range []ucArg{ucS(""), ucS("abc"), ucS("é"), ucS("ÿ"), ucS("éa"), ucS("ā"), ucS("日本"), ucS("😀"), ucS("a😀"),
		u.sub(""), u.sub("abc"), u.sub("é"), u.sub("日本"), u.sub("😀")} {
		cases = append(cases, u.m(a, "__sizeof__"), u.m(a, "__getnewargs__"))
	}
	cases = append(cases,
		u.m(ucS("abc"), "__format__", ucS("")),
		u.m(ucS("abc"), "__format__", ucS(">5")),
		u.m(ucS("abc"), "__format__", ucS("*^7.2")),
		u.m(ucS("日本"), "__format__", ucS("😀<5")),
		u.m(ucS("abc"), "__format__", ucS("x")),
		u.m(ucS("abc"), "__format__", ucS("=5")),
		u.m(ucS("abc"), "__format__", ucI(1)),
		u.m(ucS("abc"), "__format__"),
		u.m(u.sub("abc"), "__format__", ucS("")),
		u.m(u.sub("abc"), "__format__", ucS("4")),
		u.m(ucS("{} {}"), "format", ucI(1), ucS("é")),
		u.m(ucS("{0!r:>6}|{x}"), "format", ucS("a"), ucKw("x", ucF(1.5))),
		u.m(ucS("{"), "format"),
		u.m(ucS("{x}"), "format_map", u.d(ucS("x"), ucI(2))),
		u.m(ucS("{x}"), "format_map", u.d()),
		u.m(ucS("{x}"), "format_map", ucI(1)),
		u.m(ucS("abc"), "__sizeof__", ucI(1)),
		u.m(ucS("abc"), "__getnewargs__", ucI(1)),
		u.typeName(u.f("str", u.str, u.sub("abc"))),
		u.typeName(u.m(u.sub("abc"), "__getnewargs__")),
		u.typeName(u.m(u.sub("abc"), "__format__", ucS(""))),
		u.typeName(u.m(u.sub("abc"), "lower")),
		u.typeName(u.m(u.sub("abc"), "replace", ucS("x"), ucS("y"))),
		u.typeName(u.m(u.sub("abc"), "strip")),
		u.typeName(u.m(u.sub("abc"), "ljust", ucI(1))),
		u.typeName(u.m(u.sub("abc"), "zfill", ucI(1))),
		u.typeName(u.m(u.sub("abc"), "expandtabs")),
		u.typeName(u.m(u.sub("abc"), "removeprefix", ucS(""))),
		u.typeName(u.m(u.sub("abc"), "translate", u.d())),
		u.typeName(u.op(u.sub("abc"), "*", ucI(1))),
		u.typeName(u.op(u.sub("abc"), "+", ucS(""))),
		u.typeName(u.op(ucS(""), "+", u.sub("abc"))),
		u.typeName(u.op(u.sub("abc"), "%", ucT())),
		u.typeName(u.m(ucS(""), "join", ucL(u.sub("abc")))),
	)
	u.diff(cases)
}

// ucDocParts returns the __doc__ and the __text_signature__ of the
// method descriptor of the method name with the docstring doc and the
// flags, as typeobject.c's _PyType_GetDocFromInternalDoc and
// _PyType_GetTextSignatureFromInternalDoc make them.
func ucDocParts(name, doc string, flags int) (Value, Value) {
	const marker = ")\n--\n\n" // SIGNATURE_END_MARKER
	end := -1
	if strings.HasPrefix(doc, name+"(") { // find_signature
		for i := len(name); i < len(doc); i++ { // skip_signature
			if strings.HasPrefix(doc[i:], marker) {
				end = i + len(marker)
				break
			}
			if doc[i] == '\n' && i+1 < len(doc) && doc[i+1] == '\n' {
				break
			}
		}
	}
	text, sig := doc, ""
	if end >= 0 {
		text, sig = doc[end:], doc[len(name):end-len(marker)+1]
	} else {
		switch flags { // signature_from_flags
		case METH_NOARGS:
			sig = "($self, /)"
		case METH_O:
			sig = "($self, object, /)"
		case METH_NOARGS | METH_STATIC:
			sig = "()"
		case METH_O | METH_STATIC:
			sig = "(object, /)"
		}
	}
	docV, sigV := Py_None, Py_None
	if text != "" {
		docV = PyUnicode_FromString(text)
	}
	if sig != "" {
		sigV = PyUnicode_FromString(sig)
	}
	return docV, sigV
}

func TestUnicodeDocs(t *testing.T) {
	u := newUCTest(t)
	var cases []ucCase
	parts := func(py string, def *PyMethodDef) ucCase {
		return ucCase{"(" + py + ".__doc__, " + py + ".__text_signature__)", func() Value {
			doc, sig := ucDocParts(def.MlName, def.MlDoc, def.MlFlags)
			return PyTuple_Pack(doc, sig)
		}}
	}
	for i := range unicode_methods {
		cases = append(cases, parts("str."+unicode_methods[i].MlName, &unicode_methods[i]))
	}
	cases = append(cases, ucCase{"str.__doc__", func() Value { return PyUnicode_FromString(PyUnicode_Type.TpDoc) }})
	for _, typ := range []*TypeObject{&PyUnicodeIter_Type, &_PyUnicodeASCIIIter_Type} {
		it := "type(iter('\\xe9'))"
		if typ == &_PyUnicodeASCIIIter_Type {
			it = "type(iter('a'))"
		}
		cases = append(cases, ucCase{it + ".__name__", func() Value { return PyUnicode_FromString(typ.TpName) }})
		for i := range typ.TpMethods {
			cases = append(cases, parts(it+"."+typ.TpMethods[i].MlName, &typ.TpMethods[i]))
		}
	}
	// The methods of str are those of the table, in no other order.
	cases = append(cases, ucCase{
		"sorted(k for k, v in vars(str).items() if type(v).__name__ in ('method_descriptor', 'staticmethod'))",
		func() Value {
			var names []Value
			for _, def := range unicode_methods {
				names = append(names, PyUnicode_FromString(def.MlName))
			}
			l := listFromSlice(names).value()
			if PyList_Sort(u.ts, l) < 0 {
				return NULL
			}
			return l
		}})
	u.diff(cases)
}

// TestUnicodeMemoryGuard checks that the operations that would make a str
// past the bound of allocTooLarge raise MemoryError, as CPython's failed
// allocation does, instead of ending the process, and that the
// OverflowErrors CPython raises before it allocates come first.
func TestUnicodeMemoryGuard(t *testing.T) {
	u := newUCTest(t)
	pow2 := func(e int64) ucArg {
		return ucX(fmt.Sprintf("2**%d", e), PyNumber_Lshift(u.ts, MakeInt(1), MakeInt(e)))
	}
	u.diff([]ucCase{
		u.op(ucS("a"), "*", ucX("(2**53+1)", MakeInt(1<<53+1))),
		u.op(ucS("\u00e9"), "*", pow2(53)),
		u.op(ucS("\u65e5"), "*", pow2(52)),
		u.op(ucS("\U0001f600"), "*", pow2(52)),
		u.op(pow2(53), "*", ucS("a")),
		u.op(ucS("ab"), "*", pow2(62)),
		u.op(ucS("a"), "*", pow2(63)),
		u.m(ucS("a"), "center", pow2(53)),
		u.m(ucS("a"), "ljust", pow2(53), ucS("\u65e5")),
		u.m(ucS("a"), "rjust", pow2(60)),
		u.m(ucS("-1"), "zfill", pow2(53)),
		u.m(ucS("\t"), "expandtabs", pow2(53)),
		u.op(ucS("%*s"), "%", ucT(pow2(53), ucS("a"))),
		u.m(ucS("{:>9007199254740992}"), "format", ucS("a")),
		u.m(ucS("a"), "__format__", ucS(">9007199254740992")),
	})
}

// The static types of the tests are readied with the others, before any
// interpreter runs (static_shared.go).
func init() {
	registerStaticType(&ucSubType)
}

// TestMustBeStrNamesType checks that a str method names the wrong type of its
// argument by the fully qualified name where C has %T, and by the plain name
// elsewhere.
func TestMustBeStrNamesType(t *testing.T) {
	checkSameAsCPython(t, `
def show(f, *a, **k):
    try:
        print('ok', repr(f(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)

Z = type('Z', (), {})
Z.__module__ = 'm.n'
Z.__qualname__ = 'A.Z'
for n in ('partition', 'rpartition', 'split', 'rsplit', 'count', 'find', 'index',
          'rfind', 'rindex', 'strip', 'lstrip', 'rstrip', 'removeprefix', 'removesuffix',
          'join', '__contains__', '__add__', 'replace', 'translate', 'startswith', 'endswith'):
    print(n)
    for v in (Z(), Z, 1, None, b'b'):
        show(getattr('abc', n), v)
`)
}
