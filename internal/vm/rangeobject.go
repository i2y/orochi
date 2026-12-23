// Translates Objects/rangeobject.c of CPython 3.15.3: range,
// range_iterator and longrange_iterator.
//
// orochi: the freelists of ranges and range iterators and the deallocators
// are gone (Go's collector frees objects). C's long is int64 here (LONG_MAX
// is math.MaxInt64) and unsigned long is uint64, so the iterators take the
// fast path for the same ranges as CPython on a 64-bit Unix.

package vm

import "math"

/* Support objects whose length is > PY_SSIZE_T_MAX.

   This could be sped up for small PyLongs if they fit in a Py_ssize_t.
   This only matters on Win64.  Though we could use long long which
   would presumably help perf.
*/

// rangeobject is a range.
type rangeobject struct {
	Object
	start  Value
	stop   Value
	step   Value
	length Value
}

// PyRange_Type is range.
var PyRange_Type TypeObject

// PyRange_Check reports whether op is a range (Include/rangeobject.h).
func PyRange_Check(op Value) bool { return Py_IS_TYPE(op, &PyRange_Type) }

// asRange returns the rangeobject op refers to.
func asRange(op Value) *rangeobject { return cast[rangeobject](op.O) }

// Helper function for validating step.  Always returns a new reference or
// NULL on error.
func validate_step(ts *ThreadState, step Value) Value {
	/* No step specified, use a step of 1. */
	if step.IsNULL() {
		return PyLong_FromLong(1)
	}

	step = PyNumber_Index(ts, step)
	if !step.IsNULL() && _PyLong_IsZero(step) {
		PyErr_SetString(ts, PyExc_ValueError, "range() arg 3 must not be zero")
		step = NULL
	}

	return step
}

// make_range_object returns a range of the type typ with the fields start,
// stop and step, which are ints.
func make_range_object(ts *ThreadState, typ *TypeObject, start, stop, step Value) *rangeobject {
	length := compute_range_length(ts, start, stop, step)
	if length.IsNULL() {
		return nil
	}
	obj := &rangeobject{Object: Object{ObType: typ}}
	obj.start = start
	obj.stop = stop
	obj.step = step
	obj.length = length
	return obj
}

// XXX(nnorwitz): should we error check if the user passes any empty ranges?
//
//	range(-10)
//	range(0, -5)
//	range(0, 5, -1)
func range_from_array(ts *ThreadState, typ *TypeObject, args []Value) Value {
	var start, stop, step Value

	switch numArgs := len(args); numArgs {
	case 3:
		step = args[2]
		fallthrough
	case 2:
		/* Convert borrowed refs to owned refs */
		start = PyNumber_Index(ts, args[0])
		if start.IsNULL() {
			return NULL
		}
		stop = PyNumber_Index(ts, args[1])
		if stop.IsNULL() {
			return NULL
		}
		step = validate_step(ts, step) /* Caution, this can clear exceptions */
		if step.IsNULL() {
			return NULL
		}
	case 1:
		stop = PyNumber_Index(ts, args[0])
		if stop.IsNULL() {
			return NULL
		}
		start = _PyLong_GetZero()
		step = _PyLong_GetOne()
	case 0:
		PyErr_SetString(ts, PyExc_TypeError, "range expected at least 1 argument, got 0")
		return NULL
	default:
		PyErr_Format(ts, PyExc_TypeError, "range expected at most 3 arguments, got %zd", numArgs)
		return NULL
	}
	obj := make_range_object(ts, typ, start, stop, step)
	if obj != nil {
		return valueOf(obj)
	}

	/* Failed to create object, release attributes */
	return NULL
}

// range_new is range.__new__.
func range_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kw *DictObject) Value {
	if !_PyArg_NoKeywords(ts, "range", kw) {
		return NULL
	}

	return range_from_array(ts, typ, args.ObItem)
}

// range_vectorcall is range(...).
func range_vectorcall(ts *ThreadState, rangetype Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if !_PyArg_NoKwnames(ts, "range", kwnames) {
		return NULL
	}
	return range_from_array(ts, asType(rangetype), args[:nargs])
}

const range_doc = "range(stop) -> range object\n" +
	"range(start, stop[, step]) -> range object\n" +
	"\n" +
	"Return an object that produces a sequence of integers from start (inclusive)\n" +
	"to stop (exclusive) by step.  range(i, j) produces i, i+1, i+2, ..., j-1.\n" +
	"start defaults to 0, and stop is omitted!  range(4) produces 0, 1, 2, 3.\n" +
	"These are exactly the valid indices for a list of 4 elements.\n" +
	"When step is given, it specifies the increment (or decrement)."

/* Return the length as a long, -2 for an overflow and -1 for any other type of error
 *
 * In case of an overflow no error is set
 */
