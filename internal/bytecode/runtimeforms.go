package bytecode

import "math"

// The run-time forms: operations that an instruction takes while the
// interpreter runs it, as CPython's specializing adaptive interpreter
// rewrites its instructions (Python/specialize.c). A form has the operands
// and the flags of the operation it stands for (Op.Base), and does the same,
// for the operands that the instruction has met. No code object that is
// marshaled, disassembled or compared holds one: Generalize takes them out.
//
// They are numbered down from the last value of an Op, away from the
// operations that the marshal format numbers. The interpreter's switch then
// has cases for the first and the last value of the type, so Go leaves out the
// range check before its jump table, which every instruction would run. And
// OpCallNative is the last one because the case of the last value is the first
// in which Go looks for the place of evalFast's spills. It stops after a
// hundred cases, and then stores the loop's variables before every
// instruction (see TestEvalFastMachineCode).
const (
	// An adaptive positional call of a C function or method (CPython's
	// CALL_BUILTIN_*, CALL_METHOD_DESCRIPTOR_*, CALL_TYPE_1, CALL_ISINSTANCE,
	// CALL_LIST_APPEND and the like).
	OpCallNative Op = math.MaxUint8 - iota

	// An adaptive positional call of Python functions that bind each argument to
	// a parameter of its own (CALL_PY_EXACT_ARGS), and of one Python function
	// that needs more (CALL_PY_GENERAL).
	OpCallPySimple
	OpCallPyGeneral

	// An adaptive positional call of the exact len builtin.
	OpCallLen

	// The load of an attribute that instances of one class hold in their
	// shape storage (LOAD_ATTR_INSTANCE_VALUE).
	OpLoadAttrInstance

	// The other loads of an attribute that depend on one type: from a slot of
	// the instance (LOAD_ATTR_SLOT), of a plain value of the class by an
	// instance that has no attribute of the name
	// (LOAD_ATTR_NONDESCRIPTOR_WITH_VALUES, LOAD_ATTR_NONDESCRIPTOR_NO_DICT),
	// from a class (LOAD_ATTR_CLASS) and from a module (LOAD_ATTR_MODULE).
	OpLoadAttrSlot
	OpLoadAttrNondescriptor
	OpLoadAttrClass
	OpLoadAttrModule

	// The load of a property, which runs its function (LOAD_ATTR_PROPERTY).
	OpLoadAttrProperty

	// What evalFast makes of an instruction whose operand has a special method in
	// Python, for one trip to the place that enters functions, which puts the
	// operation back first. So nothing else ever meets it.
	OpEnterSpecial

	// LoadAttrInstance, and the load of a method, at a site that has met up to
	// four types, or shapes of a type.
	OpLoadAttrInstances
	OpLoadMethods

	// The store of an attribute: one that the instance has in its shape storage
	// (STORE_ATTR_INSTANCE_VALUE), a new one that takes the instance to the
	// next shape, and a slot (STORE_ATTR_SLOT).
	OpStoreAttrInstance
	OpStoreAttrAdd
	OpStoreAttrSlot

	// The load of a name that the globals hold (LOAD_GLOBAL_MODULE), and of one
	// that they do not and the builtins do (LOAD_GLOBAL_BUILTIN).
	OpLoadGlobalModule
	OpLoadGlobalBuiltin

	// The load, for a call, of a method of a class whose instances hold their
	// attributes in shape storage (LOAD_ATTR_METHOD_WITH_VALUES), of a class
	// whose instances have no attributes (LOAD_ATTR_METHOD_NO_DICT), and of
	// a name of a module (LOAD_ATTR_MODULE).
	OpLoadMethodWithValues
	OpLoadMethodNoDict
	OpLoadMethodModule

	// The load of a method of a class whose instances can have a dict and have
	// none (LOAD_ATTR_METHOD_LAZY_DICT).
	OpLoadMethodLazyDict

	// The step of a loop over a range of ints that fit a machine word
	// (FOR_ITER_RANGE), over a list (FOR_ITER_LIST) and over a tuple
	// (FOR_ITER_TUPLE).
	OpForIterRange
	OpForIterList
	OpForIterTuple

	// The step of a loop that unpacks the items of an enumerate, or of a zip
	// (InstrFlagForIterUnpack).
	OpForIterEnumerate
	OpForIterZip

	// A comparison of two ints that fit a machine word with the conditional jump
	// after it (COMPARE_OP_INT and the POP_JUMP_IF after it), and the same for a
	// constant-operand comparison, which stands for three instructions
	// (OpLtConst). The loader gives them to the comparisons with
	// InstrFlagFusedBranch, whose operands it does not know (Specialize): the
	// first that are not two such ints put the operation back for good.
	OpLtIntJump
	OpLeIntJump
	OpEqIntJump
	OpNeIntJump
	OpGtIntJump
	OpGeIntJump
	OpLtConstIntJump
	OpLeConstIntJump
	OpEqConstIntJump
	OpNeConstIntJump
	OpGtConstIntJump
	OpGeConstIntJump

	runtimeFormsEnd
)

