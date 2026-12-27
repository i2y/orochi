package aotrt

import "github.com/i2y/orochi/internal/vm"

// The variables of a function that the functions inside it use too are in
// cells, which these functions share. The cell of a variable is the same as
// long as the code runs. What is in it can change whenever Python code runs:
// compiled code reads it each time.

// Cell is the cell of a variable.
type Cell = vm.AOTCell

// CellAt returns the cell in register i of f, the register of a variable of
// its code that is in a cell, after MakeCells.
func CellAt(f *Frame, i int) *Cell { return vm.AOTCellAt(f, i) }

// FreeCell returns the cell of the free variable i of the function fn
// (fn.__closure__[i]).
func FreeCell(fn *Function, i int) *Cell { return vm.AOTFreeCell(fn, i) }

// CellGet returns what is in c, or NULL when it is empty: the variable is
// unbound.
func CellGet(c *Cell) Value { return vm.AOTCellGet(c) }

// CellSet puts v into c, or empties it for NULL.
func CellSet(c *Cell, v Value) { vm.AOTCellSet(c, v) }

// ConstOf returns item i of co_consts of the code of fn, for frameless code
// that has its function object.
func ConstOf(fn *Function, i int) Value { return vm.AOTConstOf(fn, i) }

// AsFunction returns the function object of v, which is one: the value of a
// GlobalFunc.
func AsFunction(v Value) *Function { return vm.AOTAsFunction(v) }

// NewCell returns a new cell with v in it, or an empty one for NULL, for a
// variable of frameless code, whose record gets it (Rec.Cell).
func NewCell(v Value) *Cell { return vm.AOTNewCell(v) }

// CellObject returns c as an object, for the tuple of a closure, and for a
// register in which a comprehension puts a cell away. CellOf is the cell again.
func CellObject(c *Cell) Value { return vm.AOTCellObject(c) }
func CellOf(v Value) *Cell     { return vm.AOTCellOf(v) }

// PutCell puts c into register i of f, that of a variable that is in a cell: the
// variable of a comprehension has a cell of its own.
func PutCell(f *Frame, i int, c *Cell) { vm.AOTPutCell(f, i, c) }

// NewFunction makes the function of the code object code as a MAKE_FUNCTION in
// the function fn does, or returns nil when it has done nothing and only the
// interpreter can: the lookup of a name in the globals could run Python code.
// The attributes that the instruction sets follow.
func NewFunction(ts *Thread, fn *Function, code Value) *Function {
	return vm.AOTNewFunction(ts, fn, code)
}

// SetDefaults sets the tuple of the defaults of the new function fn,
// SetKwDefaults the dict of the keyword-only ones, SetAnnotations the
// annotations, SetClosure the tuple of its cells and SetAnnotate the function
// that computes the annotations.
func SetDefaults(fn *Function, v Value)    { vm.AOTSetDefaults(fn, v) }
func SetKwDefaults(fn *Function, v Value)  { vm.AOTSetKwDefaults(fn, v) }
func SetAnnotations(fn *Function, v Value) { vm.AOTSetAnnotations(fn, v) }
func SetClosure(fn *Function, v Value)     { vm.AOTSetClosure(fn, v) }
func SetAnnotate(fn *Function, v Value)    { vm.AOTSetAnnotate(fn, v) }

// FunctionValue returns fn as an object.
func FunctionValue(fn *Function) Value { return vm.AOTFunctionValue(fn) }

// CalleeWith is Callee for a frameless function f that a call of fn calls by
// its value: the closure that fn checked holds for a function with the same
// globals and builtins, and CalleeWith returns nil for one with others.
func CalleeWith(v Value, f *Func, fn *Function) *Function { return vm.AOTCalleeWith(v, f, fn) }

// FrameFunction returns the function whose code runs in the frame f.
func FrameFunction(f *Frame) *Function { return vm.AOTFrameFunction(f) }