func compute_range_length_long(ts *ThreadState, start, stop, step Value) int64 {
	long_start, overflow := PyLong_AsLongAndOverflow(start)
	if overflow != 0 {
		return -2
	}
	if long_start == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	long_stop, overflow := PyLong_AsLongAndOverflow(stop)
	if overflow != 0 {
		return -2
	}
	if long_stop == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	long_step, overflow := PyLong_AsLongAndOverflow(step)
	if overflow != 0 {
		return -2
	}
	if long_step == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}

	ulen := get_len_of_range(long_start, long_stop, long_step)
	if ulen > uint64(math.MaxInt64) {
		/* length too large for a long */
		return -2
	} else {
		return int64(ulen)
	}
}

/* Return number of items in range (lo, hi, step) as a PyLong object,
 * when arguments are PyLong objects.  Arguments MUST return 1 with
 * PyLong_Check().  Return NULL when there is an error.
 */
func compute_range_length(ts *ThreadState, start, stop, step Value) Value {
	/* -------------------------------------------------------------
	   Algorithm is equal to that of get_len_of_range(), but it operates
	   on PyObjects (which are assumed to be PyLong objects).
	   ---------------------------------------------------------------*/
	var lo, hi Value

	zero := _PyLong_GetZero() // borrowed reference
	one := _PyLong_GetOne()   // borrowed reference

	/* fast path when all arguments fit into a long integer */
	length := compute_range_length_long(ts, start, stop, step)
	if length >= 0 {
		return PyLong_FromLong(length)
	} else if length == -1 {
		/* unexpected error from compute_range_length_long, we propagate to the caller */
		return NULL
	}

	cmp_result := PyObject_RichCompareBool(ts, step, zero, Py_GT)
	if cmp_result == -1 {
		return NULL
	}

	if cmp_result == 1 {
		lo = start
		hi = stop
	} else {
		lo = stop
		hi = start
		step = PyNumber_Negative(ts, step)
		if step.IsNULL() {
			return NULL
		}
	}

	/* if (lo >= hi), return length of 0. */
	cmp_result = PyObject_RichCompareBool(ts, lo, hi, Py_GE)
	if cmp_result != 0 {
		if cmp_result < 0 {
			return NULL
		}
		return zero
	}

	tmp1 := PyNumber_Subtract(ts, hi, lo)
	if tmp1.IsNULL() {
		return NULL
	}

	diff := PyNumber_Subtract(ts, tmp1, one)
	if diff.IsNULL() {
		return NULL
	}

	tmp2 := PyNumber_FloorDivide(ts, diff, step)
	if tmp2.IsNULL() {
		return NULL
	}

	return PyNumber_Add(ts, tmp2, one)
}

// range_length is len(range).
func range_length(ts *ThreadState, op Value) int {
	r := asRange(op)
	return PyLong_AsSsize_t(ts, r.length)
}

// compute_item returns r.start + i*r.step.
func compute_item(ts *ThreadState, r *rangeobject, i Value) Value {
	var result Value
	/* PyLong equivalent to:
	 *    return r->start + (i * r->step)
	 */
	// orochi: Is compares an inline int by its value, as C's == compares
	// the cached small int 1.
	if Is(r.step, _PyLong_GetOne()) {
		result = PyNumber_Add(ts, r.start, i)
	} else {
		incr := PyNumber_Multiply(ts, i, r.step)
		if incr.IsNULL() {
			return NULL
		}
		result = PyNumber_Add(ts, r.start, incr)
	}
	return result
}

// compute_range_item returns r[arg] for the int arg.
func compute_range_item(ts *ThreadState, r *rangeobject, arg Value) Value {
	zero := _PyLong_GetZero() // borrowed reference
	var i Value

	/* PyLong equivalent to:
	 *   if (arg < 0) {
	 *     i = r->length + arg
	 *   } else {
	 *     i = arg
	 *   }
	 */
	cmp_result := PyObject_RichCompareBool(ts, arg, zero, Py_LT)
	if cmp_result == -1 {
		return NULL
	}
	if cmp_result == 1 {
		i = PyNumber_Add(ts, r.length, arg)
		if i.IsNULL() {
			return NULL
		}
	} else {
		i = arg
	}

	/* PyLong equivalent to:
	 *   if (i < 0 || i >= r->length) {
	 *     <report index out of bounds>
	 *   }
	 */
	cmp_result = PyObject_RichCompareBool(ts, i, zero, Py_LT)
	if cmp_result == 0 {
		cmp_result = PyObject_RichCompareBool(ts, i, r.length, Py_GE)
	}
	if cmp_result == -1 {
		return NULL
	}
	if cmp_result == 1 {
		PyErr_SetString(ts, PyExc_IndexError, "range object index out of range")
		return NULL
	}

	return compute_item(ts, r, i)
}

// range_item is the range's sq_item.
func range_item(ts *ThreadState, op Value, i int) Value {
	r := asRange(op)
	arg := PyLong_FromSsize_t(i)
	return compute_range_item(ts, r, arg)
}