// runtimeForms holds the run-time forms by their distance from the last value
// of an Op.
var runtimeForms = [math.MaxUint8 - int(runtimeFormsEnd)]struct {
	base Op
	name string
}{
	math.MaxUint8 - OpCallNative:    {OpCall, "CallNative"},
	math.MaxUint8 - OpCallPySimple:  {OpCall, "CallPySimple"},
	math.MaxUint8 - OpCallPyGeneral: {OpCall, "CallPyGeneral"},
	math.MaxUint8 - OpCallLen:       {OpCall, "CallLen"},

	math.MaxUint8 - OpLoadAttrInstance:      {OpLoadAttr, "LoadAttrInstance"},
	math.MaxUint8 - OpLoadAttrSlot:          {OpLoadAttr, "LoadAttrSlot"},
	math.MaxUint8 - OpLoadAttrNondescriptor: {OpLoadAttr, "LoadAttrNondescriptor"},
	math.MaxUint8 - OpLoadAttrClass:         {OpLoadAttr, "LoadAttrClass"},
	math.MaxUint8 - OpLoadAttrModule:        {OpLoadAttr, "LoadAttrModule"},
	math.MaxUint8 - OpLoadAttrProperty:      {OpLoadAttr, "LoadAttrProperty"},
	math.MaxUint8 - OpEnterSpecial:          {OpNop, "EnterSpecial"},
	math.MaxUint8 - OpLoadAttrInstances:     {OpLoadAttr, "LoadAttrInstances"},
	math.MaxUint8 - OpLoadMethods:           {OpLoadMethod, "LoadMethods"},

	math.MaxUint8 - OpStoreAttrInstance: {OpStoreAttr, "StoreAttrInstance"},
	math.MaxUint8 - OpStoreAttrAdd:      {OpStoreAttr, "StoreAttrAdd"},
	math.MaxUint8 - OpStoreAttrSlot:     {OpStoreAttr, "StoreAttrSlot"},

	math.MaxUint8 - OpLoadGlobalModule:  {OpLoadGlobal, "LoadGlobalModule"},
	math.MaxUint8 - OpLoadGlobalBuiltin: {OpLoadGlobal, "LoadGlobalBuiltin"},

	math.MaxUint8 - OpLoadMethodWithValues: {OpLoadMethod, "LoadMethodWithValues"},
	math.MaxUint8 - OpLoadMethodNoDict:     {OpLoadMethod, "LoadMethodNoDict"},
	math.MaxUint8 - OpLoadMethodModule:     {OpLoadMethod, "LoadMethodModule"},
	math.MaxUint8 - OpLoadMethodLazyDict:   {OpLoadMethod, "LoadMethodLazyDict"},

	math.MaxUint8 - OpForIterRange: {OpForIter, "ForIterRange"},
	math.MaxUint8 - OpForIterList:  {OpForIter, "ForIterList"},
	math.MaxUint8 - OpForIterTuple: {OpForIter, "ForIterTuple"},

	math.MaxUint8 - OpForIterEnumerate: {OpForIter, "ForIterEnumerate"},
	math.MaxUint8 - OpForIterZip:       {OpForIter, "ForIterZip"},

	math.MaxUint8 - OpLtIntJump: {OpLt, "LtIntJump"},
	math.MaxUint8 - OpLeIntJump: {OpLe, "LeIntJump"},
	math.MaxUint8 - OpEqIntJump: {OpEq, "EqIntJump"},
	math.MaxUint8 - OpNeIntJump: {OpNe, "NeIntJump"},
	math.MaxUint8 - OpGtIntJump: {OpGt, "GtIntJump"},
	math.MaxUint8 - OpGeIntJump: {OpGe, "GeIntJump"},

	math.MaxUint8 - OpLtConstIntJump: {OpLtConst, "LtConstIntJump"},
	math.MaxUint8 - OpLeConstIntJump: {OpLeConst, "LeConstIntJump"},
	math.MaxUint8 - OpEqConstIntJump: {OpEqConst, "EqConstIntJump"},
	math.MaxUint8 - OpNeConstIntJump: {OpNeConst, "NeConstIntJump"},
	math.MaxUint8 - OpGtConstIntJump: {OpGtConst, "GtConstIntJump"},
	math.MaxUint8 - OpGeConstIntJump: {OpGeConst, "GeConstIntJump"},
}

// IsRuntimeForm reports whether op is a run-time form.
func (op Op) IsRuntimeForm() bool { return op > runtimeFormsEnd }

// Base returns the operation that a run-time form stands for, and every other
// operation itself.
func (op Op) Base() Op {
	if op > runtimeFormsEnd {
		return runtimeForms[math.MaxUint8-op].base
	}
	return op
}

// intJumpForm returns the run-time form of op, a comparison or its
// constant-operand form, for two ints and the jump after it.
func intJumpForm(op Op) (Op, bool) {
	switch {
	case isCompareOp(op):
		return OpLtIntJump - (op - OpLt), true
	case op >= OpLtConst && op <= OpGeConst:
		return OpLtConstIntJump - (op - OpLtConst), true
	}
	return 0, false
}

// RunsNext reports whether op is a run-time form that runs the instruction after
// it too. It has no place in code whose instructions have events.
func (op Op) RunsNext() bool { return op <= OpLtIntJump && op >= OpGeConstIntJump }
