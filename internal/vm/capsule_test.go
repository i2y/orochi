// Tests of capsule.go: the PyCapsule C API, with the results of the C
// functions, and the capsule type as Python code sees it, against a
// capsule of CPython (datetime.datetime_CAPI).

package vm

import (
	"regexp"
	"testing"
)

// capsuleAddress matches the addresses in the reprs of capsules.
var capsuleAddress = regexp.MustCompile(`0x[0-9a-f]+`)

// capsuleTypeProgram looks at the capsule c and its type, and collects
// what it finds in the list out.
const capsuleTypeProgram = `
out = []
def show(f, *a, **k):
    try:
        r = f(*a, **k)
    except BaseException as e:
        out.append('! %s %s' % (type(e).__name__, e))
    else:
        out.append('%s %r' % (type(r).__name__, r))
T = type(c)
out.append(repr(c))
out.append(str(c))
for name in ('__name__', '__qualname__', '__module__', '__doc__', '__basicsize__', '__itemsize__',
             '__dictoffset__', '__weakrefoffset__', '__base__', '__mro__', '__text_signature__'):
    show(getattr, T, name)
out.append(hex(T.__flags__))
show(T)
show(T, 1)
show(T.__new__, T)
show(object.__new__, T)
show(setattr, c, 'x', 1)
show(setattr, T, 'x', 1)
show(getattr, c, 'x')
show(delattr, c, 'x')
show(type, 'S', (T,), {})
show(lambda: c < c)
show(lambda: c == c)
show(lambda: c != 1)
show(lambda: hash(c) == object.__hash__(c))
show(lambda: isinstance(c, T) and issubclass(T, object))
show(lambda: bool(c))
show(len, c)
show(iter, c)
show(lambda: c.__class__ is T)
show(lambda: sorted(set(dir(T)) - set(dir(object))))
show(lambda: sorted(T.__dict__))
show(format, c, 'x')
`

// TestCapsuleType checks the capsule type from Python: its repr, its
// attributes and flags, that it makes no instances and cannot be
// subclassed or given attributes. Left out: gc.is_tracked, false in
// CPython until _PyCapsule_SetTraverse; orochi's _PyObject_GC_IS_TRACKED
// (gcmodule.go) is true for every object but tuples. And pickling
// (__reduce__ and __reduce_ex__ raise "cannot pickle 'PyCapsule' object"
// in copyreg, which the import system cannot import yet).
func TestCapsuleType(t *testing.T) {
	want := runCPython(t, "import datetime\nc = datetime.datetime_CAPI\n"+capsuleTypeProgram+"print('\\n'.join(out))\n")

	ts := newInitializedThreadState(t)
	globals := PyDict_New()
	if PyDict_SetItemString(ts, globals, "__builtins__", PyEval_GetBuiltins(ts).value()) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	var target int
	c := mustOK(t, ts, PyCapsule_New(ts, &target, cstr("datetime.datetime_CAPI"), nil))
	if PyDict_SetItemString(ts, globals, "c", c) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	mustOK(t, ts, PyRun_StringFlags(ts, []byte(capsuleTypeProgram), Py_file_input, globals, globals, nil))
	var out Value
	if PyDict_GetItemStringRef(ts, globals, "out", &out) <= 0 {
		t.Fatal("no out")
	}
	got := asStr(mustOK(t, ts, PyUnicode_Join(ts, PyUnicode_FromString("\n"), out))).goString() + "\n"

	got = capsuleAddress.ReplaceAllString(got, "0xADDR")
	want = capsuleAddress.ReplaceAllString(want, "0xADDR")
	if got != want {
		t.Errorf("the capsule type differs:\n%s", lineDiff(got, want))
	}
}