// compute_slice returns r[_slice] for the slice _slice.
func compute_slice(ts *ThreadState, r *rangeobject, _slice Value) Value {
	slice := asSlice(_slice)
	var start, stop, step Value

	error := _PySlice_GetLongIndices(ts, slice, r.length, &start, &stop, &step)
	if error == -1 {
		return NULL
	}

	substep := PyNumber_Multiply(ts, r.step, step)
	if substep.IsNULL() {
		return NULL
	}

	substart := compute_item(ts, r, start)
	if substart.IsNULL() {
		return NULL
	}

	substop := compute_item(ts, r, stop)
	if substop.IsNULL() {
		return NULL
	}

	result := make_range_object(ts, Py_TYPE(valueOf(r)), substart, substop, substep)
	if result != nil {
		return valueOf(result)
	}
	return NULL
}

/* Assumes (PyLong_CheckExact(ob) || PyBool_Check(ob)) */
func range_contains_long(ts *ThreadState, r *rangeobject, ob Value) int {
	zero := _PyLong_GetZero() // borrowed reference
	var cmp2, cmp3 int

	/* Check if the value can possibly be in the range. */

	cmp1 := PyObject_RichCompareBool(ts, r.step, zero, Py_GT)
	if cmp1 == -1 {
		return -1
	}
	if cmp1 == 1 { /* positive steps: start <= ob < stop */
		cmp2 = PyObject_RichCompareBool(ts, r.start, ob, Py_LE)
		cmp3 = PyObject_RichCompareBool(ts, ob, r.stop, Py_LT)
	} else { /* negative steps: stop < ob <= start */
		cmp2 = PyObject_RichCompareBool(ts, ob, r.start, Py_LE)
		cmp3 = PyObject_RichCompareBool(ts, r.stop, ob, Py_LT)
	}

	if cmp2 == -1 || cmp3 == -1 { /* TypeError */
		return -1
	}
	if cmp2 == 0 || cmp3 == 0 { /* ob outside of range */
		return 0
	}

	/* Check that the stride does not invalidate ob's membership. */
	tmp1 := PyNumber_Subtract(ts, ob, r.start)
	if tmp1.IsNULL() {
		return -1
	}
	tmp2 := PyNumber_Remainder(ts, tmp1, r.step)
	if tmp2.IsNULL() {
		return -1
	}
	/* result = ((int(ob) - start) % step) == 0 */
	return PyObject_RichCompareBool(ts, tmp2, zero, Py_EQ)
}

// range_contains is the range's sq_contains.
func range_contains(ts *ThreadState, self, ob Value) int {
	r := asRange(self)
	if PyLong_CheckExact(ob) || PyBool_Check(ob) {
		return range_contains_long(ts, r, ob)
	}

	return _PySequence_IterSearch(ts, self, ob, PY_ITERSEARCH_CONTAINS)
}

// Compare two range objects.  Return 1 for equal, 0 for not equal
// and -1 on error.  The algorithm is roughly the C equivalent of
//
//	if r0 is r1:
//	    return True
//	if len(r0) != len(r1):
//	    return False
//	if not len(r0):
//	    return True
//	if r0.start != r1.start:
//	    return False
//	if len(r0) == 1:
//	    return True
//	return r0.step == r1.step
func range_equals(ts *ThreadState, r0, r1 *rangeobject) int {
	if r0 == r1 {
		return 1
	}
	cmp_result := PyObject_RichCompareBool(ts, r0.length, r1.length, Py_EQ)
	/* Return False or error to the caller. */
	if cmp_result != 1 {
		return cmp_result
	}
	cmp_result = PyObject_Not(ts, r0.length)
	/* Return True or error to the caller. */
	if cmp_result != 0 {
		return cmp_result
	}
	cmp_result = PyObject_RichCompareBool(ts, r0.start, r1.start, Py_EQ)
	/* Return False or error to the caller. */
	if cmp_result != 1 {
		return cmp_result
	}
	cmp_result = PyObject_RichCompareBool(ts, r0.length, _PyLong_GetOne(), Py_EQ)
	/* Return True or error to the caller. */
	if cmp_result != 0 {
		return cmp_result
	}
	return PyObject_RichCompareBool(ts, r0.step, r1.step, Py_EQ)
}

// range_richcompare is the range's tp_richcompare.
func range_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if !PyRange_Check(other) {
		return Py_NotImplemented
	}
	switch op {
	case Py_NE, Py_EQ:
		result := range_equals(ts, asRange(self), asRange(other))
		if result == -1 {
			return NULL
		}
		if op == Py_NE {
			result = b2i(result == 0)
		}
		if result != 0 {
			return Py_True
		} else {
			return Py_False
		}
	case Py_LE, Py_GE, Py_LT, Py_GT:
		return Py_NotImplemented
	default:
		PyErr_BadArgument(ts)
		return NULL
	}
}

