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

	// An adaptive positional call of one exact Python function whose code
	// binds its arguments directly.
	OpCallPySimple

	// An adaptive positional call of the exact len builtin.
	OpCallLen

	// The load of an attribute that instances of one class hold in their
	// shape storage (LOAD_ATTR_INSTANCE_VALUE).
	OpLoadAttrInstance

	runtimeFormsEnd
)

// runtimeForms holds the run-time forms by their distance from the last value
// of an Op.
var runtimeForms = [math.MaxUint8 - int(runtimeFormsEnd)]struct {
	base Op
	name string
}{
	math.MaxUint8 - OpCallNative:   {OpCall, "CallNative"},
	math.MaxUint8 - OpCallPySimple: {OpCall, "CallPySimple"},
	math.MaxUint8 - OpCallLen:      {OpCall, "CallLen"},

	math.MaxUint8 - OpLoadAttrInstance: {OpLoadAttr, "LoadAttrInstance"},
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
