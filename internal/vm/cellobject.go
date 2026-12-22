// Translates Objects/cellobject.c of CPython 3.15.3: the cells that hold
// the variables of a function that inner functions use.

package vm

// PyCellObject is a cell.
type PyCellObject struct {
	Object
	obRef Value // content of the cell or NULL when empty
}

// PyCell_Type is the type of cells.
var PyCell_Type TypeObject

// PyCell_Check reports whether op is a cell.
func PyCell_Check(op Value) bool { return Py_IS_TYPE(op, &PyCell_Type) }

// asCell returns the cell op refers to.
func asCell(op Value) *PyCellObject { return cast[PyCellObject](op.O) }

// PyCell_New returns a cell holding obj (NULL: empty).
func PyCell_New(obj Value) Value {
	return valueOf(&PyCellObject{Object: Object{ObType: &PyCell_Type}, obRef: obj})
}

// cell_new is cell([contents]).
func cell_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var obj Value
	if !_PyArg_NoKeywords(ts, "cell", kwargs) {
		return NULL
	}
	// min = 0: we allow the cell to be empty
	if !PyArg_UnpackTuple(ts, args, "cell", 0, 1, &obj) {
		return NULL
	}
	return PyCell_New(obj)
}

// PyCell_GET returns the content of the cell op, or NULL.
func PyCell_GET(op *PyCellObject) Value { return op.obRef }

// PyCell_SET sets the content of the cell op.
func PyCell_SET(op *PyCellObject, v Value) { op.obRef = v }

// PyCell_Get returns the content of the cell op, or NULL.
func PyCell_Get(ts *ThreadState, op Value) Value {
	if !PyCell_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return asCell(op).obRef
}

// PyCell_Set sets the content of the cell op (NULL: empties it).
func PyCell_Set(ts *ThreadState, op, value Value) int {
	if !PyCell_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	asCell(op).obRef = value
	return 0
}

// cell_compare_impl compares the contents a and b; an empty cell comes
// before anything else.
func cell_compare_impl(ts *ThreadState, a, b Value, op int) Value {
	if !a.IsNULL() && !b.IsNULL() {
		return PyObject_RichCompare(ts, a, b, op)
	}
	return Py_RETURN_RICHCOMPARE(b2i(b.IsNULL()), b2i(a.IsNULL()), op)
}

// cell_richcompare compares cells by contents.
func cell_richcompare(ts *ThreadState, a, b Value, op int) Value {
	// both arguments should be instances of PyCellObject
	if !PyCell_Check(a) || !PyCell_Check(b) {
		return Py_NotImplemented
	}
	// compare cells by contents; empty cells come before anything else
	return cell_compare_impl(ts, asCell(a).obRef, asCell(b).obRef, op)
}

// cell_repr is repr(cell).
func cell_repr(ts *ThreadState, self Value) Value {
	ref := asCell(self).obRef
	if ref.IsNULL() {
		return PyUnicode_FromFormat(ts, "<cell at %p: empty>", self)
	}
	return PyUnicode_FromFormat(ts, "<cell at %p: %.80s object at %p>", self, Py_TYPE(ref).TpName, ref)
}

// cell_get_contents is cell.cell_contents.
func cell_get_contents(ts *ThreadState, self Value, closure any) Value {
	res := asCell(self).obRef
	if res.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError, "Cell is empty")
		return NULL
	}
	return res
}

// cell_set_contents sets (or, with NULL, deletes) cell.cell_contents.
func cell_set_contents(ts *ThreadState, self, obj Value, closure any) int {
	asCell(self).obRef = obj
	// orochi: compiled code knows the class of super() from the cell
	// __class__ (aotEnv.super).
	aotChanged(ts)
	return 0
}

func init() {
	PyCell_Type = TypeObject{
		TpName:        "cell",
		TpBasicsize:   24,
		TpRepr:        cell_repr,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpDoc:         "cell([contents])\n--\n\nCreate a new cell object.\n\n  contents\n    the contents of the cell. If not specified, the cell will be empty,\n    and further attempts to access its cell_contents attribute will\n    raise a ValueError.",
		TpRichcompare: cell_richcompare,
		TpGetset: []PyGetSetDef{
			{Name: "cell_contents", Get: cell_get_contents, Set: cell_set_contents},
		},
		TpNew:  cell_new,
		layout: layoutOf[PyCellObject](0),
	}
	registerStaticType(&PyCell_Type)
}

// PyCell_GetRef returns the contents of the cell cell, or NULL when it is
// empty.
func PyCell_GetRef(cell *PyCellObject) Value { return cell.obRef }