// Hash function for range objects.  Rough C equivalent of
//
//	if not len(r):
//	    return hash((len(r), None, None))
//	if len(r) == 1:
//	    return hash((len(r), r.start, None))
//	return hash((len(r), r.start, r.step))
func range_hash(ts *ThreadState, op Value) Py_hash_t {
	r := asRange(op)

	t := PyTuple_New(3)
	t.ObItem[0] = r.length
	cmp_result := PyObject_Not(ts, r.length)
	if cmp_result == -1 {
		return -1
	}
	if cmp_result == 1 {
		t.ObItem[1] = Py_None
		t.ObItem[2] = Py_None
	} else {
		t.ObItem[1] = r.start
		cmp_result = PyObject_RichCompareBool(ts, r.length, _PyLong_GetOne(), Py_EQ)
		if cmp_result == -1 {
			return -1
		}
		if cmp_result == 1 {
			t.ObItem[2] = Py_None
		} else {
			t.ObItem[2] = r.step
		}
	}
	return PyObject_Hash(ts, t.value())
}

// range_count is range.count.
func range_count(ts *ThreadState, self, ob Value) Value {
	r := asRange(self)
	if PyLong_CheckExact(ob) || PyBool_Check(ob) {
		result := range_contains_long(ts, r, ob)
		if result == -1 {
			return NULL
		}
		return PyLong_FromLong(int64(result))
	} else {
		count := _PySequence_IterSearch(ts, self, ob, PY_ITERSEARCH_COUNT)
		if count == -1 {
			return NULL
		}
		return PyLong_FromSsize_t(count)
	}
}

// range_index is range.index.
func range_index(ts *ThreadState, self, ob Value) Value {
	r := asRange(self)

	if !PyLong_CheckExact(ob) && !PyBool_Check(ob) {
		index := _PySequence_IterSearch(ts, self, ob, PY_ITERSEARCH_INDEX)
		if index == -1 {
			return NULL
		}
		return PyLong_FromSsize_t(index)
	}

	contains := range_contains_long(ts, r, ob)
	if contains == -1 {
		return NULL
	}

	if contains != 0 {
		idx := PyNumber_Subtract(ts, ob, r.start)
		if idx.IsNULL() {
			return NULL
		}

		// orochi: see compute_item.
		if Is(r.step, _PyLong_GetOne()) {
			return idx
		}

		/* idx = (ob - r.start) // r.step */
		return PyNumber_FloorDivide(ts, idx, r.step)
	}

	/* object is not in the range */
	PyErr_SetString(ts, PyExc_ValueError, "range.index(x): x not in range")
	return NULL
}

// range_repr is repr(range).
func range_repr(ts *ThreadState, op Value) Value {
	r := asRange(op)

	/* Check for special case values for printing.  We don't always
	   need the step value.  We don't care about overflow. */
	istep := PyNumber_AsSsize_t(ts, r.step, nil)
	if istep == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	if istep == 1 {
		return PyUnicode_FromFormat(ts, "range(%R, %R)", r.start, r.stop)
	} else {
		return PyUnicode_FromFormat(ts, "range(%R, %R, %R)", r.start, r.stop, r.step)
	}
}

/* Pickling support */
func range_reduce(ts *ThreadState, op Value) Value {
	r := asRange(op)
	return PyTuple_Pack(typeValue(Py_TYPE(op)), PyTuple_Pack(r.start, r.stop, r.step))
}

// range_subscript is range[item].
func range_subscript(ts *ThreadState, op, item Value) Value {
	self := asRange(op)
	if _PyIndex_Check(item) {
		i := PyNumber_Index(ts, item)
		if i.IsNULL() {
			return NULL
		}
		return compute_range_item(ts, self, i)
	}
	if PySlice_Check(item) {
		return compute_slice(ts, self, item)
	}
	PyErr_Format(ts, PyExc_TypeError, "range indices must be integers or slices, not %.200s",
		Py_TYPE(item).TpName)
	return NULL
}

// range_bool is bool(range).
func range_bool(ts *ThreadState, op Value) int {
	self := asRange(op)
	return PyObject_IsTrue(ts, self.length)
}

const reverse_doc = "Return a reverse iterator."

const count_doc = "rangeobject.count(value) -> integer -- return number of occurrences of value"

const index_doc = "rangeobject.index(value) -> integer -- return index of value.\n" +
	"Raise ValueError if the value is not present."

/*********************** range Iterator **************************/

/* There are 2 types of iterators, one for C longs, the other for
   Python ints (ie, PyObjects).  This should make iteration fast
   in the normal case, but possible for any numeric value.
*/

// _PyRangeIterObject is a range_iterator (Include/internal/pycore_range.h).
type _PyRangeIterObject struct {
	Object
	start int64
	step  int64
	len   int64
	loop  bool // loopiter.go
}

// PyRangeIter_Type is range_iterator.
var PyRangeIter_Type TypeObject

