// Translates Objects/sliceobject.c of CPython 3.15.3: slice and the
// Ellipsis singleton.

package vm

import (
	"math"
	"unsafe"
)

// ellipsis_new is EllipsisType(), which returns the singleton.
func ellipsis_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	if len(args.ObItem) != 0 || (kwargs != nil && PyDict_GET_SIZE(kwargs) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "EllipsisType takes no arguments")
		return NULL
	}
	return Py_Ellipsis
}

// ellipsis_repr is repr(Ellipsis).
func ellipsis_repr(ts *ThreadState, op Value) Value { return PyUnicode_FromString("Ellipsis") }

// ellipsis_reduce is Ellipsis.__reduce__().
func ellipsis_reduce(ts *ThreadState, op Value) Value { return PyUnicode_FromString("Ellipsis") }

// PyEllipsis_Type is the type of Ellipsis.
var PyEllipsis_Type TypeObject

// _Py_EllipsisObject is Ellipsis.
var _Py_EllipsisObject = Object{}

// Py_Ellipsis is Ellipsis.
var Py_Ellipsis = Value{O: &_Py_EllipsisObject}

// PySliceObject is a slice: start, stop and step are Python objects with
// None indicating no index is present.
type PySliceObject struct {
	Object
	start, stop, step Value // not NULL
}

// PySlice_Type is slice.
var PySlice_Type TypeObject

// PySlice_Check reports whether v is a slice.
func PySlice_Check(v Value) bool { return Py_IS_TYPE(v, &PySlice_Type) }

// asSlice returns the slice v refers to.
func asSlice(v Value) *PySliceObject { return cast[PySliceObject](v.O) }

// _PyBuildSlice_Consume2 returns a slice of start, stop and step.
func _PyBuildSlice_Consume2(start, stop, step Value) Value {
	return valueOf(&PySliceObject{Object: Object{ObType: &PySlice_Type}, start: start, stop: stop, step: step})
}

// PySlice_New returns slice(start, stop, step); NULL means None.
func PySlice_New(start, stop, step Value) Value {
	if step.IsNULL() {
		step = Py_None
	}
	if start.IsNULL() {
		start = Py_None
	}
	if stop.IsNULL() {
		stop = Py_None
	}
	return _PyBuildSlice_Consume2(start, stop, step)
}

// _PyBuildSlice_ConsumeRefs returns slice(start, stop).
func _PyBuildSlice_ConsumeRefs(start, stop Value) Value {
	return _PyBuildSlice_Consume2(start, stop, Py_None)
}

// _PySlice_FromIndices returns slice(istart, istop).
func _PySlice_FromIndices(istart, istop int) Value {
	return PySlice_New(MakeInt(int64(istart)), MakeInt(int64(istop)), NULL)
}

// PySlice_Unpack extracts the start, stop and step of the slice r as
// indices, clipping them to the int range; it returns -1 with an exception
// set on error.
func PySlice_Unpack(ts *ThreadState, _r Value, start, stop, step *int) int {
	r := asSlice(_r)
	// this is harder to get right than you might think
	if Is(r.step, Py_None) {
		*step = 1
	} else {
		if !_PyEval_SliceIndex(ts, r.step, step) {
			return -1
		}
		if *step == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "slice step cannot be zero")
			return -1
		}
		// Here *step might be -PY_SSIZE_T_MAX-1; in this case we replace
		// it with -PY_SSIZE_T_MAX. This doesn't affect the semantics, and
		// it guards against later undefined behaviour resulting from code
		// that does "step = -step" as part of a slice reversal.
		if *step < -math.MaxInt {
			*step = -math.MaxInt
		}
	}
	if Is(r.start, Py_None) {
		if *step < 0 {
			*start = math.MaxInt
		} else {
			*start = 0
		}
	} else if !_PyEval_SliceIndex(ts, r.start, start) {
		return -1
	}
	if Is(r.stop, Py_None) {
		if *step < 0 {
			*stop = math.MinInt
		} else {
			*stop = math.MaxInt
		}
	} else if !_PyEval_SliceIndex(ts, r.stop, stop) {
		return -1
	}
	return 0
}

