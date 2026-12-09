// Translates parts of Objects/codeobject.c and Include/cpython/code.h of
// CPython 3.14.6: code objects. orochi: a code object holds orochi's
// register bytecode (internal/bytecode), not CPython's, so co_code and
// co_linetable differ from CPython's; the line and position tables come
// from the instructions' positions.

package vm

import "github.com/i2y/orochi/internal/bytecode"

// Masks for co_flags.
const (
	CO_OPTIMIZED               = 0x0001
	CO_NEWLOCALS               = 0x0002
	CO_VARARGS                 = 0x0004
	CO_VARKEYWORDS             = 0x0008
	CO_NESTED                  = 0x0010
	CO_GENERATOR               = 0x0020
	CO_COROUTINE               = 0x0080
	CO_ITERABLE_COROUTINE      = 0x0100
	CO_ASYNC_GENERATOR         = 0x0200
	CO_FUTURE_DIVISION         = 0x20000
	CO_FUTURE_ABSOLUTE_IMPORT  = 0x40000
	CO_FUTURE_WITH_STATEMENT   = 0x80000
	CO_FUTURE_PRINT_FUNCTION   = 0x100000
	CO_FUTURE_UNICODE_LITERALS = 0x200000
	CO_FUTURE_BARRY_AS_BDFL    = 0x400000
	CO_FUTURE_GENERATOR_STOP   = 0x800000
	CO_FUTURE_ANNOTATIONS      = 0x1000000
	CO_NO_MONITORING_EVENTS    = 0x2000000
	CO_HAS_DOCSTRING           = 0x4000000
	CO_METHOD                  = 0x8000000
)

// The kinds of the variables of co_localsplusnames.
const (
	CO_FAST_ARG_POS = 0x02 // pos-only, pos-or-kw, varargs
	CO_FAST_ARG_KW  = 0x04 // kw-only, pos-or-kw, varkwargs
	CO_FAST_ARG_VAR = 0x08 // varargs, varkwargs
	CO_FAST_ARG     = CO_FAST_ARG_POS | CO_FAST_ARG_KW | CO_FAST_ARG_VAR
	CO_FAST_HIDDEN  = 0x10
	CO_FAST_LOCAL   = 0x20
	CO_FAST_CELL    = 0x40
	CO_FAST_FREE    = 0x80
)

// PyCodeObject is a code object.
type PyCodeObject struct {
	Object

	coConsts         *TupleObject
	coNames          *TupleObject
	coExceptiontable []bytecode.Handler
	coFlags          int

	coArgcount        int
	coPosonlyargcount int
	coKwonlyargcount  int
	coStacksize       int // the temporary registers after the localsplus
	coFirstlineno     int

	coNlocalsplus int
	coFramesize   int
	coNlocals     int
	coNcellvars   int
	coNfreevars   int
	coVersion     uint32

	coLocalsplusnames *TupleObject
	coLocalspluskinds []byte
	coFilename        *StrObject
	coName            *StrObject
	coQualname        *StrObject
	coPositions       []bytecode.Position
	coWeakreflist     *weakrefList // to support weakrefs to code objects

	// code holds the instructions.
	code []bytecode.Instr
}

// PyCode_Type is the type of code objects.
var PyCode_Type TypeObject

// PyCode_Check reports whether op is a code object.
func PyCode_Check(op Value) bool { return Py_IS_TYPE(op, &PyCode_Type) }

// asCode returns the code object op refers to.
func asCode(op Value) *PyCodeObject { return cast[PyCodeObject](op.O) }

// value returns the Value that refers to co.
func (co *PyCodeObject) value() Value { return valueOf(co) }

// code_repr is repr(code).
func code_repr(ts *ThreadState, op Value) Value {
	co := asCode(op)
	lineno := co.coFirstlineno
	if lineno == 0 {
		lineno = -1
	}
	if co.coFilename != nil && PyUnicode_Check(co.coFilename.value()) {
		return PyUnicode_FromFormat(ts, "<code object %U at %p, file \"%U\", line %d>",
			co.coName, op, co.coFilename, lineno)
	}
	return PyUnicode_FromFormat(ts, "<code object %U at %p, file ???, line %d>", co.coName, op, lineno)
}

