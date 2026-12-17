// Translates Modules/_opcode.c and Modules/clinic/_opcode.c.h of CPython
// 3.14.6: the built-in module _opcode, over the opcode metadata of
// Include/internal/pycore_opcode_metadata.h (zopcode_metadata.go, made by
// scripts/opcodemetagen) and the stack-effect functions of Python/flowgraph.c.
//
// orochi: orochi has no specializing or tier-2 interpreter, so
// ENABLE_SPECIALIZATION and ENABLE_SPECIALIZATION_FT are 0 and get_executor
// always raises the RuntimeError of a build without executors. Py_STATS is
// off, as in CPython's ordinary builds, so get_specialization_stats() is None.

package vm

import "math"

// PY_INVALID_STACK_EFFECT is INT_MAX (Include/cpython/compile.h).
const PY_INVALID_STACK_EFFECT = math.MaxInt

// MAX_REAL_OPCODE is pycore_opcode_utils.h's.
const MAX_REAL_OPCODE = 254

// IS_VALID_OPCODE is pycore_opcode_metadata.h's.
func IS_VALID_OPCODE(op int) bool {
	return op >= 0 && op < len(_PyOpcode_opcode_metadata) &&
		_PyOpcode_opcode_metadata[op].validEntry
}

// OPCODE_HAS_ARG is pycore_opcode_metadata.h's. op must be valid, as in C
// (the module functions check IS_VALID_OPCODE first).
func OPCODE_HAS_ARG(op int) bool { return _PyOpcode_opcode_metadata[op].flags&HAS_ARG_FLAG != 0 }

// OPCODE_HAS_CONST is pycore_opcode_metadata.h's.
func OPCODE_HAS_CONST(op int) bool { return _PyOpcode_opcode_metadata[op].flags&HAS_CONST_FLAG != 0 }

// OPCODE_HAS_NAME is pycore_opcode_metadata.h's.
func OPCODE_HAS_NAME(op int) bool { return _PyOpcode_opcode_metadata[op].flags&HAS_NAME_FLAG != 0 }

// OPCODE_HAS_JUMP is pycore_opcode_metadata.h's.
func OPCODE_HAS_JUMP(op int) bool { return _PyOpcode_opcode_metadata[op].flags&HAS_JUMP_FLAG != 0 }

// OPCODE_HAS_FREE is pycore_opcode_metadata.h's.
func OPCODE_HAS_FREE(op int) bool { return _PyOpcode_opcode_metadata[op].flags&HAS_FREE_FLAG != 0 }

// OPCODE_HAS_LOCAL is pycore_opcode_metadata.h's.
func OPCODE_HAS_LOCAL(op int) bool { return _PyOpcode_opcode_metadata[op].flags&HAS_LOCAL_FLAG != 0 }

// IS_BLOCK_PUSH_OPCODE is pycore_opcode_utils.h's.
func IS_BLOCK_PUSH_OPCODE(opcode int) bool {
	return opcode == cpOpcode_SETUP_FINALLY ||
		opcode == cpOpcode_SETUP_WITH ||
		opcode == cpOpcode_SETUP_CLEANUP
}

// stack_effects is the struct of flowgraph.c's get_stack_effects.
type stack_effects struct {
	/* The stack effect of the instruction. */
	net int
}

// get_stack_effects computes the stack effects of opcode with argument
// oparg. jump is 0 when the instruction does not jump, 1 when it does and
// -1 for the maximum.
func get_stack_effects(opcode, oparg, jump int, effects *stack_effects) int {
	if opcode < 0 {
		return -1
	}
	if opcode <= MAX_REAL_OPCODE && _PyOpcode_Deopt[opcode] != uint8(opcode) {
		// Specialized instructions are not supported.
		return -1
	}
	popped := _PyOpcode_num_popped(opcode, oparg)
	pushed := _PyOpcode_num_pushed(opcode, oparg)
	if popped < 0 || pushed < 0 {
		return -1
	}
	if IS_BLOCK_PUSH_OPCODE(opcode) && jump == 0 {
		effects.net = 0
		return 0
	}
	effects.net = pushed - popped
	return 0
}