// PySlice_AdjustIndices adjusts start and stop to a sequence of length
// length and returns the length of the slice.
func PySlice_AdjustIndices(length int, start, stop *int, step int) int {
	// this is harder to get right than you might think
	if *start < 0 {
		*start += length
		if *start < 0 {
			if step < 0 {
				*start = -1
			} else {
				*start = 0
			}
		}
	} else if *start >= length {
		if step < 0 {
			*start = length - 1
		} else {
			*start = length
		}
	}
	if *stop < 0 {
		*stop += length
		if *stop < 0 {
			if step < 0 {
				*stop = -1
			} else {
				*stop = 0
			}
		}
	} else if *stop >= length {
		if step < 0 {
			*stop = length - 1
		} else {
			*stop = length
		}
	}
	if step < 0 {
		if *stop < *start {
			return (*start-*stop-1)/(-step) + 1
		}
	} else {
		if *start < *stop {
			return (*stop-*start-1)/step + 1
		}
	}
	return 0
}

// PySlice_GetIndicesEx is PySlice_Unpack and PySlice_AdjustIndices.
func PySlice_GetIndicesEx(ts *ThreadState, r Value, length int, start, stop, step, slicelength *int) int {
	if PySlice_Unpack(ts, r, start, stop, step) < 0 {
		return -1
	}
	*slicelength = PySlice_AdjustIndices(length, start, stop, *step)
	return 0
}

// slice_new is slice(stop) and slice(start, stop[, step]).
func slice_new(ts *ThreadState, t *TypeObject, args *TupleObject, kw *DictObject) Value {
	var start, stop, step Value
	if !_PyArg_NoKeywords(ts, "slice", kw) {
		return NULL
	}
	if !PyArg_UnpackTuple(ts, args, "slice", 1, 3, &start, &stop, &step) {
		return NULL
	}
	// This swapping of stop and start is to maintain similarity with
	// range().
	if stop.IsNULL() {
		stop = start
		start = NULL
	}
	return PySlice_New(start, stop, step)
}

// slice_repr is repr(slice).
func slice_repr(ts *ThreadState, op Value) Value {
	if _Py_CheckVisit(ts) {
		return NULL
	}
	r := asSlice(op)
	return PyUnicode_FromFormat(ts, "slice(%R, %R, %R)", r.start, r.stop, r.step)
}

// evaluate_slice_index converts a slice argument to a PyLong, and raises
// TypeError with a suitable message on failure.
func evaluate_slice_index(ts *ThreadState, v Value) Value {
	if _PyIndex_Check(v) {
		return PyNumber_Index(ts, v)
	}
	PyErr_SetString(ts, PyExc_TypeError, "slice indices must be integers or None or have an __index__ method")
	return NULL
}