func init() {
	PyCode_Type = TypeObject{
		TpName:      "code",
		TpBasicsize: 208,
		TpItemsize:  2,
		TpRepr:      code_repr,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpDoc:       "Create a code object.  Not for the faint of heart.",
		// offsetof(PyCodeObject, co_weakreflist)
		TpWeaklistoffset: 144,
		TpMembers: []PyMemberDef{
			readonlyIntMember("co_argcount", func(c *PyCodeObject) int { return c.coArgcount }),
			readonlyIntMember("co_posonlyargcount", func(c *PyCodeObject) int { return c.coPosonlyargcount }),
			readonlyIntMember("co_kwonlyargcount", func(c *PyCodeObject) int { return c.coKwonlyargcount }),
			readonlyIntMember("co_stacksize", func(c *PyCodeObject) int { return c.coStacksize }),
			readonlyIntMember("co_flags", func(c *PyCodeObject) int { return c.coFlags }),
			readonlyIntMember("co_nlocals", func(c *PyCodeObject) int { return c.coNlocals }),
			readonlyIntMember("co_firstlineno", func(c *PyCodeObject) int { return c.coFirstlineno }),
			readonlyValueMember("co_consts", func(c *PyCodeObject) Value { return c.coConsts.value() }),
			readonlyValueMember("co_names", func(c *PyCodeObject) Value { return c.coNames.value() }),
			readonlyValueMember("co_filename", func(c *PyCodeObject) Value { return c.coFilename.value() }),
			readonlyValueMember("co_name", func(c *PyCodeObject) Value { return c.coName.value() }),
			readonlyValueMember("co_qualname", func(c *PyCodeObject) Value { return c.coQualname.value() }),
		},
		layout: layoutOfWeak(0, func(c *PyCodeObject) **weakrefList { return &c.coWeakreflist }),
	}
	registerStaticType(&PyCode_Type)
}

// readonlyIntMember returns a read-only member of type Py_T_INT of a T.
func readonlyIntMember[T any](name string, get func(*T) int) PyMemberDef {
	return PyMemberDef{
		Name:     name,
		Get:      func(ts *ThreadState, obj Value) Value { return MakeInt(int64(get(cast[T](obj.O)))) },
		Flags:    Py_READONLY,
		ReadOnly: true,
	}
}

// readonlyValueMember returns a read-only member of type _Py_T_OBJECT of a
// T whose value is never NULL.
func readonlyValueMember[T any](name string, get func(*T) Value) PyMemberDef {
	return PyMemberDef{
		Name:     name,
		Get:      func(ts *ThreadState, obj Value) Value { return get(cast[T](obj.O)) },
		Flags:    Py_READONLY,
		ReadOnly: true,
	}
}

// _PyLocals_GetKind returns the kind of the local variable i.
func _PyLocals_GetKind(kinds []byte, i int) byte { return kinds[i] }

// PyUnstable_Code_GetFirstFree returns the index of the first free
// variable of co in its localsplus.
func PyUnstable_Code_GetFirstFree(co *PyCodeObject) int {
	return co.coNlocalsplus - co.coNfreevars
}

