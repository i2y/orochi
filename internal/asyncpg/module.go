// Package asyncpg is asyncpg 0.32.0, the PostgreSQL driver for asyncio, for
// the interpreters of internal/vm: its Python files as they are (but for
// connect_utils.py, whose head says what is changed), and its
// compiled modules asyncpg.pgproto.pgproto, asyncpg.protocol.record and
// asyncpg.protocol.protocol in Go. A program has it when it imports the
// package github.com/i2y/orochi/asyncpg, as the orochi command does.
//
// The Go files are a translation of the Cython sources of asyncpg and of its
// pgproto (Apache License 2.0); the head of each file names the files that it
// translates, and the names follow theirs in Go's spelling. record.go is
// written from the behavior of the compiled module.
//
// orochi: how this differs from the Cython modules as a whole:
//   - What comes from the server is not trusted: a length or a count is
//     checked before it is used, and never decides alone how much memory is
//     allocated (see frBuffer.capacity).
//   - The coroutines of BaseProtocol are in Python, in
//     asyncpg/protocol/protocol.py, around the module
//     asyncpg.protocol._protocol, which has everything else. What runs once
//     for each connection, such as SCRAM, is in Python too.
//   - Interpreters run in parallel, so nothing that belongs to one of them is
//     in a package variable: it is in moduleState.
package asyncpg

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// Value is a reference to a Python object, and TS the thread state that every
// function that can run Python code takes first.
type (
	Value = vm.Value
	TS    = vm.ThreadState
)

const (
	pgprotoName  = "asyncpg.pgproto.pgproto"
	recordName   = "asyncpg.protocol.record"
	protocolName = "asyncpg.protocol._protocol"
	// publicName is __module__ of the classes of protocolName.
	publicName = "asyncpg.protocol.protocol"
)