// PyCompile_OpcodeStackEffectWithJump is flowgraph.c's exported API.
func PyCompile_OpcodeStackEffectWithJump(opcode, oparg, jump int) int {
	var effs stack_effects
	if get_stack_effects(opcode, oparg, jump, &effs) < 0 {
		return PY_INVALID_STACK_EFFECT
	}
	return effs.net
}

// PyCompile_OpcodeStackEffect is flowgraph.c's exported API.
func PyCompile_OpcodeStackEffect(opcode, oparg int) int {
	var effs stack_effects
	if get_stack_effects(opcode, oparg, -1, &effs) < 0 {
		return PY_INVALID_STACK_EFFECT
	}
	return effs.net
}

/*[clinic input]

_opcode.stack_effect -> int

  opcode: int
  oparg: object = None
  /
  *
  jump: object = None

Compute the stack effect of the opcode.
[clinic start generated code]*/

func _opcode_stack_effect_impl(ts *ThreadState, module Value, opcode int, oparg, jump Value) int {
	oparg_int := 0
	var jump_int int

	if !Is(oparg, Py_None) {
		// orochi: C casts the long to an int here; a Go int is as wide as
		// the long on the 64-bit platforms, so the cast is explicit.
		oparg_long := PyLong_AsLong(ts, oparg)
		if oparg_long == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		oparg_int = int(int32(oparg_long))
	}

	if Is(jump, Py_None) {
		jump_int = -1
	} else if Is(jump, Py_True) {
		jump_int = 1
	} else if Is(jump, Py_False) {
		jump_int = 0
	} else {
		PyErr_SetString(ts, PyExc_ValueError,
			"stack_effect: jump must be False, True or None")
		return -1
	}
	effect := PyCompile_OpcodeStackEffectWithJump(opcode, oparg_int, jump_int)
	if effect == PY_INVALID_STACK_EFFECT {
		PyErr_SetString(ts, PyExc_ValueError, "invalid opcode or oparg")
		return -1
	}
	return effect
}

const _opcode_stack_effect__doc__ = "stack_effect($module, opcode, oparg=None, /, *, jump=None)\n" +
	"--\n" +
	"\n" +
	"Compute the stack effect of the opcode."

var _opcode_stack_effect_parser = _PyArg_Parser{
	keywords: []string{"", "", "jump"},
	fname:    "stack_effect",
}

func _opcode_stack_effect(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var opcode int
	oparg := Py_None
	jump := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_opcode_stack_effect_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	opcode = PyLong_AsInt(ts, args[0])
	if opcode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional_posonly
	}
	noptargs--
	oparg = args[1]
skip_optional_posonly:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	jump = args[2]
skip_optional_kwonly:
	{
		result := _opcode_stack_effect_impl(ts, module, opcode, oparg, jump)
		if result == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		return_value = PyLong_FromLong(int64(result))
	}

exit:
	return return_value
}

/*[clinic input]

_opcode.is_valid -> bool

  opcode: int

Return True if opcode is valid, False otherwise.
[clinic start generated code]*/

func _opcode_is_valid_impl(ts *ThreadState, module Value, opcode int) bool {
	return IS_VALID_OPCODE(opcode)
}

const _opcode_is_valid__doc__ = "is_valid($module, /, opcode)\n" +
	"--\n" +
	"\n" +
	"Return True if opcode is valid, False otherwise."

var _opcode_is_valid_parser = _PyArg_Parser{
	keywords: []string{"opcode"},
	fname:    "is_valid",
}

func _opcode_is_valid(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var opcode int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_opcode_is_valid_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	opcode = PyLong_AsInt(ts, args[0])
	if opcode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_opcode_is_valid_impl(ts, module, opcode))