// _PySlice_GetLongIndices computes slice indices given a slice and length.
// Return -1 on failure. Used by slice.indices and rangeobject slicing.
// Assumes that `len` is a nonnegative instance of PyLong.
func _PySlice_GetLongIndices(ts *ThreadState, self *PySliceObject, length Value, startPtr, stopPtr, stepPtr *Value) int {
	var start, stop, step, upper, lower Value
	var stepIsNegative bool
	fail := func() int {
		*startPtr, *stopPtr, *stepPtr = NULL, NULL, NULL
		return -1
	}
	// Convert step to an integer; raise for zero step.
	if Is(self.step, Py_None) {
		step = MakeInt(1)
		stepIsNegative = false
	} else {
		step = evaluate_slice_index(ts, self.step)
		if step.IsNULL() {
			return fail()
		}
		stepSign := longSign(step)
		if stepSign == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "slice step cannot be zero")
			return fail()
		}
		stepIsNegative = stepSign < 0
	}
	// Find lower and upper bounds for start and stop.
	if stepIsNegative {
		lower = MakeInt(-1)
		upper = PyNumber_Add(ts, length, lower)
		if upper.IsNULL() {
			return fail()
		}
	} else {
		lower = MakeInt(0)
		upper = length
	}
	// Compute start, then stop.
	bound := func(v Value, none Value) Value {
		if Is(v, Py_None) {
			return none
		}
		x := evaluate_slice_index(ts, v)
		if x.IsNULL() {
			return NULL
		}
		if _PyLong_IsNegative(x) {
			// x += length
			x = PyNumber_Add(ts, x, length)
			if x.IsNULL() {
				return NULL
			}
			cmp := PyObject_RichCompareBool(ts, x, lower, Py_LT)
			if cmp < 0 {
				return NULL
			}
			if cmp != 0 {
				x = lower
			}
		} else {
			cmp := PyObject_RichCompareBool(ts, x, upper, Py_GT)
			if cmp < 0 {
				return NULL
			}
			if cmp != 0 {
				x = upper
			}
		}
		return x
	}
	if stepIsNegative {
		start = bound(self.start, upper)
	} else {
		start = bound(self.start, lower)
	}
	if start.IsNULL() {
		return fail()
	}
	if stepIsNegative {
		stop = bound(self.stop, lower)
	} else {
		stop = bound(self.stop, upper)
	}
	if stop.IsNULL() {
		return fail()
	}
	*startPtr, *stopPtr, *stepPtr = start, stop, step
	return 0
}

// longSign returns the sign of the int v.
func longSign(v Value) int {
	small, b := longValue(v)
	if b != nil {
		return b.Sign()
	}
	switch {
	case small < 0:
		return -1
	case small > 0:
		return 1
	}
	return 0
}

// slice_indices is slice.indices(len).
func slice_indices(ts *ThreadState, op, len Value) Value {
	self := asSlice(op)
	// Convert length to an integer if necessary; raise for negative
	// length.
	length := PyNumber_Index(ts, len)
	if length.IsNULL() {
		return NULL
	}
	if _PyLong_IsNegative(length) {
		PyErr_SetString(ts, PyExc_ValueError, "length should not be negative")
		return NULL
	}
	var start, stop, step Value
	if _PySlice_GetLongIndices(ts, self, length, &start, &stop, &step) == -1 {
		return NULL
	}
	return PyTuple_Pack(start, stop, step)
}

// slice_reduce is slice.__reduce__().
func slice_reduce(ts *ThreadState, op Value) Value {
	self := asSlice(op)
	return PyTuple_Pack(typeValue(Py_TYPE(op)), PyTuple_Pack(self.start, self.stop, self.step))
}

// slice_richcompare compares slices as tuples of their start, stop and
// step.
func slice_richcompare(ts *ThreadState, v, w Value, op int) Value {
	if !PySlice_Check(v) || !PySlice_Check(w) {
		return Py_NotImplemented
	}
	if Is(v, w) {
		// XXX Do we really need this shortcut? There's a unit test for
		// it, but is that fair?
		switch op {
		case Py_EQ, Py_LE, Py_GE:
			return Py_True
		}
		return Py_False
	}
	a, b := asSlice(v), asSlice(w)
	t1 := PyTuple_Pack(a.start, a.stop, a.step)
	t2 := PyTuple_Pack(b.start, b.stop, b.step)
	return PyObject_RichCompare(ts, t1, t2, op)
}