func init() {
	for _, def := range []*vm.PyModuleDef{&pgprotoDef, &recordDef, &protocolDef} {
		def.MSlots = []vm.PyModuleDef_Slot{
			{Slot: vm.Py_mod_multiple_interpreters, Value: vm.Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
			{Slot: vm.Py_mod_gil, Value: vm.Py_MOD_GIL_NOT_USED},
		}
		// The modules import Python modules that import them.
		def.MExecLate = true
		vm.AppendEmbeddedExtension(def.MName, func(ts *TS) Value { return vm.PyModule_FromDef(ts, def) })
	}
}

var (
	pgprotoDef  = vm.PyModuleDef{MName: pgprotoName, MExec: pgprotoExec}
	recordDef   = vm.PyModuleDef{MName: recordName, MExec: recordExec}
	protocolDef = vm.PyModuleDef{MName: protocolName, MExec: protocolExec}
)

// moduleState is the state of the three modules in one interpreter.
type moduleState struct {
	interned []Value

	pgprotoState
	recordState
	protocolState
}

var stateSlot = vm.NewInterpSlot[moduleState]()

// stateOf returns the state of the interpreter of ts. The modules make it.
func stateOf(ts *TS) *moduleState { return stateSlot.Get(ts) }

func ensureState(ts *TS) *moduleState {
	st := stateOf(ts)
	if st == nil {
		st = &moduleState{interned: make([]Value, len(internedTexts))}
		for i, text := range internedTexts {
			st.interned[i] = vm.ValueOf(vm.PyUnicode_InternFromString(ts, text))
		}
		stateSlot.Set(ts, st)
	}
	return st
}

/* ----- interned strings */

// internedString is the index of an interned str in the state of each
// interpreter.
type internedString int

var internedTexts []string

// newInterned makes an interned string. Only package variables call it.
func newInterned(text string) internedString {
	internedTexts = append(internedTexts, text)
	return internedString(len(internedTexts) - 1)
}

// value returns the str of s in the interpreter of ts.
func (s internedString) value(ts *TS) Value { return stateOf(ts).interned[s] }

/* ----- classes */

// classSpec says how to make a class (cdef class).
type classSpec struct {
	module, name string
	base         *vm.TypeObject // nil: object
	subclass     bool           // Python classes may derive from it
	immutable    bool
	hidden       bool // Python code cannot make instances
	basicsize    int
	layout       *vm.Layout
	slots        func(t *vm.TypeObject)
}

// makeClass makes the class of spec for the interpreter of ts, or returns nil
// with an exception set.
func makeClass(ts *TS, spec *classSpec) *vm.TypeObject {
	flags := uint64(vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_HAVE_GC)
	if spec.subclass {
		flags |= vm.Py_TPFLAGS_BASETYPE
	}
	if spec.immutable {
		flags |= vm.Py_TPFLAGS_IMMUTABLETYPE
	}
	if spec.hidden {
		flags |= vm.Py_TPFLAGS_DISALLOW_INSTANTIATION
	}
	return vm.PyType_FromTypeSpec(ts, vm.NULL, &vm.TypeSpec{
		Name:      spec.module + "." + spec.name,
		Basicsize: spec.basicsize,
		Flags:     flags,
		Layout:    spec.layout,
		Slots:     spec.slots,
	}, spec.base)
}

func noargs(name string, f func(ts *TS, self Value) Value) vm.PyMethodDef {
	return vm.PyMethodDef{MlName: name, MlFlags: vm.METH_NOARGS, MlMeth: vm.MethNoargs(f)}
}

func oneArg(name string, f func(ts *TS, self, arg Value) Value) vm.PyMethodDef {
	return vm.PyMethodDef{MlName: name, MlFlags: vm.METH_O, MlMeth: vm.MethO(f)}
}

// withArgs is a method with the parameters params, of which the first required
// must be given; f gets one value for each, NULL where there is none.
func withArgs(name string, params []string, required int, f func(ts *TS, self Value, a []Value) Value) vm.PyMethodDef {
	return vm.PyMethodDef{MlName: name, MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
		MlMeth: vm.MethFastcallKw(func(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
			var room [10]Value
			a := room[:len(params)]
			if !parseArgs(ts, name, params, required, args, kwnames, a) {
				return vm.NULL
			}
			return f(ts, self, a)
		})}
}

// parseArgs puts the arguments of a METH_FASTCALL|METH_KEYWORDS call into out.
// The errors are Cython's.
func parseArgs(ts *TS, function string, params []string, required int, args []Value, kwnames *vm.TupleObject, out []Value) bool {
	var names []Value
	if kwnames != nil {
		names = kwnames.ObItem
	}
	nargs := len(args) - len(names)
	if nargs > len(params) {
		argCount(ts, function, params, required, nargs)
		return false
	}
	copy(out, args[:nargs])
	for i, name := range names {
		found := false
		for j, param := range params {
			if vm.PyUnicode_EqualToUTF8(name, param) {
				if !out[j].IsNULL() {
					vm.PyErr_Format(ts, vm.PyExc_TypeError, "%s() got multiple values for keyword argument '%U'", function, name)
					return false
				}
				out[j], found = args[nargs+i], true
				break
			}
		}
		if !found {
			vm.PyErr_Format(ts, vm.PyExc_TypeError, "%s() got an unexpected keyword argument '%U'", function, name)
			return false
		}
	}
	for i := range required {
		if out[i].IsNULL() {
			argCount(ts, function, params, required, nargs)
			return false
		}
	}
	return true
}

func argCount(ts *TS, function string, params []string, required, given int) {
	how, n := "exactly", required
	if required != len(params) {
		if given < required {
			how = "at least"
		} else {
			how, n = "at most", len(params)
		}
	}
	plural := "s"
	if n == 1 {
		plural = ""
	}
	vm.PyErr_Format(ts, vm.PyExc_TypeError, "%s() takes %s %d positional argument%s (%d given)", function, how, n, plural, given)
}

// tupleArgs is parseArgs for a tp_new or tp_init.
func tupleArgs(ts *TS, function string, params []string, required int, args *vm.TupleObject, kwds *vm.DictObject, out []Value) bool {
	if kwds == nil || vm.PyDict_GET_SIZE(kwds) == 0 {
		return parseArgs(ts, function, params, required, args.ObItem, nil, out)
	}
	all := append([]Value(nil), args.ObItem...)
	var names []Value
	for _, item := range vm.PyDict_AppendItems(vm.ValueOf(kwds), nil) {
		all = append(all, item.Value)
		names = append(names, item.Key)
	}
	return parseArgs(ts, function, params, required, all, vm.ObjectOf[vm.TupleObject](vm.PyTuple_FromSlice(names)), out)
}

func getter[T any](name string, get func(ts *TS, o *T) Value) vm.PyGetSetDef {
	return vm.PyGetSetDef{Name: name, Get: func(ts *TS, self Value, _ any) Value { return get(ts, vm.ObjectOf[T](self)) }}
}

/* ----- exceptions */

func typeError(ts *TS, format string, args ...any) {
	vm.PyErr_Format(ts, vm.PyExc_TypeError, format, args...)
}

func valueError(ts *TS, format string, args ...any) {
	vm.PyErr_Format(ts, vm.PyExc_ValueError, format, args...)
}

// typeName is type(v).__name__.
func typeName(v Value) string {
	name := vm.Py_TYPE(v).TpName
	return name[strings.LastIndexByte(name, '.')+1:]
}

// catch takes the exception of ts when it is an instance of typ: what the
// clause "except typ as exc" does. Another one stays.
func catch(ts *TS, typ *vm.TypeObject) (Value, bool) {
	if vm.PyErr_Occurred(ts) == nil || !vm.PyErr_ExceptionMatches(ts, typ) {
		return vm.NULL, false
	}
	return vm.PyErr_GetRaisedException(ts), true
}

// raiseWithin raises the exception of ts, which was raised in the except clause
// that has caught handled, as "raise ... from cause" does; cause is Py_None for
// "from None" and NULL without a from.
func raiseWithin(ts *TS, handled, cause Value) {
	exc := vm.PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return
	}
	if exc.O != handled.O {
		vm.PyException_SetContext(exc, handled)
	}
	switch {
	case cause.IsNULL():
	case vm.Is(cause, vm.Py_None):
		vm.PyException_SetCause(exc, vm.NULL) // sets __suppress_context__
	default:
		vm.PyException_SetCause(exc, cause)
	}
	vm.PyErr_SetRaisedException(ts, exc)
}

