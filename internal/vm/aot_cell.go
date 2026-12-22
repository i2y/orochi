package vm

// The cells of the variables that the functions inside a function use too, for
// compiled code; see aotrt.Cell.
//
// orochi: none of this is CPython's.

// AOTCell is a cell.
type AOTCell = PyCellObject

// AOTCellAt returns the cell in register i of frame, that of a cell variable
// or of a free variable of its code.
func AOTCellAt(frame *AOTFrame, i int) *AOTCell { return asCell(frame.localsplus[i]) }

// AOTFreeCell returns the cell of the free variable i of fn.
func AOTFreeCell(fn *PyFunctionObject, i int) *AOTCell { return asCell(fn.funcClosure.ObItem[i]) }

// AOTCellGet returns what is in c, or NULL when it is empty.
func AOTCellGet(c *AOTCell) Value { return PyCell_GetRef(c) }

// AOTCellSet puts v into c, or empties it for NULL.
func AOTCellSet(c *AOTCell, v Value) { PyCell_SET(c, v) }

// AOTConstOf returns item i of co_consts of the code of fn.
func AOTConstOf(fn *PyFunctionObject, i int) Value { return fn.funcCode.coConsts.ObItem[i] }

// AOTAsFunction returns the function v, which is one.
func AOTAsFunction(v Value) *PyFunctionObject { return asFunction(v) }