// rangeiter_next returns the next int of the iterator. orochi: it checks
// the bounds of the Run (_PyIter_CheckBounds) once in 1024 ints, which
// count 1024 steps.
func rangeiter_next(ts *ThreadState, op Value) Value {
	r := cast[_PyRangeIterObject](op.O)
	if r.len > 0 {
		if r.len&1023 == 0 {
			if _PyIter_CheckBounds(ts, 1024) != 0 {
				return NULL
			}
			// Another thread may have taken ints during the check.
			if r.len <= 0 {
				return NULL
			}
		}
		result := r.start
		// orochi: Go's signed addition wraps, as C's does on the
		// platforms CPython supports.
		r.start = result + r.step
		r.len--
		return PyLong_FromLong(result)
	}
	return NULL
}

/*[clinic input]
@critical_section
range_iterator.__length_hint__
    self as r: self(type="_PyRangeIterObject *")

Private method returning an estimate of len(list(it)).
[clinic start generated code]*/

const range_iterator___length_hint____doc__ = "__length_hint__($self, /)\n" +
	"--\n" +
	"\n" +
	"Private method returning an estimate of len(list(it))."

// range_iterator___length_hint__ is the clinic wrapper of
// range_iterator___length_hint___impl.
func range_iterator___length_hint__(ts *ThreadState, self Value) Value {
	return range_iterator___length_hint___impl(ts, cast[_PyRangeIterObject](self.O))
}

func range_iterator___length_hint___impl(ts *ThreadState, r *_PyRangeIterObject) Value {
	return PyLong_FromLong(r.len)
}

/*[clinic input]
@critical_section
range_iterator.__reduce__
    self as r: self(type="_PyRangeIterObject *")

Return state information for pickling.
[clinic start generated code]*/

const range_iterator___reduce____doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return state information for pickling."

// range_iterator___reduce__ is the clinic wrapper of
// range_iterator___reduce___impl.
func range_iterator___reduce__(ts *ThreadState, self Value) Value {
	return range_iterator___reduce___impl(ts, cast[_PyRangeIterObject](self.O))
}

func range_iterator___reduce___impl(ts *ThreadState, r *_PyRangeIterObject) Value {
	/* create a range object for pickling */
	start := PyLong_FromLong(r.start)
	stop := PyLong_FromLong(r.start + r.len*r.step)
	step := PyLong_FromLong(r.step)
	rng := make_range_object(ts, &PyRange_Type, start, stop, step)
	if rng == nil {
		return NULL
	}
	/* return the result */
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	if iter.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(iter, PyTuple_Pack(valueOf(rng)), Py_None)
}

/*[clinic input]
@critical_section
range_iterator.__setstate__
    self as r: self(type="_PyRangeIterObject *")
    state: object
    /

Set state information for unpickling.
[clinic start generated code]*/

const range_iterator___setstate____doc__ = "__setstate__($self, state, /)\n" +
	"--\n" +
	"\n" +
	"Set state information for unpickling."

// range_iterator___setstate__ is the clinic wrapper of
// range_iterator___setstate___impl.
func range_iterator___setstate__(ts *ThreadState, self, state Value) Value {
	return range_iterator___setstate___impl(ts, cast[_PyRangeIterObject](self.O), state)
}