exit:
	return return_value
}

/*[clinic input]

_opcode.has_arg -> bool

  opcode: int

Return True if the opcode uses its oparg, False otherwise.
[clinic start generated code]*/

func _opcode_has_arg_impl(ts *ThreadState, module Value, opcode int) bool {
	return IS_VALID_OPCODE(opcode) && OPCODE_HAS_ARG(opcode)
}

const _opcode_has_arg__doc__ = "has_arg($module, /, opcode)\n" +
	"--\n" +
	"\n" +
	"Return True if the opcode uses its oparg, False otherwise."

var _opcode_has_arg_parser = _PyArg_Parser{
	keywords: []string{"opcode"},
	fname:    "has_arg",
}

func _opcode_has_arg(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var opcode int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_opcode_has_arg_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	opcode = PyLong_AsInt(ts, args[0])
	if opcode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_opcode_has_arg_impl(ts, module, opcode))

exit:
	return return_value
}

/*[clinic input]

_opcode.has_const -> bool

  opcode: int

Return True if the opcode accesses a constant, False otherwise.
[clinic start generated code]*/

func _opcode_has_const_impl(ts *ThreadState, module Value, opcode int) bool {
	return IS_VALID_OPCODE(opcode) && OPCODE_HAS_CONST(opcode)
}

const _opcode_has_const__doc__ = "has_const($module, /, opcode)\n" +
	"--\n" +
	"\n" +
	"Return True if the opcode accesses a constant, False otherwise."

var _opcode_has_const_parser = _PyArg_Parser{
	keywords: []string{"opcode"},
	fname:    "has_const",
}

func _opcode_has_const(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var opcode int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_opcode_has_const_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	opcode = PyLong_AsInt(ts, args[0])
	if opcode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_opcode_has_const_impl(ts, module, opcode))

exit:
	return return_value
}

/*[clinic input]
_opcode.has_name -> bool

  opcode: int

Return True if the opcode accesses an attribute by name, False otherwise.
[clinic start generated code]*/

func _opcode_has_name_impl(ts *ThreadState, module Value, opcode int) bool {
	return IS_VALID_OPCODE(opcode) && OPCODE_HAS_NAME(opcode)
}

const _opcode_has_name__doc__ = "has_name($module, /, opcode)\n" +
	"--\n" +
	"\n" +
	"Return True if the opcode accesses an attribute by name, False otherwise."

var _opcode_has_name_parser = _PyArg_Parser{
	keywords: []string{"opcode"},
	fname:    "has_name",
}

func _opcode_has_name(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var opcode int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_opcode_has_name_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	opcode = PyLong_AsInt(ts, args[0])
	if opcode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_opcode_has_name_impl(ts, module, opcode))

exit:
	return return_value
}

/*[clinic input]

_opcode.has_jump -> bool

  opcode: int

Return True if the opcode has a jump target, False otherwise.
[clinic start generated code]*/

func _opcode_has_jump_impl(ts *ThreadState, module Value, opcode int) bool {
	return IS_VALID_OPCODE(opcode) && OPCODE_HAS_JUMP(opcode)
}

const _opcode_has_jump__doc__ = "has_jump($module, /, opcode)\n" +
	"--\n" +
	"\n" +
	"Return True if the opcode has a jump target, False otherwise."

var _opcode_has_jump_parser = _PyArg_Parser{
	keywords: []string{"opcode"},
	fname:    "has_jump",
}

func _opcode_has_jump(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var opcode int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_opcode_has_jump_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	opcode = PyLong_AsInt(ts, args[0])
	if opcode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_opcode_has_jump_impl(ts, module, opcode))

exit:
	return return_value
}

/*[clinic input]

_opcode.has_free -> bool

  opcode: int

Return True if the opcode accesses a free variable, False otherwise.

Note that 'free' in this context refers to names in the current scope
that are referenced by inner scopes or names in outer scopes that are
referenced from this scope. It does not include references to global
or builtin scopes.
[clinic start generated code]*/

