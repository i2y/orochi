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