// should_intern_string reports whether the str constant o matches
// [a-zA-Z0-9_]: such constants are interned.
func should_intern_string(o *StrObject) bool {
	if !PyUnicode_IS_ASCII(o) {
		return false
	}
	s := PyUnicode_AsUTF8(o)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// get_localsplus_counts counts the locals, cells and free variables of the
// kinds kinds.
func get_localsplus_counts(kinds []byte) (nlocals, ncellvars, nfreevars int) {
	for _, kind := range kinds {
		if kind&CO_FAST_LOCAL != 0 {
			nlocals++
			if kind&CO_FAST_CELL != 0 {
				ncellvars++
			}
		} else if kind&CO_FAST_CELL != 0 {
			ncellvars++
		} else if kind&CO_FAST_FREE != 0 {
			nfreevars++
		}
	}
	return
}

// get_localsplus_names returns the names of the localsplus of co of the
// kind kind.
func get_localsplus_names(co *PyCodeObject, kind byte, num int) Value {
	names := make([]Value, 0, num)
	for i, k := range co.coLocalspluskinds {
		if k&kind != 0 {
			names = append(names, co.coLocalsplusnames.ObItem[i])
		}
	}
	return tupleFromSlice(names).value()
}

// _PyCode_GetVarnames returns co_varnames.
func _PyCode_GetVarnames(co *PyCodeObject) Value {
	return get_localsplus_names(co, CO_FAST_LOCAL, co.coNlocals)
}

// _PyCode_GetCellvars returns co_cellvars.
func _PyCode_GetCellvars(co *PyCodeObject) Value {
	return get_localsplus_names(co, CO_FAST_CELL, co.coNcellvars)
}

// _PyCode_GetFreevars returns co_freevars.
func _PyCode_GetFreevars(co *PyCodeObject) Value {
	return get_localsplus_names(co, CO_FAST_FREE, co.coNfreevars)
}

// codeConst returns the object of the constant c.
func codeConst(ts *ThreadState, c *bytecode.Const, filename *StrObject) Value {
	switch c.Kind {
	case bytecode.ConstNone:
		return Py_None
	case bytecode.ConstEllipsis:
		return Py_Ellipsis
	case bytecode.ConstBool:
		return PyBool_FromLong(c.Bool)
	case bytecode.ConstInt:
		if c.Big != nil {
			return PyLong_FromBig(c.Big)
		}
		return MakeInt(c.Int)
	case bytecode.ConstFloat:
		return MakeFloat(c.Float)
	case bytecode.ConstComplex:
		return PyComplex_FromDoubles(c.Float, c.Imag)
	case bytecode.ConstStr:
		s := unicodeFromString(c.Str)
		if should_intern_string(s) {
			s = PyUnicode_InternMortal(ts, s)
		}
		return s.value()
	case bytecode.ConstBytes:
		return PyBytes_FromString(c.Str)
	case bytecode.ConstTuple:
		items := make([]Value, len(c.Items))
		for i := range c.Items {
			if items[i] = codeConst(ts, &c.Items[i], filename); items[i].IsNULL() {
				return NULL
			}
		}
		return tupleFromSlice(items).value()
	case bytecode.ConstFrozenset:
		items := make([]Value, len(c.Items))
		for i := range c.Items {
			if items[i] = codeConst(ts, &c.Items[i], filename); items[i].IsNULL() {
				return NULL
			}
		}
		return PyFrozenSet_New(ts, tupleFromSlice(items).value())
	case bytecode.ConstCode:
		co := _PyCode_FromBytecode(ts, c.Code, filename)
		if co == nil {
			return NULL
		}
		return co.value()
	}
	PyErr_SetString(ts, PyExc_SystemError, "orochi: unknown kind of constant")
	return NULL
}

// _PyCode_FromBytecode returns the code object of the compiled code c, or
// nil with an exception set. filename, when not nil, is the filename
// object to share with the nested code objects (CPython's compiler gives
// them all the same one).
func _PyCode_FromBytecode(ts *ThreadState, c *bytecode.Code, filename *StrObject) *PyCodeObject {
	if filename == nil {
		filename = PyUnicode_InternMortal(ts, unicodeFromString(c.Filename))
	}
	consts := make([]Value, len(c.Consts))
	for i := range c.Consts {
		if consts[i] = codeConst(ts, &c.Consts[i], filename); consts[i].IsNULL() {
			return nil
		}
	}
	names := make([]Value, len(c.Names))
	for i, n := range c.Names {
		names[i] = PyUnicode_InternFromString(ts, n).value()
	}
	lpNames := make([]Value, len(c.LocalsPlusNames))
	for i, n := range c.LocalsPlusNames {
		lpNames[i] = PyUnicode_InternFromString(ts, n).value()
	}
	nlocals, ncellvars, nfreevars := get_localsplus_counts(c.LocalsPlusKinds)
	co := &PyCodeObject{
		Object:            Object{ObType: &PyCode_Type},
		coConsts:          tupleFromSlice(consts),
		coNames:           tupleFromSlice(names),
		coExceptiontable:  c.Handlers,
		coFlags:           c.Flags,
		coArgcount:        c.ArgCount,
		coPosonlyargcount: c.PosOnlyArgCount,
		coKwonlyargcount:  c.KwOnlyArgCount,
		coStacksize:       c.NRegs,
		coFirstlineno:     c.FirstLineNo,
		coNlocalsplus:     len(c.LocalsPlusNames),
		coFramesize:       len(c.LocalsPlusNames) + c.NRegs,
		coNlocals:         nlocals,
		coNcellvars:       ncellvars,
		coNfreevars:       nfreevars,
		coLocalsplusnames: tupleFromSlice(lpNames),
		coLocalspluskinds: c.LocalsPlusKinds,
		coFilename:        filename,
		coName:            PyUnicode_InternFromString(ts, c.Name),
		coQualname:        PyUnicode_InternFromString(ts, c.QualName),
		coPositions:       c.Positions,
		code:              c.Instrs,
	}
	co.coVersion = ts.interp.nextCodeVersion()
	return co
}

// code_positions is code.co_positions(): an iterator of the (line,
// end_line, column, end_column) of each instruction, with None where it
// has none. orochi: one entry per instruction, which tb_lasti and f_lasti
// count in units of two, as CPython's code units.
func code_positions(ts *ThreadState, self Value) Value {
	co := asCode(self)
	items := make([]Value, len(co.coPositions))
	opt := func(v int32) Value {
		if v < 0 {
			return Py_None
		}
		return MakeInt(int64(v))
	}
	for i, p := range co.coPositions {
		if p.Line < 0 {
			items[i] = tupleFromSlice([]Value{Py_None, Py_None, Py_None, Py_None}).value()
			continue
		}
		items[i] = tupleFromSlice([]Value{opt(p.Line), opt(p.EndLine), opt(p.Col), opt(p.EndCol)}).value()
	}
	return PyObject_GetIter(ts, listFromSlice(items).value())
}

// code_lines is code.co_lines(): an iterator of (start, end, line) for the
// runs of instructions on one line, in bytes (two per instruction).
func code_lines(ts *ThreadState, self Value) Value {
	co := asCode(self)
	var items []Value
	start := 0
	for i := 1; i <= len(co.coPositions); i++ {
		if i < len(co.coPositions) && co.coPositions[i].Line == co.coPositions[start].Line {
			continue
		}
		line := Py_None
		if l := co.coPositions[start].Line; l >= 0 {
			line = MakeInt(int64(l))
		}
		items = append(items, tupleFromSlice([]Value{MakeInt(int64(2 * start)), MakeInt(int64(2 * i)), line}).value())
		start = i
	}
	return PyObject_GetIter(ts, listFromSlice(items).value())
}

func init() {
	PyCode_Type.TpMembers = append(PyCode_Type.TpMembers,
		readonlyValueMember("co_varnames", _PyCode_GetVarnames),
		readonlyValueMember("co_cellvars", _PyCode_GetCellvars),
		readonlyValueMember("co_freevars", _PyCode_GetFreevars),
	)
	PyCode_Type.TpMethods = append(PyCode_Type.TpMethods,
		PyMethodDef{MlName: "co_positions", MlMeth: methNoargs(code_positions), MlFlags: METH_NOARGS},
		PyMethodDef{MlName: "co_lines", MlMeth: methNoargs(code_lines), MlFlags: METH_NOARGS},
	)
}