func _opcode_has_free_impl(ts *ThreadState, module Value, opcode int) bool {
	return IS_VALID_OPCODE(opcode) && OPCODE_HAS_FREE(opcode)
}

const _opcode_has_free__doc__ = "has_free($module, /, opcode)\n" +
	"--\n" +
	"\n" +
	"Return True if the opcode accesses a free variable, False otherwise.\n" +
	"\n" +
	"Note that 'free' in this context refers to names in the current scope\n" +
	"that are referenced by inner scopes or names in outer scopes that are\n" +
	"referenced from this scope. It does not include references to global\n" +
	"or builtin scopes."

var _opcode_has_free_parser = _PyArg_Parser{
	keywords: []string{"opcode"},
	fname:    "has_free",
}

func _opcode_has_free(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var opcode int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_opcode_has_free_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	opcode = PyLong_AsInt(ts, args[0])
	if opcode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_opcode_has_free_impl(ts, module, opcode))

exit:
	return return_value
}

/*[clinic input]

_opcode.has_local -> bool

  opcode: int

Return True if the opcode accesses a local variable, False otherwise.
[clinic start generated code]*/

func _opcode_has_local_impl(ts *ThreadState, module Value, opcode int) bool {
	return IS_VALID_OPCODE(opcode) && OPCODE_HAS_LOCAL(opcode)
}

const _opcode_has_local__doc__ = "has_local($module, /, opcode)\n" +
	"--\n" +
	"\n" +
	"Return True if the opcode accesses a local variable, False otherwise."

var _opcode_has_local_parser = _PyArg_Parser{
	keywords: []string{"opcode"},
	fname:    "has_local",
}

func _opcode_has_local(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var opcode int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_opcode_has_local_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	opcode = PyLong_AsInt(ts, args[0])
	if opcode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_opcode_has_local_impl(ts, module, opcode))

exit:
	return return_value
}

/*[clinic input]

_opcode.has_exc -> bool

  opcode: int

Return True if the opcode sets an exception handler, False otherwise.
[clinic start generated code]*/

func _opcode_has_exc_impl(ts *ThreadState, module Value, opcode int) bool {
	return IS_BLOCK_PUSH_OPCODE(opcode)
}

const _opcode_has_exc__doc__ = "has_exc($module, /, opcode)\n" +
	"--\n" +
	"\n" +
	"Return True if the opcode sets an exception handler, False otherwise."

var _opcode_has_exc_parser = _PyArg_Parser{
	keywords: []string{"opcode"},
	fname:    "has_exc",
}

func _opcode_has_exc(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var opcode int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_opcode_has_exc_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	opcode = PyLong_AsInt(ts, args[0])
	if opcode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_opcode_has_exc_impl(ts, module, opcode))

exit:
	return return_value
}

/*[clinic input]

_opcode.get_specialization_stats

Return the specialization stats
[clinic start generated code]*/

func _opcode_get_specialization_stats_impl(ts *ThreadState, module Value) Value {
	// #ifdef Py_STATS: return _Py_GetSpecializationStats()
	return Py_None
}

const _opcode_get_specialization_stats__doc__ = "get_specialization_stats($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the specialization stats"

func _opcode_get_specialization_stats(ts *ThreadState, module Value) Value {
	return _opcode_get_specialization_stats_impl(ts, module)
}

/*[clinic input]

_opcode.get_nb_ops

Return array of symbols of binary ops.

Indexed by the BINARY_OP oparg value.
[clinic start generated code]*/