// slice_hash is hash(slice), computed as tuplehash() computes it.
func slice_hash(ts *ThreadState, op Value) Py_hash_t {
	if _Py_CheckVisit(ts) {
		return -1
	}
	v := asSlice(op)
	// orochi: a slice can hold a slice, and so on, as a tuple (tuple_hash).
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return -1
	}
	defer _Py_LeaveRecursiveCall(ts)
	acc := uint64(_PyTuple_HASH_XXPRIME_5)
	for _, com := range [3]Value{v.start, v.stop, v.step} {
		lane := uint64(PyObject_Hash(ts, com))
		if lane == ^uint64(0) {
			return -1
		}
		acc += lane * _PyTuple_HASH_XXPRIME_2
		acc = acc<<31 | acc>>33 // Rotate left 31 bits
		acc *= _PyTuple_HASH_XXPRIME_1
	}
	if acc == ^uint64(0) {
		return 1546275796
	}
	return Py_hash_t(acc)
}

func init() {
	PyEllipsis_Type = TypeObject{
		TpName:     "ellipsis",
		TpRepr:     ellipsis_repr,
		TpGetattro: PyObject_GenericGetAttr,
		TpFlags:    Py_TPFLAGS_DEFAULT,
		TpDoc:      "ellipsis()\n--\n\nThe type of the Ellipsis singleton.",
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(ellipsis_reduce), MlFlags: METH_NOARGS},
		},
		TpNew:  ellipsis_new,
		layout: layoutOf[Object](0),
	}
	_Py_EllipsisObject.ObType = &PyEllipsis_Type

	PySlice_Type = TypeObject{
		TpName:        "slice",
		TpBasicsize:   int(unsafe.Sizeof(uintptr(0))) * 5,
		TpRepr:        slice_repr,
		TpHash:        slice_hash,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpDoc:         "slice(stop)\nslice(start, stop[, step])\n\nCreate a slice object.\n\nThis is used for extended slicing (e.g. a[0:10:2]).",
		TpRichcompare: slice_richcompare,
		TpMethods: []PyMethodDef{
			{MlName: "indices", MlMeth: methO(slice_indices), MlFlags: METH_O,
				MlDoc: "S.indices(len) -> (start, stop, stride)\n\nAssuming a sequence of length len, calculate the start and stop\nindices, and the stride length of the extended slice described by\nS. Out of bounds indices are clipped in a manner consistent with the\nhandling of normal slices."},
			{MlName: "__reduce__", MlMeth: methNoargs(slice_reduce), MlFlags: METH_NOARGS, MlDoc: "Return state information for pickling."},
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "slices are generic over the types of their start, end, and step values"},
		},
		TpMembers: []PyMemberDef{
			readonlyMember(objectMember[PySliceObject]("start", func(s *PySliceObject) *Value { return &s.start }, "")),
			readonlyMember(objectMember[PySliceObject]("stop", func(s *PySliceObject) *Value { return &s.stop }, "")),
			readonlyMember(objectMember[PySliceObject]("step", func(s *PySliceObject) *Value { return &s.step }, "")),
		},
		TpNew:  slice_new,
		layout: layoutOf[PySliceObject](0),
	}
	registerStaticType(&PyEllipsis_Type)
	registerStaticType(&PySlice_Type)
}

// readonlyMember returns m read-only (Py_READONLY).
func readonlyMember(m PyMemberDef) PyMemberDef {
	m.Flags |= Py_READONLY
	m.ReadOnly = true
	m.Set = nil
	return m
}

// binarySlice returns container[start:stop] for an exact str, tuple or bytes,
// or NULL for another object.
func binarySlice(container Value, start, stop int) Value {
	switch Py_TYPE(container) {
	case &PyUnicode_Type:
		s := asStr(container)
		n := PySlice_AdjustIndices(PyUnicode_GET_LENGTH(s), &start, &stop, 1)
		return unicode_slice(s, start, n)
	case &PyTuple_Type:
		PySlice_AdjustIndices(len(asTuple(container).ObItem), &start, &stop, 1)
		return tuple_slice(asTuple(container), start, stop)
	case &PyBytes_Type:
		n := PySlice_AdjustIndices(PyBytes_GET_SIZE(container), &start, &stop, 1)
		return bytes_slice(container, start, n)
	}
	return NULL
}