// TestCapsuleAPI checks the functions of the C API: the pointer, name,
// context and destructor of a capsule and the errors of each function
// for invalid capsules and wrong names, PyCapsule_IsValid, the repr of a
// capsule without a name, and PyCapsule_Import through modules and
// attributes.
func TestCapsuleAPI(t *testing.T) {
	ts := newInitializedThreadState(t)
	exception := func() string {
		t.Helper()
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			t.Fatal("no exception raised")
		}
		return Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString()
	}
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}

	var target, other int
	p, q := &target, &other
	name := cstr("test.capsule")
	if v := PyCapsule_New(ts, nil, name, nil); !v.IsNULL() {
		t.Error("PyCapsule_New with a NULL pointer succeeded")
	} else {
		check("PyCapsule_New(NULL)", exception(), "ValueError: PyCapsule_New called with null pointer")
	}
	c := mustOK(t, ts, PyCapsule_New(ts, p, name, nil))
	if !PyCapsule_CheckExact(c) || PyCapsule_IsValid(c, name) != 1 || PyCapsule_IsValid(c, cstr("test.capsul")) != 0 ||
		PyCapsule_IsValid(c, cstring{}) != 0 || PyCapsule_IsValid(MakeInt(1), name) != 0 || PyCapsule_IsValid(NULL, name) != 0 {
		t.Error("PyCapsule_IsValid")
	}
	if got := PyCapsule_GetPointer(ts, c, cstr("test.capsule")); got != any(p) {
		t.Errorf("PyCapsule_GetPointer = %v, want %v", got, p)
	}
	if got := PyCapsule_GetPointer(ts, c, cstr("other")); got != nil {
		t.Errorf("PyCapsule_GetPointer with a wrong name = %v", got)
	} else {
		check("PyCapsule_GetPointer with a wrong name", exception(), "ValueError: PyCapsule_GetPointer called with incorrect name")
	}
	if got := PyCapsule_GetPointer(ts, c, cstring{}); got != nil {
		t.Errorf("PyCapsule_GetPointer with a NULL name = %v", got)
	} else {
		check("PyCapsule_GetPointer with a NULL name", exception(), "ValueError: PyCapsule_GetPointer called with incorrect name")
	}
	if got := PyCapsule_GetName(ts, c); got != name {
		t.Errorf("PyCapsule_GetName = %v", got)
	}
	if got := PyCapsule_GetContext(ts, c); got != nil {
		t.Errorf("PyCapsule_GetContext of a new capsule = %v", got)
	}
	if PyCapsule_GetDestructor(ts, c) != nil {
		t.Error("PyCapsule_GetDestructor of a new capsule is not NULL")
	}
	if PyErr_Occurred(ts) != nil {
		t.Fatalf("an accessor raised %s", exception())
	}
	if PyCapsule_SetContext(ts, c, "context") != 0 || PyCapsule_GetContext(ts, c) != any("context") {
		t.Error("PyCapsule_SetContext")
	}
	if PyCapsule_SetDestructor(ts, c, func(ts *ThreadState, op Value) {}) != 0 || PyCapsule_GetDestructor(ts, c) == nil {
		t.Error("PyCapsule_SetDestructor")
	}
	if PyCapsule_SetPointer(ts, c, nil) != -1 {
		t.Error("PyCapsule_SetPointer(NULL) succeeded")
	} else {
		check("PyCapsule_SetPointer(NULL)", exception(), "ValueError: PyCapsule_SetPointer called with null pointer")
	}
	if PyCapsule_SetPointer(ts, c, q) != 0 || PyCapsule_GetPointer(ts, c, name) != any(q) {
		t.Error("PyCapsule_SetPointer")
	}
	if PyCapsule_SetName(ts, c, cstr("new.name")) != 0 || PyCapsule_GetName(ts, c) != cstr("new.name") ||
		PyCapsule_IsValid(c, cstr("new.name")) != 1 || PyCapsule_IsValid(c, name) != 0 {
		t.Error("PyCapsule_SetName")
	}
	if PyCapsule_SetName(ts, c, cstring{}) != 0 || PyCapsule_IsValid(c, cstring{}) != 1 || PyCapsule_GetPointer(ts, c, cstring{}) != any(q) {
		t.Error("PyCapsule_SetName(NULL)")
	}
	check("repr of a capsule without a name", capsuleAddress.ReplaceAllString(reprOf(t, ts, c), "0xADDR"), "<capsule object NULL at 0xADDR>")
	if PyCapsule_SetName(ts, c, cstr("")) != 0 || PyCapsule_IsValid(c, cstr("")) != 1 || PyCapsule_IsValid(c, cstring{}) != 0 {
		t.Error("PyCapsule_SetName(\"\")")
	}
	check("repr of a capsule named \"\"", capsuleAddress.ReplaceAllString(reprOf(t, ts, c), "0xADDR"), `<capsule object "" at 0xADDR>`)
	if _PyCapsule_SetTraverse(ts, c, nil, nil) != -1 {
		t.Error("_PyCapsule_SetTraverse(NULL, NULL) succeeded")
	} else {
		check("_PyCapsule_SetTraverse(NULL, NULL)", exception(), "ValueError: _PyCapsule_SetTraverse() called with NULL callback")
	}

	// The errors of an object that is not a capsule, and of a capsule
	// whose pointer is NULL (which only C code that writes the structure
	// can make).
	empty := valueOf(&PyCapsule{Object: Object{ObType: &PyCapsule_Type}, name: name})
	for _, op := range []Value{MakeInt(1), PyUnicode_FromString("capsule"), empty} {
		for _, f := range []struct {
			name string
			call func() bool // reports whether the call failed
		}{
			{"PyCapsule_GetPointer", func() bool { return PyCapsule_GetPointer(ts, op, name) == nil }},
			{"PyCapsule_GetName", func() bool { return PyCapsule_GetName(ts, op).isNULL() }},
			{"PyCapsule_GetDestructor", func() bool { return PyCapsule_GetDestructor(ts, op) == nil }},
			{"PyCapsule_GetContext", func() bool { return PyCapsule_GetContext(ts, op) == nil }},
			{"PyCapsule_SetPointer", func() bool { return PyCapsule_SetPointer(ts, op, p) < 0 }},
			{"PyCapsule_SetName", func() bool { return PyCapsule_SetName(ts, op, name) < 0 }},
			{"PyCapsule_SetDestructor", func() bool { return PyCapsule_SetDestructor(ts, op, nil) < 0 }},
			{"PyCapsule_SetContext", func() bool { return PyCapsule_SetContext(ts, op, p) < 0 }},
			{"_PyCapsule_SetTraverse", func() bool { return _PyCapsule_SetTraverse(ts, op, nil, nil) < 0 }},
		} {
			if !f.call() {
				t.Errorf("%s(%s) succeeded", f.name, Py_TYPE(op).TpName)
				continue
			}
			check(f.name+"("+Py_TYPE(op).TpName+")", exception(), "ValueError: "+f.name+" called with invalid PyCapsule object")
		}
	}

	// PyCapsule_Import imports the module of the first part of the name
	// and gets the attributes that the other parts name.
	modules := PyImport_GetModuleDict(ts).value()
	mod := mustOK(t, ts, PyModule_New(ts, "capsuletest"))
	sub := mustOK(t, ts, PyModule_New(ts, "capsuletest.sub"))
	for _, a := range []struct {
		obj  Value
		name string
		v    Value
	}{
		{mod, "capi", mustOK(t, ts, PyCapsule_New(ts, p, cstr("capsuletest.capi"), nil))},
		{mod, "misnamed", mustOK(t, ts, PyCapsule_New(ts, p, cstr("capsuletest.capi"), nil))},
		{mod, "sub", sub},
		{sub, "capi", mustOK(t, ts, PyCapsule_New(ts, q, cstr("capsuletest.sub.capi"), nil))},
	} {
		if PyObject_SetAttrString(ts, a.obj, a.name, a.v) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
	}
	if PyDict_SetItemString(ts, modules, "capsuletest", mod) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if got := PyCapsule_Import(ts, "capsuletest.capi", 0); got != any(p) {
		t.Errorf("PyCapsule_Import(capsuletest.capi) = %v: %s", got, formatExceptionForPanic(ts))
	}
	if got := PyCapsule_Import(ts, "capsuletest.sub.capi", 1); got != any(q) {
		t.Errorf("PyCapsule_Import(capsuletest.sub.capi) = %v: %s", got, formatExceptionForPanic(ts))
	}
	for _, c := range []struct{ name, want string }{
		{"capsuletest.misnamed", `AttributeError: PyCapsule_Import "capsuletest.misnamed" is not valid`},
		{"capsuletest.sub", `AttributeError: PyCapsule_Import "capsuletest.sub" is not valid`},
		{"capsuletest", `AttributeError: PyCapsule_Import "capsuletest" is not valid`},
		{"capsuletest.missing", "AttributeError: module 'capsuletest' has no attribute 'missing'"},
		{"capsuletest.sub.capi.x", "AttributeError: 'PyCapsule' object has no attribute 'x'"},
		{"no_such_module_for_capsules.capi", `ImportError: PyCapsule_Import could not import module "no_such_module_for_capsules"`},
	} {
		if got := PyCapsule_Import(ts, c.name, 0); got != nil {
			t.Errorf("PyCapsule_Import(%s) = %v", c.name, got)
			continue
		}
		check("PyCapsule_Import("+c.name+")", exception(), c.want)
	}
}