// The opargs of BINARY_OP (Include/opcode.h).
const (
	NB_ADD                     = 0
	NB_AND                     = 1
	NB_FLOOR_DIVIDE            = 2
	NB_LSHIFT                  = 3
	NB_MATRIX_MULTIPLY         = 4
	NB_MULTIPLY                = 5
	NB_REMAINDER               = 6
	NB_OR                      = 7
	NB_POWER                   = 8
	NB_RSHIFT                  = 9
	NB_SUBTRACT                = 10
	NB_TRUE_DIVIDE             = 11
	NB_XOR                     = 12
	NB_INPLACE_ADD             = 13
	NB_INPLACE_AND             = 14
	NB_INPLACE_FLOOR_DIVIDE    = 15
	NB_INPLACE_LSHIFT          = 16
	NB_INPLACE_MATRIX_MULTIPLY = 17
	NB_INPLACE_MULTIPLY        = 18
	NB_INPLACE_REMAINDER       = 19
	NB_INPLACE_OR              = 20
	NB_INPLACE_POWER           = 21
	NB_INPLACE_RSHIFT          = 22
	NB_INPLACE_SUBTRACT        = 23
	NB_INPLACE_TRUE_DIVIDE     = 24
	NB_INPLACE_XOR             = 25
	NB_SUBSCR                  = 26

	NB_OPARG_LAST = 26
)

func _opcode_get_nb_ops_impl(ts *ThreadState, module Value) Value {
	list := PyList_New(NB_OPARG_LAST + 1)
	addNbOp := func(num int, name, str string) bool {
		pair := PyTuple_Pack(PyUnicode_FromString(name), PyUnicode_FromString(str))
		PyList_SET_ITEM(list, num, pair)
		return true
	}

	addNbOp(NB_ADD, "NB_ADD", "+")
	addNbOp(NB_AND, "NB_AND", "&")
	addNbOp(NB_FLOOR_DIVIDE, "NB_FLOOR_DIVIDE", "//")
	addNbOp(NB_LSHIFT, "NB_LSHIFT", "<<")
	addNbOp(NB_MATRIX_MULTIPLY, "NB_MATRIX_MULTIPLY", "@")
	addNbOp(NB_MULTIPLY, "NB_MULTIPLY", "*")
	addNbOp(NB_REMAINDER, "NB_REMAINDER", "%")
	addNbOp(NB_OR, "NB_OR", "|")
	addNbOp(NB_POWER, "NB_POWER", "**")
	addNbOp(NB_RSHIFT, "NB_RSHIFT", ">>")
	addNbOp(NB_SUBTRACT, "NB_SUBTRACT", "-")
	addNbOp(NB_TRUE_DIVIDE, "NB_TRUE_DIVIDE", "/")
	addNbOp(NB_XOR, "NB_XOR", "^")
	addNbOp(NB_INPLACE_ADD, "NB_INPLACE_ADD", "+=")
	addNbOp(NB_INPLACE_AND, "NB_INPLACE_AND", "&=")
	addNbOp(NB_INPLACE_FLOOR_DIVIDE, "NB_INPLACE_FLOOR_DIVIDE", "//=")
	addNbOp(NB_INPLACE_LSHIFT, "NB_INPLACE_LSHIFT", "<<=")
	addNbOp(NB_INPLACE_MATRIX_MULTIPLY, "NB_INPLACE_MATRIX_MULTIPLY", "@=")
	addNbOp(NB_INPLACE_MULTIPLY, "NB_INPLACE_MULTIPLY", "*=")
	addNbOp(NB_INPLACE_REMAINDER, "NB_INPLACE_REMAINDER", "%=")
	addNbOp(NB_INPLACE_OR, "NB_INPLACE_OR", "|=")
	addNbOp(NB_INPLACE_POWER, "NB_INPLACE_POWER", "**=")
	addNbOp(NB_INPLACE_RSHIFT, "NB_INPLACE_RSHIFT", ">>=")
	addNbOp(NB_INPLACE_SUBTRACT, "NB_INPLACE_SUBTRACT", "-=")
	addNbOp(NB_INPLACE_TRUE_DIVIDE, "NB_INPLACE_TRUE_DIVIDE", "/=")
	addNbOp(NB_INPLACE_XOR, "NB_INPLACE_XOR", "^=")
	addNbOp(NB_SUBSCR, "NB_SUBSCR", "[]")

	for i := 0; i <= NB_OPARG_LAST; i++ {
		if PyList_GET_ITEM(list, i).IsNULL() {
			PyErr_Format(ts, PyExc_ValueError,
				"Missing initialization for NB_OP %d", i)
			return NULL
		}
	}
	return list.value()
}

