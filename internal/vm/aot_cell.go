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

// AOTNewCell returns a new cell with v in it, or an empty one for NULL.
func AOTNewCell(v Value) *AOTCell { return asCell(PyCell_New(v)) }

// AOTPutCell puts c into register i of frame, that of a cell variable.
func AOTPutCell(frame *AOTFrame, i int, c *AOTCell) { frame.localsplus[i] = valueOf(c) }

// AOTCellOf returns the cell v.
func AOTCellOf(v Value) *AOTCell { return asCell(v) }

// AOTCellObject returns c as an object.
func AOTCellObject(c *AOTCell) Value { return valueOf(c) }

// AOTNewFunction is the MAKE_FUNCTION of the code object code in a call of fn:
// a new function with the globals of fn, or nil, with no exception set, where
// only the interpreter can make it.
func AOTNewFunction(ts *ThreadState, fn *PyFunctionObject, code Value) *PyFunctionObject {
	globals := fn.funcGlobals
	if !PyDict_CheckExact(globals.value()) || !DK_IS_UNICODE(globals.maKeys) {
		return nil
	}
	made := PyFunction_New(ts, code, globals)
	if made.IsNULL() {
		PyErr_Clear(ts)
		return nil
	}
	f := asFunction(made)
	if f.funcBuiltins != fn.funcBuiltins {
		// Without __builtins__ in the globals they are those of the frame,
		// which frameless code has not.
		var builtins Value
		if PyDict_GetItemRef(ts, globals.value(), _Py_ID.__builtins__.value(), &builtins) == 0 {
			f.funcBuiltins = fn.funcBuiltins
		}
	}
	return f
}

// AOTFunctionValue returns f as an object.
func AOTFunctionValue(f *PyFunctionObject) Value { return valueOf(f) }

// The attributes that MAKE_FUNCTION gives a new function: a tuple of defaults,
// a dict of keyword-only defaults, the annotations, a tuple of cells and the
// function that computes the annotations.
func AOTSetDefaults(f *PyFunctionObject, v Value)    { f.funcDefaults = asTuple(v) }
func AOTSetKwDefaults(f *PyFunctionObject, v Value)  { f.funcKwdefaults = asDict(v) }
func AOTSetAnnotations(f *PyFunctionObject, v Value) { f.setAnnotations(v) }
func AOTSetClosure(f *PyFunctionObject, v Value)     { f.funcClosure = asTuple(v) }
func AOTSetAnnotate(f *PyFunctionObject, v Value)    { f.setAnnotate(v) }

// AOTCalleeWith is AOTCallee for frameless code, whose names the caller, a
// call of fn, has checked in its own globals: the function has to have them
// too.
func AOTCalleeWith(v Value, f *AOTFunc, fn *PyFunctionObject) *PyFunctionObject {
	callee := AOTCallee(v, f)
	if callee == nil || callee.funcGlobals != fn.funcGlobals || callee.funcBuiltins != fn.funcBuiltins {
		return nil
	}
	return callee
}

// AOTFrameFunction returns the function whose code runs in frame.
func AOTFrameFunction(frame *AOTFrame) *PyFunctionObject {
	return cast[PyFunctionObject](frame.fFuncobj)
}