func range_iterator___setstate___impl(ts *ThreadState, r *_PyRangeIterObject, state Value) Value {
	index := PyLong_AsLong(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	/* silently clip the index value */
	if index < 0 {
		index = 0
	} else if index > r.len {
		index = r.len /* exhausted iterator */
	}
	r.start += index * r.step
	r.len -= index
	return Py_None
}

// orochi: length_hint_doc, "Private method returning an estimate of
// len(list(it)).", and reduce_doc, "Return state information for
// pickling.", are setobject.go's: Go's package shares the static
// PyDoc_STRVARs of the same name and text that the C files each have.
const setstate_doc = "Set state information for unpickling."

/* Return number of items in range (lo, hi, step).  step != 0
 * required.  The result always fits in an unsigned long.
 */
func get_len_of_range(lo, hi, step int64) uint64 {
	/* -------------------------------------------------------------
	   If step > 0 and lo >= hi, or step < 0 and lo <= hi, the range is empty.
	   Else for step > 0, if n values are in the range, the last one is
	   lo + (n-1)*step, which must be <= hi-1.  Rearranging,
	   n <= (hi - lo - 1)/step + 1, so taking the floor of the RHS gives
	   the proper value.  Since lo < hi in this case, hi-lo-1 >= 0, so
	   the RHS is non-negative and so truncation is the same as the
	   floor.  Letting M be the largest positive long, the worst case
	   for the RHS numerator is hi=M, lo=-M-1, and then
	   hi-lo-1 = M-(-M-1)-1 = 2*M.  Therefore unsigned long has enough
	   precision to compute the RHS exactly.  The analysis for step < 0
	   is similar.
	   ---------------------------------------------------------------*/
	if step > 0 && lo < hi {
		return 1 + (uint64(hi)-1-uint64(lo))/uint64(step)
	} else if step < 0 && lo > hi {
		return 1 + (uint64(lo)-1-uint64(hi))/(0-uint64(step))
	} else {
		return 0
	}
}

/* Initialize a rangeiter object.  If the length of the rangeiter object
   is not representable as a C long, OverflowError is raised. */

func fast_range_iter(start, stop, step, length int64) Value {
	it := &_PyRangeIterObject{Object: Object{ObType: &PyRangeIter_Type}}
	it.start = start
	it.step = step
	it.len = length
	return valueOf(it)
}

// longrangeiterobject is a longrange_iterator.
type longrangeiterobject struct {
	Object
	start Value
	step  Value
	len   Value
}

// PyLongRangeIter_Type is longrange_iterator.
var PyLongRangeIter_Type TypeObject

/*[clinic input]
@critical_section
longrange_iterator.__length_hint__
    self as r: self(type="longrangeiterobject *")

Private method returning an estimate of len(list(it)).
[clinic start generated code]*/

const longrange_iterator___length_hint____doc__ = "__length_hint__($self, /)\n" +
	"--\n" +
	"\n" +
	"Private method returning an estimate of len(list(it))."

// longrange_iterator___length_hint__ is the clinic wrapper of
// longrange_iterator___length_hint___impl.
func longrange_iterator___length_hint__(ts *ThreadState, self Value) Value {
	return longrange_iterator___length_hint___impl(ts, cast[longrangeiterobject](self.O))
}

func longrange_iterator___length_hint___impl(ts *ThreadState, r *longrangeiterobject) Value {
	return r.len
}

/*[clinic input]
@critical_section
longrange_iterator.__reduce__
    self as r: self(type="longrangeiterobject *")

Return state information for pickling.
[clinic start generated code]*/

const longrange_iterator___reduce____doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return state information for pickling."

// longrange_iterator___reduce__ is the clinic wrapper of
// longrange_iterator___reduce___impl.
func longrange_iterator___reduce__(ts *ThreadState, self Value) Value {
	return longrange_iterator___reduce___impl(ts, cast[longrangeiterobject](self.O))
}

func longrange_iterator___reduce___impl(ts *ThreadState, r *longrangeiterobject) Value {
	/* create a range object for pickling.  Must calculate the "stop" value */
	product := PyNumber_Multiply(ts, r.len, r.step)
	if product.IsNULL() {
		return NULL
	}
	stop := PyNumber_Add(ts, r.start, product)
	if stop.IsNULL() {
		return NULL
	}
	rng := make_range_object(ts, &PyRange_Type, r.start, stop, r.step)
	if rng == nil {
		return NULL
	}

	/* return the result */
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	if iter.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(iter, PyTuple_Pack(valueOf(rng)), Py_None)
}

/*[clinic input]
@critical_section
longrange_iterator.__setstate__
    self as r: self(type="longrangeiterobject *")
    state: object
    /

Set state information for unpickling.
[clinic start generated code]*/

const longrange_iterator___setstate____doc__ = "__setstate__($self, state, /)\n" +
	"--\n" +
	"\n" +
	"Set state information for unpickling."

// longrange_iterator___setstate__ is the clinic wrapper of
// longrange_iterator___setstate___impl.
func longrange_iterator___setstate__(ts *ThreadState, self, state Value) Value {
	return longrange_iterator___setstate___impl(ts, cast[longrangeiterobject](self.O), state)
}

func longrange_iterator___setstate___impl(ts *ThreadState, r *longrangeiterobject, state Value) Value {
	if !PyLong_CheckExact(state) {
		PyErr_Format(ts, PyExc_TypeError, "state must be an int, not %T", state)
		return NULL
	}

	zero := _PyLong_GetZero() // borrowed reference

	/* clip the value */
	cmp := PyObject_RichCompareBool(ts, state, zero, Py_LT)
	if cmp < 0 {
		return NULL
	}
	if cmp > 0 {
		state = zero
	} else {
		cmp = PyObject_RichCompareBool(ts, r.len, state, Py_LT)
		if cmp < 0 {
			return NULL
		}
		if cmp > 0 {
			state = r.len
		}
	}
	product := PyNumber_Multiply(ts, state, r.step)
	if product.IsNULL() {
		return NULL
	}
	new_start := PyNumber_Add(ts, r.start, product)
	if new_start.IsNULL() {
		return NULL
	}
	new_len := PyNumber_Subtract(ts, r.len, state)
	if new_len.IsNULL() {
		return NULL
	}
	r.start = new_start
	r.len = new_len
	return Py_None
}

// longrangeiter_next returns the next int of the iterator.
func longrangeiter_next(ts *ThreadState, op Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	r := cast[longrangeiterobject](op.O)
	if PyObject_RichCompareBool(ts, r.len, _PyLong_GetZero(), Py_GT) != 1 {
		return NULL
	}

	new_start := PyNumber_Add(ts, r.start, r.step)
	if new_start.IsNULL() {
		return NULL
	}
	new_len := PyNumber_Subtract(ts, r.len, _PyLong_GetOne())
	if new_len.IsNULL() {
		return NULL
	}
	result := r.start
	r.start = new_start
	r.len = new_len
	return result
}

// range_iter is iter(range).
func range_iter(ts *ThreadState, seq Value) Value {
	start, step, length, ok := range_iter_fields(ts, seq)
	if !ok {
		return range_iter_long_range(asRange(seq))
	}
	return fast_range_iter(start, 0, step, length)
}

// range_iter_fields returns the first value, the step and the length of the
// range seq for a range_iterator, or false when they are too large for one.
func range_iter_fields(ts *ThreadState, seq Value) (start, step, length int64, ok bool) {
	r := asRange(seq)

	/* If all three fields and the length convert to long, use the int
	 * version */
	lstart := PyLong_AsLong(ts, r.start)
	if lstart == -1 && PyErr_Occurred(ts) != nil {
		PyErr_Clear(ts)
		return 0, 0, 0, false
	}
	lstop := PyLong_AsLong(ts, r.stop)
	if lstop == -1 && PyErr_Occurred(ts) != nil {
		PyErr_Clear(ts)
		return 0, 0, 0, false
	}
	lstep := PyLong_AsLong(ts, r.step)
	if lstep == -1 && PyErr_Occurred(ts) != nil {
		PyErr_Clear(ts)
		return 0, 0, 0, false
	}
	ulen := get_len_of_range(lstart, lstop, lstep)
	if ulen > uint64(math.MaxInt64) {
		return 0, 0, 0, false
	}
	/* check for potential overflow of lstart + ulen * lstep */
	if ulen != 0 {
		if lstep > 0 {
			if lstop > math.MaxInt64-(lstep-1) {
				return 0, 0, 0, false
			}
		} else {
			if lstop < math.MinInt64+(-1-lstep) {
				return 0, 0, 0, false
			}
		}
	}
	return lstart, lstep, int64(ulen), true
}

// range_iter_length is the length of range_iter's int64 iterator of the
// range of the C longs lstart, lstop and lstep: ok is false where it makes
// a longrange_iterator. orochi: compiled code (aot.go) calls it. range_iter
// makes the checks itself, as CPython's does: Go does not inline this
// function, and a call of it would cost each iter of a range a call.
func range_iter_length(lstart, lstop, lstep int64) (length int64, ok bool) {
	ulen := get_len_of_range(lstart, lstop, lstep)
	if ulen > uint64(math.MaxInt64) {
		return 0, false
	}
	/* check for potential overflow of lstart + ulen * lstep */
	if ulen != 0 {
		if lstep > 0 {
			if lstop > math.MaxInt64-(lstep-1) {
				return 0, false
			}
		} else {
			if lstop < math.MinInt64+(-1-lstep) {
				return 0, false
			}
		}
	}
	return int64(ulen), true
}

// range_iter_long_range is the long_range label of range_iter.
func range_iter_long_range(r *rangeobject) Value {
	it := &longrangeiterobject{Object: Object{ObType: &PyLongRangeIter_Type}}

	it.start = r.start
	it.step = r.step
	it.len = r.length
	return valueOf(it)
}

// range_reverse is range.__reversed__().
func range_reverse(ts *ThreadState, seq Value) Value {
	rng := asRange(seq)

	/* reversed(range(start, stop, step)) can be expressed as
	   range(start+(n-1)*step, start-step, -step), where n is the number of
	   integers in the range.

	   If each of start, stop, step, -step, start-step, and the length
	   of the iterator is representable as a C long, use the int
	   version.  This excludes some cases where the reversed range is
	   representable as a range_iterator, but it's good enough for
	   common cases and it makes the checks simple. */

	lstart := PyLong_AsLong(ts, rng.start)
	if lstart == -1 && PyErr_Occurred(ts) != nil {
		PyErr_Clear(ts)
		return range_reverse_long_range(ts, rng)
	}
	lstop := PyLong_AsLong(ts, rng.stop)
	if lstop == -1 && PyErr_Occurred(ts) != nil {
		PyErr_Clear(ts)
		return range_reverse_long_range(ts, rng)
	}
	lstep := PyLong_AsLong(ts, rng.step)
	if lstep == -1 && PyErr_Occurred(ts) != nil {
		PyErr_Clear(ts)
		return range_reverse_long_range(ts, rng)
	}
	/* check for possible overflow of -lstep */
	if lstep == math.MinInt64 {
		return range_reverse_long_range(ts, rng)
	}

	/* check for overflow of lstart - lstep:

	   for lstep > 0, need only check whether lstart - lstep < LONG_MIN.
	   for lstep < 0, need only check whether lstart - lstep > LONG_MAX

	   Rearrange these inequalities as:

	       lstart - LONG_MIN < lstep  (lstep > 0)
	       LONG_MAX - lstart < -lstep  (lstep < 0)

	   and compute both sides as unsigned longs, to avoid the
	   possibility of undefined behaviour due to signed overflow. */

	if lstep > 0 {
		if uint64(lstart)-ulongMin < uint64(lstep) {
			return range_reverse_long_range(ts, rng)
		}
	} else {
		if math.MaxInt64-uint64(lstart) < 0-uint64(lstep) {
			return range_reverse_long_range(ts, rng)
		}
	}

	ulen := get_len_of_range(lstart, lstop, lstep)
	if ulen > uint64(math.MaxInt64) {
		return range_reverse_long_range(ts, rng)
	}

	new_stop := lstart - lstep
	new_start := int64(uint64(new_stop) + ulen*uint64(lstep))
	return fast_range_iter(new_start, new_stop, -lstep, int64(ulen))
}

// ulongMin is (unsigned long)LONG_MIN.
const ulongMin = uint64(1) << 63

// range_reverse_long_range is the long_range label of range_reverse.
func range_reverse_long_range(ts *ThreadState, rng *rangeobject) Value {
	it := &longrangeiterobject{Object: Object{ObType: &PyLongRangeIter_Type}}

	/* start + (len - 1) * step */
	it.len = rng.length

	diff := PyNumber_Subtract(ts, it.len, _PyLong_GetOne())
	if diff.IsNULL() {
		return NULL
	}

	product := PyNumber_Multiply(ts, diff, rng.step)
	if product.IsNULL() {
		return NULL
	}

	sum := PyNumber_Add(ts, rng.start, product)
	it.start = sum
	if it.start.IsNULL() {
		return NULL
	}

	it.step = PyNumber_Negative(ts, rng.step)
	if it.step.IsNULL() {
		return NULL
	}

	return valueOf(it)
}

func init() {
	PyRange_Type = TypeObject{
		TpName:        "range",
		TpBasicsize:   48,
		TpRepr:        range_repr,
		TpHash:        range_hash,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_SEQUENCE,
		TpDoc:         range_doc,
		TpRichcompare: range_richcompare,
		TpIter:        range_iter,
		TpMethods: []PyMethodDef{
			{MlName: "__reversed__", MlMeth: methNoargs(range_reverse), MlFlags: METH_NOARGS, MlDoc: reverse_doc},
			{MlName: "__reduce__", MlMeth: methNoargs(range_reduce), MlFlags: METH_NOARGS},
			{MlName: "count", MlMeth: methO(range_count), MlFlags: METH_O, MlDoc: count_doc},
			{MlName: "index", MlMeth: methO(range_index), MlFlags: METH_O, MlDoc: index_doc},
		},
		TpMembers: []PyMemberDef{
			readonlyValueMember("start", func(r *rangeobject) Value { return r.start }),
			readonlyValueMember("stop", func(r *rangeobject) Value { return r.stop }),
			readonlyValueMember("step", func(r *rangeobject) Value { return r.step }),
		},
		TpNew:        range_new,
		TpVectorcall: range_vectorcall,
		PyNumberMethods: PyNumberMethods{
			NbBool: range_bool,
		},
		PySequenceMethods: PySequenceMethods{
			SqLength:   range_length,
			SqItem:     range_item,
			SqContains: range_contains,
		},
		PyMappingMethods: PyMappingMethods{
			MpLength:    range_length,
			MpSubscript: range_subscript,
		},
		layout: layoutOf[rangeobject](0),
	}
	PyRangeIter_Type = TypeObject{
		fastIter:    fastIterRange,
		TpName:      "range_iterator",
		TpBasicsize: 40,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpIter:      PyObject_SelfIter,
		TpIternext:  rangeiter_next,
		TpMethods: []PyMethodDef{
			{MlName: "__length_hint__", MlMeth: methNoargs(range_iterator___length_hint__), MlFlags: METH_NOARGS, MlDoc: range_iterator___length_hint____doc__},
			{MlName: "__reduce__", MlMeth: methNoargs(range_iterator___reduce__), MlFlags: METH_NOARGS, MlDoc: range_iterator___reduce____doc__},
			{MlName: "__setstate__", MlMeth: methO(range_iterator___setstate__), MlFlags: METH_O, MlDoc: range_iterator___setstate____doc__},
		},
		layout: layoutOf[_PyRangeIterObject](0),
	}
	PyLongRangeIter_Type = TypeObject{
		TpName:      "longrange_iterator",
		TpBasicsize: 40,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpIter:      PyObject_SelfIter,
		TpIternext:  longrangeiter_next,
		TpMethods: []PyMethodDef{
			{MlName: "__length_hint__", MlMeth: methNoargs(longrange_iterator___length_hint__), MlFlags: METH_NOARGS, MlDoc: longrange_iterator___length_hint____doc__},
			{MlName: "__reduce__", MlMeth: methNoargs(longrange_iterator___reduce__), MlFlags: METH_NOARGS, MlDoc: longrange_iterator___reduce____doc__},
			{MlName: "__setstate__", MlMeth: methO(longrange_iterator___setstate__), MlFlags: METH_O, MlDoc: longrange_iterator___setstate____doc__},
		},
		layout: layoutOf[longrangeiterobject](0),
	}
	registerStaticType(&PyRange_Type)
	registerStaticType(&PyRangeIter_Type)
	registerStaticType(&PyLongRangeIter_Type)
}