const _opcode_get_nb_ops__doc__ = "get_nb_ops($module, /)\n" +
	"--\n" +
	"\n" +
	"Return array of symbols of binary ops.\n" +
	"\n" +
	"Indexed by the BINARY_OP oparg value."

func _opcode_get_nb_ops(ts *ThreadState, module Value) Value {
	return _opcode_get_nb_ops_impl(ts, module)
}

/*[clinic input]

_opcode.get_intrinsic1_descs

Return a list of names of the unary intrinsics.
[clinic start generated code]*/

func _opcode_get_intrinsic1_descs_impl(ts *ThreadState, module Value) Value {
	list := PyList_New(MAX_INTRINSIC_1 + 1)
	for i := 0; i <= MAX_INTRINSIC_1; i++ {
		name := _PyCompile_GetUnaryIntrinsicName(i)
		if name.IsNULL() {
			return NULL
		}
		PyList_SET_ITEM(list, i, name)
	}
	return list.value()
}

const _opcode_get_intrinsic1_descs__doc__ = "get_intrinsic1_descs($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of names of the unary intrinsics."

func _opcode_get_intrinsic1_descs(ts *ThreadState, module Value) Value {
	return _opcode_get_intrinsic1_descs_impl(ts, module)
}

/*[clinic input]

_opcode.get_intrinsic2_descs

Return a list of names of the binary intrinsics.
[clinic start generated code]*/

func _opcode_get_intrinsic2_descs_impl(ts *ThreadState, module Value) Value {
	list := PyList_New(MAX_INTRINSIC_2 + 1)
	for i := 0; i <= MAX_INTRINSIC_2; i++ {
		name := _PyCompile_GetBinaryIntrinsicName(i)
		if name.IsNULL() {
			return NULL
		}
		PyList_SET_ITEM(list, i, name)
	}
	return list.value()
}

const _opcode_get_intrinsic2_descs__doc__ = "get_intrinsic2_descs($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of names of the binary intrinsics."

func _opcode_get_intrinsic2_descs(ts *ThreadState, module Value) Value {
	return _opcode_get_intrinsic2_descs_impl(ts, module)
}

/*[clinic input]

_opcode.get_special_method_names

Return a list of special method names.
[clinic start generated code]*/

func _opcode_get_special_method_names_impl(ts *ThreadState, module Value) Value {
	list := PyList_New(SPECIAL_MAX + 1)
	for i := 0; i <= SPECIAL_MAX; i++ {
		name := _Py_SpecialMethodName(i).value()
		PyList_SET_ITEM(list, i, name)
	}
	return list.value()
}

const _opcode_get_special_method_names__doc__ = "get_special_method_names($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of special method names."

func _opcode_get_special_method_names(ts *ThreadState, module Value) Value {
	return _opcode_get_special_method_names_impl(ts, module)
}

/*[clinic input]

_opcode.get_executor

  code: object
  offset: int

Return the executor object at offset in code if exists, None otherwise.
[clinic start generated code]*/

func _opcode_get_executor_impl(ts *ThreadState, module Value, code Value, offset int) Value {
	if !PyCode_Check(code) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected a code object, not '%.100s'",
			Py_TYPE(code).TpName)
		return NULL
	}
	// #ifdef _Py_TIER2: return _Py_GetExecutor(code, offset)
	PyErr_Format(ts, PyExc_RuntimeError,
		"Executors are not available in this build")
	return NULL
}