// firstArg is exc.args[0]; NULL with an exception set when there is none.
func firstArg(ts *TS, exc Value) Value {
	args := vm.PyException_GetArgs(exc)
	return vm.PyTuple_GetItem(ts, args, 0)
}

// call calls a method of o with args.
func call(ts *TS, o Value, name internedString, args ...Value) Value {
	return vm.PyObject_CallMethodObjArgs(ts, o, name.value(ts), args...)
}

// callOK is call for a method whose result does not matter.
func callOK(ts *TS, o Value, name internedString, args ...Value) bool {
	return !call(ts, o, name, args...).IsNULL()
}

func attr(ts *TS, o Value, name internedString) Value {
	return vm.PyObject_GetAttr(ts, o, name.value(ts))
}

// callKw calls f with args and the keyword arguments kw.
func callKw(ts *TS, f Value, args []Value, kw ...keyword) Value {
	names := make([]Value, len(kw))
	all := make([]Value, len(args), len(args)+len(kw))
	copy(all, args)
	for i, k := range kw {
		names[i] = k.name.value(ts)
		all = append(all, k.value)
	}
	return vm.PyObject_Vectorcall(ts, f, all, vm.ObjectOf[vm.TupleObject](vm.PyTuple_FromSlice(names)))
}

type keyword struct {
	name  internedString
	value Value
}

func str(s string) Value { return vm.PyUnicode_FromString(s) }

// textOf returns the text of a str for an error message.
func textOf(v Value) string {
	if v.IsNULL() || !vm.PyUnicode_Check(v) {
		return "None"
	}
	return vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](v))
}

// setAttrs sets names of the module m.
func setAttrs(ts *TS, m Value, names map[string]Value) bool {
	d := vm.PyModule_GetDict(ts, m)
	for name, v := range names {
		if v.IsNULL() || vm.PyDict_SetItemString(ts, d, name, v) < 0 {
			return false
		}
	}
	return true
}