const _opcode_get_executor__doc__ = "get_executor($module, /, code, offset)\n" +
	"--\n" +
	"\n" +
	"Return the executor object at offset in code if exists, None otherwise."

var _opcode_get_executor_parser = _PyArg_Parser{
	keywords: []string{"code", "offset"},
	fname:    "get_executor",
}

func _opcode_get_executor(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	var code Value
	var offset int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_opcode_get_executor_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	code = args[0]
	offset = PyLong_AsInt(ts, args[1])
	if offset == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = _opcode_get_executor_impl(ts, module, code, offset)

exit:
	return return_value
}

var opcode_functions = []PyMethodDef{
	{MlName: "stack_effect", MlMeth: methFastcallKw(_opcode_stack_effect), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _opcode_stack_effect__doc__},
	{MlName: "is_valid", MlMeth: methFastcallKw(_opcode_is_valid), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _opcode_is_valid__doc__},
	{MlName: "has_arg", MlMeth: methFastcallKw(_opcode_has_arg), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _opcode_has_arg__doc__},
	{MlName: "has_const", MlMeth: methFastcallKw(_opcode_has_const), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _opcode_has_const__doc__},
	{MlName: "has_name", MlMeth: methFastcallKw(_opcode_has_name), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _opcode_has_name__doc__},
	{MlName: "has_jump", MlMeth: methFastcallKw(_opcode_has_jump), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _opcode_has_jump__doc__},
	{MlName: "has_free", MlMeth: methFastcallKw(_opcode_has_free), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _opcode_has_free__doc__},
	{MlName: "has_local", MlMeth: methFastcallKw(_opcode_has_local), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _opcode_has_local__doc__},
	{MlName: "has_exc", MlMeth: methFastcallKw(_opcode_has_exc), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _opcode_has_exc__doc__},
	{MlName: "get_specialization_stats", MlMeth: methNoargs(_opcode_get_specialization_stats), MlFlags: METH_NOARGS, MlDoc: _opcode_get_specialization_stats__doc__},
	{MlName: "get_nb_ops", MlMeth: methNoargs(_opcode_get_nb_ops), MlFlags: METH_NOARGS, MlDoc: _opcode_get_nb_ops__doc__},
	{MlName: "get_intrinsic1_descs", MlMeth: methNoargs(_opcode_get_intrinsic1_descs), MlFlags: METH_NOARGS, MlDoc: _opcode_get_intrinsic1_descs__doc__},
	{MlName: "get_intrinsic2_descs", MlMeth: methNoargs(_opcode_get_intrinsic2_descs), MlFlags: METH_NOARGS, MlDoc: _opcode_get_intrinsic2_descs__doc__},
	{MlName: "get_executor", MlMeth: methFastcallKw(_opcode_get_executor), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _opcode_get_executor__doc__},
	{MlName: "get_special_method_names", MlMeth: methNoargs(_opcode_get_special_method_names), MlFlags: METH_NOARGS, MlDoc: _opcode_get_special_method_names__doc__},
}

// orochi: orochi has no specializing interpreter (DESIGN.md: no inline
// caches yet), so these build constants are 0.
const (
	ENABLE_SPECIALIZATION    = 0
	ENABLE_SPECIALIZATION_FT = 0
)

func _opcode_exec(ts *ThreadState, m Value) int {
	if PyModule_AddIntConstant(ts, m, "ENABLE_SPECIALIZATION", ENABLE_SPECIALIZATION) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, m, "ENABLE_SPECIALIZATION_FT", ENABLE_SPECIALIZATION_FT) < 0 {
		return -1
	}
	return 0
}

var opcodemodule = PyModuleDef{
	MName:    "_opcode",
	MDoc:     "Opcode support module.",
	MMethods: opcode_functions,
	MExec:    _opcode_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__opcode makes the _opcode module.
func PyInit__opcode(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &opcodemodule)
}

func init() {
	PyImport_AppendInittab("_opcode", PyInit__opcode)
}
