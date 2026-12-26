// Translates Modules/itertoolsmodule.c and Modules/clinic/itertoolsmodule.c.h
// of CPython 3.15.3: the itertools module.
//
// orochi: how this differs from CPython:
//   - The types of the module are static types, shared by all interpreters
//     (registerStaticType), with CPython's names, slots, flags and
//     docstrings, and their sizes for __basicsize__ and __sizeof__. CPython
//     makes them heap types per module object with PyType_FromModuleAndSpec.
//     They stand for those heap types (see specSlots of TypeObject): Python
//     code sees the __flags__ and the __module__ of heap types, but every
//     itertools module object of every interpreter has the same types. The
//     package names the types after the fields of the module state that hold
//     them (accumulate_type, ...).
//   - The module state (itertools_state) holds the types, which are the
//     same for every module object, so there is one state, the package's
//     (itertools_static_state): every module object holds it
//     (PyModule_SetState), and get_module_state_by_cls and
//     find_state_by_type return it for any type, where C finds the module
//     that made a heap type (_PyType_GetModuleState,
//     PyType_GetModuleByDef).
//   - The C statics module_doc, module_methods, get_module_state,
//     get_module_state_by_cls and the macro ADD_TYPE are
//     itertools_module_doc, itertools_module_methods,
//     itertools_get_module_state, itertools_get_module_state_by_cls and
//     itertools_ADD_TYPE: other modules of CPython have statics of the same
//     names, and the package is one namespace. length_hint_doc, of the same
//     name and text in several C files, is setobject.go's.
//   - The result tuples that pairwise, product, combinations,
//     combinations_with_replacement, permutations and zip_longest reuse
//     while nothing else refers to them (_PyObject_IsUniquelyReferenced)
//     are not reused: without reference counts a tuple is never known to be
//     unreferenced, so each item is a new tuple, as CPython makes when the
//     previous one is still referenced.
//   - The arrays and tuples whose size a program's int gives, not the
//     objects it passes (batched's batches, tee's tuple, the index arrays of
//     product, combinations, combinations_with_replacement and permutations,
//     the result tuples of combinations_with_replacement, and the pools of
//     product's repeat), raise MemoryError past the bound of allocTooLarge
//     (unicodeobject.go), as C's allocation that fails does: Go ends the
//     process when an allocation fails.
//   - Reference counting, GC traversal and tp_clear, the deallocators (and
//     with them teedataobject_safe_decref, which frees a long chain of tee
//     links without recursion), the module's traverse, clear and free
//     functions, and the free-threaded build's code (Py_GIL_DISABLED, the
//     atomic loads and stores, the critical sections) are gone.

package vm

/* Itertools module written and maintained
   by Raymond D. Hettinger <python@rcn.com>
*/

// itertools_state is the state of the itertools module: its types.
type itertools_state struct {
	accumulate_type    *TypeObject
	batched_type       *TypeObject
	chain_type         *TypeObject
	combinations_type  *TypeObject
	compress_type      *TypeObject
	count_type         *TypeObject
	cwr_type           *TypeObject
	cycle_type         *TypeObject
	dropwhile_type     *TypeObject
	filterfalse_type   *TypeObject
	groupby_type       *TypeObject
	_grouper_type      *TypeObject
	islice_type        *TypeObject
	pairwise_type      *TypeObject
	permutations_type  *TypeObject
	product_type       *TypeObject
	repeat_type        *TypeObject
	starmap_type       *TypeObject
	takewhile_type     *TypeObject
	tee_type           *TypeObject
	teedataobject_type *TypeObject
	ziplongest_type    *TypeObject
}

// The types of the itertools module (orochi: static types; see the file's
// comment).
var (
	accumulate_type    TypeObject
	batched_type       TypeObject
	chain_type         TypeObject
	combinations_type  TypeObject
	compress_type      TypeObject
	count_type         TypeObject
	cwr_type           TypeObject
	cycle_type         TypeObject
	dropwhile_type     TypeObject
	filterfalse_type   TypeObject
	groupby_type       TypeObject
	_grouper_type      TypeObject
	islice_type        TypeObject
	pairwise_type      TypeObject
	permutations_type  TypeObject
	product_type       TypeObject
	repeat_type        TypeObject
	starmap_type       TypeObject
	takewhile_type     TypeObject
	tee_type           TypeObject
	teedataobject_type TypeObject
	ziplongest_type    TypeObject
)

// itertools_static_state is the state of every itertools module object
// (orochi: see the file's comment). It is not changed after the package's
// initialization, so the interpreters share it.
var itertools_static_state = itertools_state{
	accumulate_type:    &accumulate_type,
	batched_type:       &batched_type,
	chain_type:         &chain_type,
	combinations_type:  &combinations_type,
	compress_type:      &compress_type,
	count_type:         &count_type,
	cwr_type:           &cwr_type,
	cycle_type:         &cycle_type,
	dropwhile_type:     &dropwhile_type,
	filterfalse_type:   &filterfalse_type,
	groupby_type:       &groupby_type,
	_grouper_type:      &_grouper_type,
	islice_type:        &islice_type,
	pairwise_type:      &pairwise_type,
	permutations_type:  &permutations_type,
	product_type:       &product_type,
	repeat_type:        &repeat_type,
	starmap_type:       &starmap_type,
	takewhile_type:     &takewhile_type,
	tee_type:           &tee_type,
	teedataobject_type: &teedataobject_type,
	ziplongest_type:    &ziplongest_type,
}

// itertools_get_module_state returns the state of the itertools module mod
// (C's get_module_state).
func itertools_get_module_state(ts *ThreadState, mod Value) *itertools_state {
	state, _ := PyModule_GetState(ts, mod).(*itertools_state)
	return state
}

// itertools_get_module_state_by_cls returns the state of the module that
// defines the type cls (C's get_module_state_by_cls). orochi: the state
// of every type (see the file's comment).
func itertools_get_module_state_by_cls(cls *TypeObject) *itertools_state {
	return &itertools_static_state
}

// find_state_by_type returns the state of the module that defines the type
// tp or one of its bases. orochi: C finds that module with
// PyType_GetModuleByDef; the types are static, so this is the package's
// state (see the file's comment).
func find_state_by_type(tp *TypeObject) *itertools_state {
	return &itertools_static_state
}

/*[clinic input]
module itertools
class itertools.groupby "groupbyobject *" "clinic_state()->groupby_type"
class itertools._grouper "_grouperobject *" "clinic_state()->_grouper_type"
class itertools.teedataobject "teedataobject *" "clinic_state()->teedataobject_type"
class itertools._tee "teeobject *" "clinic_state()->tee_type"
class itertools.batched "batchedobject *" "clinic_state()->batched_type"
class itertools.cycle "cycleobject *" "clinic_state()->cycle_type"
class itertools.dropwhile "dropwhileobject *" "clinic_state()->dropwhile_type"
class itertools.takewhile "takewhileobject *" "clinic_state()->takewhile_type"
class itertools.starmap "starmapobject *" "clinic_state()->starmap_type"
class itertools.chain "chainobject *" "clinic_state()->chain_type"
class itertools.combinations "combinationsobject *" "clinic_state()->combinations_type"
class itertools.combinations_with_replacement "cwr_object *" "clinic_state()->cwr_type"
class itertools.permutations "permutationsobject *" "clinic_state()->permutations_type"
class itertools.accumulate "accumulateobject *" "clinic_state()->accumulate_type"
class itertools.compress "compressobject *" "clinic_state()->compress_type"
class itertools.filterfalse "filterfalseobject *" "clinic_state()->filterfalse_type"
class itertools.count "countobject *" "clinic_state()->count_type"
class itertools.pairwise "pairwiseobject *" "clinic_state()->pairwise_type"
[clinic start generated code]*/
/*[clinic end generated code: output=da39a3ee5e6b4b0d input=aa48fe4de9d4080f]*/

// orochi: the code that Argument Clinic generates (clinic_state() is
// find_state_by_type(type), clinic_state_by_cls() is
// itertools_get_module_state_by_cls(base_tp)) is next to the function it
// parses the arguments of.

// itertools_PyMem_New returns a new array of n Py_ssize_t, or nil when C's
// PyMem_New(Py_ssize_t, n) fails: past PY_SSIZE_T_MAX / sizeof(Py_ssize_t)
// and, orochi, past the bound of allocTooLarge (see the file's comment).
// An array of no items is not nil, as C's PyMem_New(type, 0) is not NULL.
func itertools_PyMem_New(n int) []int {
	if uint(n) > uint(maxSsize)/8 || allocTooLarge(n*8) {
		return nil
	}
	return make([]int, n)
}

// itertools_PyTuple_New returns a new tuple of size items, which the caller
// fills in, or nil with MemoryError set: C's PyTuple_New for a size that a
// program gives, whose MemoryError is tuple_alloc's (past the overflow
// bound and, orochi, past the bound of allocTooLarge; see the file's
// comment).
func itertools_PyTuple_New(ts *ThreadState, size int) *TupleObject {
	if size == 0 {
		return PyTuple_New(0)
	}
	return tuple_alloc(ts, size)
}

/* batched object ************************************************************/

// batchedobject is a batched.
type batchedobject struct {
	Object
	it         Value
	batch_size int
	strict     bool
	depth      int32 // see iternest.go
}

// batchedobject_CAST returns the batched op refers to.
func batchedobject_CAST(op Value) *batchedobject { return cast[batchedobject](op.O) }

const batched_new__doc__ = "batched(iterable, n, *, strict=False)\n" +
	"--\n" +
	"\n" +
	"Batch data into tuples of length n. The last batch may be shorter than n.\n" +
	"\n" +
	"Loops over the input iterable and accumulates data into tuples\n" +
	"up to size n.  The input is consumed lazily, just enough to\n" +
	"fill a batch.  The result is yielded as soon as a batch is full\n" +
	"or when the input iterable is exhausted.\n" +
	"\n" +
	"    >>> for batch in batched('ABCDEFG', 3):\n" +
	"    ...     print(batch)\n" +
	"    ...\n" +
	"    ('A', 'B', 'C')\n" +
	"    ('D', 'E', 'F')\n" +
	"    ('G',)\n" +
	"\n" +
	"If \"strict\" is True, raises a ValueError if the final batch is shorter\n" +
	"than n."

var batched_new_parser = _PyArg_Parser{keywords: []string{"iterable", "n", "strict"}, fname: "batched"}

// batched_new is batched.__new__: the parsing that Argument Clinic
// generates.
func batched_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [3]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 2
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var iterable Value
	var n int
	strict := 0

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &batched_new_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	iterable = fastargs[0]
	{
		ival := -1
		iobj := _PyNumber_Index(ts, fastargs[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		n = ival
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	strict = PyObject_IsTrue(ts, fastargs[2])
	if strict < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = batched_new_impl(ts, type_, iterable, n, strict)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.batched.__new__ as batched_new
    iterable: object
    n: Py_ssize_t
    *
    strict: bool = False

Batch data into tuples of length n. The last batch may be shorter than n.

Loops over the input iterable and accumulates data into tuples
up to size n.  The input is consumed lazily, just enough to
fill a batch.  The result is yielded as soon as a batch is full
or when the input iterable is exhausted.

    >>> for batch in batched('ABCDEFG', 3):
    ...     print(batch)
    ...
    ('A', 'B', 'C')
    ('D', 'E', 'F')
    ('G',)

If "strict" is True, raises a ValueError if the final batch is shorter
than n.

[clinic start generated code]*/

func batched_new_impl(ts *ThreadState, type_ *TypeObject, iterable Value, n int, strict int) Value {
	var it Value
	var bo *batchedobject

	if n < 1 {
		/* We could define the n==0 case to return an empty iterator
		   but that is at odds with the idea that batching should
		   never throw-away input data.
		*/
		PyErr_SetString(ts, PyExc_ValueError, "n must be at least one")
		return NULL
	}
	it = PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}

	/* create batchedobject structure */
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	bo = batchedobject_CAST(op)
	bo.depth = depth
	bo.batch_size = n
	bo.it = it
	bo.strict = strict != 0
	return op
}

// batched_next returns the next batch.
func batched_next(ts *ThreadState, op Value) Value {
	bo := batchedobject_CAST(op)
	var i int
	n := bo.batch_size
	it := bo.it
	var item Value
	var result *TupleObject
	var iternext iternextfunc
	var items []Value
	var resultv Value

	if n < 0 {
		return NULL
	}
	// orochi: PyTuple_New with C's MemoryError (see itertools_PyTuple_New).
	result = itertools_PyTuple_New(ts, n)
	if result == nil {
		return NULL
	}
	iternext = Py_TYPE(it).TpIternext
	items = result.ObItem
	for i = 0; i < n; i++ {
		item = iternext(ts, it)
		if item.IsNULL() {
			goto null_item
		}
		items[i] = item
	}
	return result.value()

null_item:
	if PyErr_Occurred(ts) != nil {
		if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
			/* Input raised an exception other than StopIteration */
			bo.batch_size = -1
			bo.it = NULL
			return NULL
		}
		PyErr_Clear(ts)
	}
	if i == 0 {
		bo.batch_size = -1
		bo.it = NULL
		return NULL
	}
	if bo.strict {
		bo.batch_size = -1
		bo.it = NULL
		PyErr_SetString(ts, PyExc_ValueError, "batched(): incomplete batch")
		return NULL
	}
	resultv = result.value()
	_PyTuple_Resize(ts, &resultv, i)
	return resultv
}

func init() {
	batched_type = TypeObject{
		TpName:      "itertools.batched",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(batchedobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      batched_new__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: batched_next,
		TpNew:      batched_new,
		layout:     layoutOf[batchedobject](0),
	}
	registerStaticType(&batched_type)
}

/* pairwise object ***********************************************************/

// pairwiseobject is a pairwise.
type pairwiseobject struct {
	Object
	it     Value
	old    Value
	result Value
	depth  int32 // see iternest.go
}

// pairwiseobject_CAST returns the pairwise op refers to.
func pairwiseobject_CAST(op Value) *pairwiseobject { return cast[pairwiseobject](op.O) }

const pairwise_new__doc__ = "pairwise(iterable, /)\n" +
	"--\n" +
	"\n" +
	"Return an iterator of overlapping pairs taken from the input iterator.\n" +
	"\n" +
	"    s -> (s0,s1), (s1,s2), (s2, s3), ..."

// pairwise_new is pairwise.__new__: the parsing that Argument Clinic
// generates.
func pairwise_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := find_state_by_type(type_).pairwise_type
	var iterable Value

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "pairwise", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "pairwise", PyTuple_GET_SIZE(args), 1, 1) {
		goto exit
	}
	iterable = PyTuple_GET_ITEM(args, 0)
	return_value = pairwise_new_impl(ts, type_, iterable)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.pairwise.__new__ as pairwise_new
    iterable: object
    /
Return an iterator of overlapping pairs taken from the input iterator.

    s -> (s0,s1), (s1,s2), (s2, s3), ...

[clinic start generated code]*/

func pairwise_new_impl(ts *ThreadState, type_ *TypeObject, iterable Value) Value {
	var it Value
	var po *pairwiseobject

	it = PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	po = pairwiseobject_CAST(op)
	po.depth = depth
	po.it = it
	po.old = NULL
	po.result = PyTuple_Pack(Py_None, Py_None)
	return op
}

// pairwise_next returns the next pair.
func pairwise_next(ts *ThreadState, op Value) Value {
	po := pairwiseobject_CAST(op)
	it := po.it
	old := po.old
	var new_, result Value

	if it.IsNULL() {
		return NULL
	}
	if old.IsNULL() {
		old = Py_TYPE(it).TpIternext(ts, it)
		po.old = old
		if old.IsNULL() {
			po.it = NULL
			return NULL
		}
		it = po.it
		if it.IsNULL() {
			po.old = NULL
			return NULL
		}
	}
	new_ = Py_TYPE(it).TpIternext(ts, it)
	if new_.IsNULL() {
		po.it = NULL
		po.old = NULL
		return NULL
	}

	// orochi: po.result is never recycled (see the file's comment), so
	// this is C's path of a result that something else refers to.
	{
		t := PyTuple_New(2)
		PyTuple_SET_ITEM(t, 0, old)
		PyTuple_SET_ITEM(t, 1, new_)
		result = t.value()
	}

	po.old = new_
	return result
}

func init() {
	pairwise_type = TypeObject{
		TpName:      "itertools.pairwise",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(pairwiseobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      pairwise_new__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: pairwise_next,
		TpNew:      pairwise_new,
		layout:     layoutOf[pairwiseobject](0),
	}
	registerStaticType(&pairwise_type)
}

/* groupby object ************************************************************/

// groupbyobject is a groupby.
type groupbyobject struct {
	Object
	it        Value
	keyfunc   Value
	tgtkey    Value
	currkey   Value
	currvalue Value
	// orochi: the pointer keeps the current grouper alive, which C's
	// borrowed reference does not; nothing can tell.
	currgrouper *_grouperobject /* borrowed reference */
	state       *itertools_state
	depth       int32 // see iternest.go
	checks      bool  // see iternest.go
}

// groupbyobject_CAST returns the groupby op refers to.
func groupbyobject_CAST(op Value) *groupbyobject { return cast[groupbyobject](op.O) }

const itertools_groupby__doc__ = "groupby(iterable, key=None)\n" +
	"--\n" +
	"\n" +
	"make an iterator that returns consecutive keys and groups from the iterable\n" +
	"\n" +
	"  iterable\n" +
	"    Elements to divide into groups according to the key function.\n" +
	"  key\n" +
	"    A function for computing the group category for each element.\n" +
	"    If the key function is not specified or is None, the element itself\n" +
	"    is used for grouping."

var itertools_groupby_parser = _PyArg_Parser{keywords: []string{"iterable", "key"}, fname: "groupby"}

// itertools_groupby is groupby.__new__: the parsing that Argument Clinic
// generates.
func itertools_groupby(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 1
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var it Value
	keyfunc := Py_None

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &itertools_groupby_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	it = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	keyfunc = fastargs[1]
skip_optional_pos:
	return_value = itertools_groupby_impl(ts, type_, it, keyfunc)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.groupby.__new__

    iterable as it: object
        Elements to divide into groups according to the key function.
    key as keyfunc: object = None
        A function for computing the group category for each element.
        If the key function is not specified or is None, the element itself
        is used for grouping.

make an iterator that returns consecutive keys and groups from the iterable
[clinic start generated code]*/

func itertools_groupby_impl(ts *ThreadState, type_ *TypeObject, it, keyfunc Value) Value {
	var gbo *groupbyobject

	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	gbo = groupbyobject_CAST(op)
	gbo.tgtkey = NULL
	gbo.currkey = NULL
	gbo.currvalue = NULL
	gbo.keyfunc = keyfunc
	gbo.it = PyObject_GetIter(ts, it)
	if gbo.it.IsNULL() {
		return NULL
	}
	if gbo.depth, gbo.it = iterator_depth_over(ts, gbo.it); gbo.depth < 0 {
		return NULL
	}
	gbo.checks = call_iterates(keyfunc)
	gbo.state = find_state_by_type(type_)
	return op
}

// groupby_step reads the next value of the iterable and computes its key.
func groupby_step(ts *ThreadState, gbo *groupbyobject) int {
	var newvalue, newkey Value

	if _Py_CheckVisit(ts) {
		return -1
	}
	newvalue = PyIter_Next(ts, gbo.it)
	if newvalue.IsNULL() {
		return -1
	}

	if Is(gbo.keyfunc, Py_None) {
		newkey = newvalue
	} else {
		if gbo.checks && iterator_stack_check(ts, " while calling a Python object") < 0 {
			return -1
		}
		newkey = PyObject_CallOneArg(ts, gbo.keyfunc, newvalue)
		if newkey.IsNULL() {
			return -1
		}
	}

	gbo.currvalue = newvalue
	gbo.currkey = newkey
	return 0
}

// groupby_next returns the next (key, group) pair.
func groupby_next(ts *ThreadState, op Value) Value {
	var r, grouper Value
	gbo := groupbyobject_CAST(op)

	gbo.currgrouper = nil
	/* skip to next iteration group */
	for {
		if gbo.currkey.IsNULL() {
			/* pass */
		} else if gbo.tgtkey.IsNULL() {
			break
		} else {
			/* A user-defined __eq__ can re-enter groupby and advance the iterator,
			   mutating gbo->tgtkey / gbo->currkey while we are comparing them.
			   Take local snapshots and hold strong references so INCREF/DECREF
			   apply to the same objects even under re-entrancy. */
			tgtkey := gbo.tgtkey
			currkey := gbo.currkey

			rcmp := PyObject_RichCompareBool(ts, tgtkey, currkey, Py_EQ)

			if rcmp == -1 {
				return NULL
			} else if rcmp == 0 && !gbo.currkey.IsNULL() {
				break
			}
			// orochi: an __eq__ that takes the current value out through a
			// group leaves no current key, with which C crashes: the next
			// value is compared then.
		}

		if groupby_step(ts, gbo) < 0 {
			return NULL
		}
	}
	gbo.tgtkey = gbo.currkey

	grouper = _grouper_create(ts, gbo, gbo.tgtkey)
	if grouper.IsNULL() {
		return NULL
	}

	r = PyTuple_Pack(gbo.currkey, grouper)
	return r
}

func init() {
	groupby_type = TypeObject{
		TpName:      "itertools.groupby",
		specSlots:   true,
		TpBasicsize: 72, // sizeof(groupbyobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_groupby__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: groupby_next,
		TpNew:      itertools_groupby,
		layout:     layoutOf[groupbyobject](0),
	}
	registerStaticType(&groupby_type)
}

/* _grouper object (internal) ************************************************/

// _grouperobject is a group of a groupby.
type _grouperobject struct {
	Object
	parent Value
	tgtkey Value
}

// _grouperobject_CAST returns the _grouper op refers to.
func _grouperobject_CAST(op Value) *_grouperobject { return cast[_grouperobject](op.O) }

// itertools__grouper is _grouper.__new__: the parsing that Argument Clinic
// generates.
func itertools__grouper(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := find_state_by_type(type_)._grouper_type
	var parent, tgtkey Value

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "_grouper", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "_grouper", PyTuple_GET_SIZE(args), 2, 2) {
		goto exit
	}
	if !PyObject_TypeCheck(PyTuple_GET_ITEM(args, 0), itertools_get_module_state_by_cls(base_tp).groupby_type) {
		_PyArg_BadArgument(ts, "_grouper", "argument 1", (itertools_get_module_state_by_cls(base_tp).groupby_type).TpName, PyTuple_GET_ITEM(args, 0))
		goto exit
	}
	parent = PyTuple_GET_ITEM(args, 0)
	tgtkey = PyTuple_GET_ITEM(args, 1)
	return_value = itertools__grouper_impl(ts, type_, parent, tgtkey)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools._grouper.__new__

    parent: object(subclass_of='clinic_state_by_cls()->groupby_type')
    tgtkey: object
    /
[clinic start generated code]*/

func itertools__grouper_impl(ts *ThreadState, type_ *TypeObject, parent, tgtkey Value) Value {
	return _grouper_create(ts, groupbyobject_CAST(parent), tgtkey)
}

// _grouper_create returns a new group of parent, whose key is tgtkey.
func _grouper_create(ts *ThreadState, parent *groupbyobject, tgtkey Value) Value {
	state := parent.state
	op := PyType_GenericAlloc(ts, state._grouper_type, 0) // PyObject_GC_New(_grouperobject, state->_grouper_type)
	igo := _grouperobject_CAST(op)
	igo.parent = valueOf(parent)
	igo.tgtkey = tgtkey
	parent.currgrouper = igo /* borrowed reference */

	return op
}

// _grouper_next returns the next item of the group.
func _grouper_next(ts *ThreadState, op Value) Value {
	igo := _grouperobject_CAST(op)
	gbo := groupbyobject_CAST(igo.parent)
	var r Value
	var rcmp int

	if gbo.currgrouper != igo {
		return NULL
	}
	if gbo.currvalue.IsNULL() {
		if groupby_step(ts, gbo) < 0 {
			return NULL
		}
	}

	/* A user-defined __eq__ can re-enter the grouper and advance the iterator,
	   mutating gbo->currkey while we are comparing them.
	   Take local snapshots and hold strong references so INCREF/DECREF
	   apply to the same objects even under re-entrancy. */
	tgtkey := igo.tgtkey
	currkey := gbo.currkey
	rcmp = PyObject_RichCompareBool(ts, tgtkey, currkey, Py_EQ)

	if rcmp <= 0 {
		/* got any error or current group is end */
		return NULL
	}

	r = gbo.currvalue
	gbo.currvalue = NULL
	gbo.currkey = NULL

	return r
}

func init() {
	_grouper_type = TypeObject{
		TpName:      "itertools._grouper",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(_grouperobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpIter:     PyObject_SelfIter,
		TpIternext: _grouper_next,
		TpNew:      itertools__grouper,
		layout:     layoutOf[_grouperobject](0),
	}
	registerStaticType(&_grouper_type)
}

/* tee object and with supporting function and objects ***********************/

/* The teedataobject pre-allocates space for LINKCELLS number of objects.
   To help the object fit neatly inside cache lines (space for 16 to 32
   pointers), the value should be a multiple of 16 minus  space for
   the other structure members including PyHEAD overhead.  The larger the
   value, the less memory overhead per object and the less time spent
   allocating/deallocating new links.  The smaller the number, the less
   wasted space and the more rapid freeing of older data.
*/

// LINKCELLS is the number of values of a teedataobject.
const LINKCELLS = 57

// teedataobject is a link of the data that the tee objects of one
// iterator share.
type teedataobject struct {
	Object
	it       Value
	numread  int /* 0 <= numread <= LINKCELLS */
	running  int
	nextlink Value
	values   [LINKCELLS]Value
}

// teedataobject_CAST returns the teedataobject op refers to.
func teedataobject_CAST(op Value) *teedataobject { return cast[teedataobject](op.O) }

// teeobject is an iterator of tee().
type teeobject struct {
	Object
	dataobj     *teedataobject
	index       int /* 0 <= index <= LINKCELLS */
	weakreflist *weakrefList
	state       *itertools_state
}

// teeobject_CAST returns the tee op refers to.
func teeobject_CAST(op Value) *teeobject { return cast[teeobject](op.O) }

// teedataobject_newinternal returns a new link with no data of the
// iterator it.
func teedataobject_newinternal(ts *ThreadState, state *itertools_state, it Value) Value {
	var tdo *teedataobject

	op := PyType_GenericAlloc(ts, state.teedataobject_type, 0) // PyObject_GC_New(teedataobject, state->teedataobject_type)
	tdo = teedataobject_CAST(op)

	tdo.running = 0
	tdo.numread = 0
	tdo.nextlink = NULL
	tdo.it = it
	return op
}

// teedataobject_jumplink returns the link after tdo, made when needed.
func teedataobject_jumplink(ts *ThreadState, state *itertools_state, tdo *teedataobject) Value {
	if tdo.nextlink.IsNULL() {
		tdo.nextlink = teedataobject_newinternal(ts, state, tdo.it)
	}
	return tdo.nextlink
}

// teedataobject_getitem returns the value i of the link tdo, reading it
// from the iterator when it is the next one.
func teedataobject_getitem(ts *ThreadState, tdo *teedataobject, i int) Value {
	var value Value

	if i < tdo.numread {
		value = tdo.values[i]
	} else {
		/* this is the lead iterator, so fetch more data */
		if tdo.running != 0 {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"cannot re-enter the tee iterator")
			return NULL
		}
		tdo.running = 1
		value = PyIter_Next(ts, tdo.it)
		tdo.running = 0
		if value.IsNULL() {
			return NULL
		}
		tdo.numread++
		tdo.values[i] = value
	}
	return value
}

const itertools_teedataobject__doc__ = "teedataobject(iterable, values, next, /)\n" +
	"--\n" +
	"\n" +
	"Data container common to multiple tee objects."

// itertools_teedataobject is _tee_dataobject.__new__: the parsing that
// Argument Clinic generates.
func itertools_teedataobject(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := find_state_by_type(type_).teedataobject_type
	var it, values, next Value

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "teedataobject", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "teedataobject", PyTuple_GET_SIZE(args), 3, 3) {
		goto exit
	}
	it = PyTuple_GET_ITEM(args, 0)
	if !PyList_Check(PyTuple_GET_ITEM(args, 1)) {
		_PyArg_BadArgument(ts, "teedataobject", "argument 2", "list", PyTuple_GET_ITEM(args, 1))
		goto exit
	}
	values = PyTuple_GET_ITEM(args, 1)
	next = PyTuple_GET_ITEM(args, 2)
	return_value = itertools_teedataobject_impl(ts, type_, it, values, next)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.teedataobject.__new__
    iterable as it: object
    values: object(subclass_of='&PyList_Type')
    next: object
    /
Data container common to multiple tee objects.
[clinic start generated code]*/

func itertools_teedataobject_impl(ts *ThreadState, type_ *TypeObject, it, values, next Value) Value {
	var tdo *teedataobject
	var i, len_ int
	var op Value

	state := itertools_get_module_state_by_cls(type_)

	op = teedataobject_newinternal(ts, state, it)
	if op.IsNULL() {
		return NULL
	}
	tdo = teedataobject_CAST(op)

	len_ = PyList_GET_SIZE(asList(values))
	if len_ > LINKCELLS {
		goto err
	}
	for i = 0; i < len_; i++ {
		tdo.values[i] = PyList_GET_ITEM(asList(values), i)
	}
	/* len <= LINKCELLS < INT_MAX */
	tdo.numread = len_

	if len_ == LINKCELLS {
		if !Is(next, Py_None) {
			if !Py_IS_TYPE(next, state.teedataobject_type) {
				goto err
			}
			tdo.nextlink = next
		}
	} else {
		if !Is(next, Py_None) {
			goto err /* shouldn't have a next if we are not full */
		}
	}
	return op

err:
	PyErr_SetString(ts, PyExc_ValueError, "Invalid arguments")
	return NULL
}

func init() {
	teedataobject_type = TypeObject{
		TpName:      "itertools._tee_dataobject",
		specSlots:   true,
		TpBasicsize: 496, // sizeof(teedataobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:  itertools_teedataobject__doc__,
		TpNew:  itertools_teedataobject,
		layout: layoutOf[teedataobject](0),
	}
	registerStaticType(&teedataobject_type)
}

// tee_next returns the next item of the tee.
func tee_next(ts *ThreadState, op Value) Value {
	to := teeobject_CAST(op)
	var value, link Value

	if to.index >= LINKCELLS {
		link = teedataobject_jumplink(ts, to.state, to.dataobj)
		if link.IsNULL() {
			return NULL
		}
		to.dataobj = teedataobject_CAST(link)
		to.index = 0
	}
	value = teedataobject_getitem(ts, to.dataobj, to.index)
	if value.IsNULL() {
		return NULL
	}
	to.index++
	return value
}

// tee_copy_impl returns a new tee at the position of to.
func tee_copy_impl(ts *ThreadState, to *teeobject) *teeobject {
	op := PyType_GenericAlloc(ts, Py_TYPE(valueOf(to)), 0) // PyObject_GC_New(teeobject, Py_TYPE(to))
	newto := teeobject_CAST(op)
	newto.dataobj = to.dataobj
	newto.index = to.index
	newto.weakreflist = nil
	newto.state = to.state
	return newto
}

// tee_copy is tee.__copy__().
func tee_copy(ts *ThreadState, op Value) Value {
	to := teeobject_CAST(op)
	return valueOf(tee_copy_impl(ts, to))
}

const teecopy_doc = "Returns an independent iterator."

// tee_fromiterable returns a tee of iterable: a copy of it when its
// iterator is a tee.
func tee_fromiterable(ts *ThreadState, state *itertools_state, iterable Value) Value {
	var to *teeobject
	var it, dataobj Value
	var depth int32

	it = PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}
	if PyObject_TypeCheck(it, state.tee_type) {
		to = tee_copy_impl(ts, teeobject_CAST(it)) // 'it' can be fast casted
		goto done
	}

	if depth, it = iterator_depth_over(ts, it); depth < 0 {
		return NULL
	}
	dataobj = teedataobject_newinternal(ts, state, it)
	if dataobj.IsNULL() {
		to = nil
		goto done
	}
	to = teeobject_CAST(PyType_GenericAlloc(ts, state.tee_type, 0)) // PyObject_GC_New(teeobject, state->tee_type)
	to.dataobj = teedataobject_CAST(dataobj)
	to.index = 0
	to.weakreflist = nil
	to.state = state
done:
	return valueOf(to)
}

const itertools__tee__doc__ = "_tee(iterable, /)\n" +
	"--\n" +
	"\n" +
	"Iterator wrapped to make it copyable."

// itertools__tee is _tee.__new__: the parsing that Argument Clinic
// generates.
func itertools__tee(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := find_state_by_type(type_).tee_type
	var iterable Value

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "_tee", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "_tee", PyTuple_GET_SIZE(args), 1, 1) {
		goto exit
	}
	iterable = PyTuple_GET_ITEM(args, 0)
	return_value = itertools__tee_impl(ts, type_, iterable)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools._tee.__new__
    iterable: object
    /
Iterator wrapped to make it copyable.
[clinic start generated code]*/

func itertools__tee_impl(ts *ThreadState, type_ *TypeObject, iterable Value) Value {
	state := itertools_get_module_state_by_cls(type_)
	return tee_fromiterable(ts, state, iterable)
}

func init() {
	tee_type = TypeObject{
		TpName:      "itertools._tee",
		specSlots:   true,
		TpBasicsize: 48, // sizeof(teeobject)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools__tee__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: tee_next,
		TpMethods: []PyMethodDef{
			{MlName: "__copy__", MlMeth: methNoargs(tee_copy), MlFlags: METH_NOARGS, MlDoc: teecopy_doc},
		},
		// orochi: tee_members' __weaklistoffset__, which gives a heap
		// type's tp_weaklistoffset (offsetof(teeobject, weakreflist)).
		TpWeaklistoffset: 32,
		TpNew:            itertools__tee,
		layout:           layoutOfWeak(0, func(o *teeobject) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&tee_type)
}

const itertools_tee__doc__ = "tee($module, iterable, n=2, /)\n" +
	"--\n" +
	"\n" +
	"Returns a tuple of n independent iterators."

// itertools_tee is tee(): the parsing that Argument Clinic generates.
func itertools_tee(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var iterable Value
	n := 2

	if !_PyArg_CheckPositional(ts, "tee", nargs, 1, 2) {
		goto exit
	}
	iterable = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		n = ival
		if n < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"n cannot be negative")
			goto exit
		}
	}
skip_optional:
	return_value = itertools_tee_impl(ts, module, iterable, n)

exit:
	return return_value
}

/*[clinic input]
itertools.tee
    iterable: object
    n: Py_ssize_t(allow_negative=False) = 2
    /
Returns a tuple of n independent iterators.
[clinic start generated code]*/

func itertools_tee_impl(ts *ThreadState, module, iterable Value, n int) Value {
	var i int
	var it, to Value
	var result *TupleObject

	// orochi: PyTuple_New with C's MemoryError (see itertools_PyTuple_New).
	result = itertools_PyTuple_New(ts, n)
	if result == nil {
		return NULL
	}
	if n == 0 {
		return result.value()
	}
	it = PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}

	state := itertools_get_module_state(ts, module)
	to = tee_fromiterable(ts, state, it)
	if to.IsNULL() {
		return NULL
	}

	PyTuple_SET_ITEM(result, 0, to)
	for i = 1; i < n; i++ {
		// orochi: the bounds of the Run are checked once in 1024 iterators.
		if i&1023 == 0 && _PyIter_CheckBounds(ts, 1024) != 0 {
			return NULL
		}
		to = tee_copy(ts, to)
		if to.IsNULL() {
			return NULL
		}
		PyTuple_SET_ITEM(result, i, to)
	}
	return result.value()
}

/* cycle object **************************************************************/

// cycleobject is a cycle.
type cycleobject struct {
	Object
	it    Value
	saved Value
	index int
	depth int32 // see iternest.go
}

// cycleobject_CAST returns the cycle op refers to.
func cycleobject_CAST(op Value) *cycleobject { return cast[cycleobject](op.O) }

const itertools_cycle__doc__ = "cycle(iterable, /)\n" +
	"--\n" +
	"\n" +
	"Return elements from the iterable until it is exhausted. Then repeat the sequence indefinitely."

// itertools_cycle is cycle.__new__: the parsing that Argument Clinic
// generates.
func itertools_cycle(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := find_state_by_type(type_).cycle_type
	var iterable Value

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "cycle", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "cycle", PyTuple_GET_SIZE(args), 1, 1) {
		goto exit
	}
	iterable = PyTuple_GET_ITEM(args, 0)
	return_value = itertools_cycle_impl(ts, type_, iterable)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.cycle.__new__
    iterable: object
    /
Return elements from the iterable until it is exhausted. Then repeat the sequence indefinitely.
[clinic start generated code]*/

func itertools_cycle_impl(ts *ThreadState, type_ *TypeObject, iterable Value) Value {
	var it, saved Value
	var lz *cycleobject

	/* Get iterator. */
	it = PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}

	saved = PyList_New(0).value()

	/* create cycleobject structure */
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = cycleobject_CAST(op)
	lz.depth = depth
	lz.it = it
	lz.saved = saved
	lz.index = -1

	return op
}

// cycle_next returns the next item of the cycle.
func cycle_next(ts *ThreadState, op Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	lz := cycleobject_CAST(op)
	var item Value

	index := lz.index // FT_ATOMIC_LOAD_SSIZE_RELAXED(lz->index)

	if index < 0 {
		item = PyIter_Next(ts, lz.it)
		if !item.IsNULL() {
			if PyList_Append(ts, lz.saved, item) != 0 {
				return NULL
			}
			return item
		}
		/* Note:  StopIteration is already cleared by PyIter_Next() */
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		index = 0
		lz.index = 0
		lz.it = NULL // Py_CLEAR(lz->it), as the build with the GIL does
	}
	saved := asList(lz.saved).ObItem
	if len(saved) == 0 {
		return NULL
	}
	if index < len(saved) {
		item = saved[index] // PyList_GetItemRef(lz->saved, index)
	} else {
		// Only when the list has lost items, which no program reaches (gcPrivateFields).
		item = PyList_GetItemRef(ts, lz.saved, index)
	}
	index++
	if index >= len(saved) {
		index = 0
	}
	lz.index = index // FT_ATOMIC_STORE_SSIZE_RELAXED(lz->index, index)
	return item
}

func init() {
	cycle_type = TypeObject{
		TpName:      "itertools.cycle",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(cycleobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_cycle__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: cycle_next,
		TpNew:      itertools_cycle,
		layout:     layoutOf[cycleobject](0),
	}
	registerStaticType(&cycle_type)
}

/* dropwhile object **********************************************************/

// dropwhileobject is a dropwhile.
type dropwhileobject struct {
	Object
	func_  Value
	it     Value
	start  int16
	checks bool  // see iternest.go
	depth  int32 // see iternest.go
}

// dropwhileobject_CAST returns the dropwhile op refers to.
func dropwhileobject_CAST(op Value) *dropwhileobject { return cast[dropwhileobject](op.O) }

const itertools_dropwhile__doc__ = "dropwhile(predicate, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Drop items from the iterable while predicate(item) is true.\n" +
	"\n" +
	"Afterwards, return every element until the iterable is exhausted."

// itertools_dropwhile is dropwhile.__new__: the parsing that Argument
// Clinic generates.
func itertools_dropwhile(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := find_state_by_type(type_).dropwhile_type
	var func_, seq Value

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "dropwhile", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "dropwhile", PyTuple_GET_SIZE(args), 2, 2) {
		goto exit
	}
	func_ = PyTuple_GET_ITEM(args, 0)
	seq = PyTuple_GET_ITEM(args, 1)
	return_value = itertools_dropwhile_impl(ts, type_, func_, seq)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.dropwhile.__new__
    predicate as func: object
    iterable as seq: object
    /
Drop items from the iterable while predicate(item) is true.

Afterwards, return every element until the iterable is exhausted.
[clinic start generated code]*/

func itertools_dropwhile_impl(ts *ThreadState, type_ *TypeObject, func_, seq Value) Value {
	var it Value
	var lz *dropwhileobject

	/* Get iterator. */
	it = PyObject_GetIter(ts, seq)
	if it.IsNULL() {
		return NULL
	}

	/* create dropwhileobject structure */
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = dropwhileobject_CAST(op)
	lz.depth = depth
	lz.func_ = func_
	lz.checks = call_iterates(func_)
	lz.it = it
	lz.start = 0

	return op
}

// dropwhile_next returns the next item after the ones dropped.
func dropwhile_next(ts *ThreadState, op Value) Value {
	lz := dropwhileobject_CAST(op)
	var item, good Value
	it := lz.it
	var ok int
	var iternext iternextfunc

	iternext = Py_TYPE(it).TpIternext
	for {
		if _Py_CheckVisit(ts) {
			return NULL
		}
		item = iternext(ts, it)
		if item.IsNULL() {
			return NULL
		}
		if lz.start == 1 {
			return item
		}

		if lz.checks && iterator_stack_check(ts, " while calling a Python object") < 0 {
			return NULL
		}
		good = PyObject_CallOneArg(ts, lz.func_, item)
		if good.IsNULL() {
			return NULL
		}
		ok = PyObject_IsTrue(ts, good)
		if ok == 0 {
			lz.start = 1
			return item
		}
		if ok < 0 {
			return NULL
		}
	}
}

func init() {
	dropwhile_type = TypeObject{
		TpName:      "itertools.dropwhile",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(dropwhileobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_dropwhile__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: dropwhile_next,
		TpNew:      itertools_dropwhile,
		layout:     layoutOf[dropwhileobject](0),
	}
	registerStaticType(&dropwhile_type)
}

/* takewhile object **********************************************************/

// takewhileobject is a takewhile.
type takewhileobject struct {
	Object
	func_  Value
	it     Value
	stop   int16
	checks bool  // see iternest.go
	depth  int32 // see iternest.go
}

// takewhileobject_CAST returns the takewhile op refers to.
func takewhileobject_CAST(op Value) *takewhileobject { return cast[takewhileobject](op.O) }

const itertools_takewhile__doc__ = "takewhile(predicate, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Return successive entries from an iterable as long as the predicate evaluates to true for each entry."

// itertools_takewhile is takewhile.__new__: the parsing that Argument
// Clinic generates.
func itertools_takewhile(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := find_state_by_type(type_).takewhile_type
	var func_, seq Value

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "takewhile", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "takewhile", PyTuple_GET_SIZE(args), 2, 2) {
		goto exit
	}
	func_ = PyTuple_GET_ITEM(args, 0)
	seq = PyTuple_GET_ITEM(args, 1)
	return_value = itertools_takewhile_impl(ts, type_, func_, seq)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.takewhile.__new__
    predicate as func: object
    iterable as seq: object
    /
Return successive entries from an iterable as long as the predicate evaluates to true for each entry.
[clinic start generated code]*/

func itertools_takewhile_impl(ts *ThreadState, type_ *TypeObject, func_, seq Value) Value {
	var it Value
	var lz *takewhileobject

	/* Get iterator. */
	it = PyObject_GetIter(ts, seq)
	if it.IsNULL() {
		return NULL
	}

	/* create takewhileobject structure */
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = takewhileobject_CAST(op)
	lz.depth = depth
	lz.func_ = func_
	lz.checks = call_iterates(func_)
	lz.it = it
	lz.stop = 0

	return op
}

// takewhile_next returns the next item while the predicate holds.
func takewhile_next(ts *ThreadState, op Value) Value {
	lz := takewhileobject_CAST(op)
	var item, good Value
	it := lz.it
	var ok int

	if _Py_CheckVisit(ts) {
		return NULL
	}
	if lz.stop == 1 {
		return NULL
	}

	item = Py_TYPE(it).TpIternext(ts, it)
	if item.IsNULL() {
		return NULL
	}

	if lz.checks && iterator_stack_check(ts, " while calling a Python object") < 0 {
		return NULL
	}
	good = PyObject_CallOneArg(ts, lz.func_, item)
	if good.IsNULL() {
		return NULL
	}
	ok = PyObject_IsTrue(ts, good)
	if ok > 0 {
		return item
	}
	if ok == 0 {
		lz.stop = 1
	}
	return NULL
}

func init() {
	takewhile_type = TypeObject{
		TpName:      "itertools.takewhile",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(takewhileobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_takewhile__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: takewhile_next,
		TpNew:      itertools_takewhile,
		layout:     layoutOf[takewhileobject](0),
	}
	registerStaticType(&takewhile_type)
}

/* islice object *************************************************************/

// isliceobject is an islice.
type isliceobject struct {
	Object
	it    Value
	next  int
	stop  int
	step  int
	cnt   int
	depth int32 // see iternest.go
}

// isliceobject_CAST returns the islice op refers to.
func isliceobject_CAST(op Value) *isliceobject { return cast[isliceobject](op.O) }

// islice_new is islice(iterable, stop) and islice(iterable, start, stop[,
// step]).
func islice_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var seq Value
	start, stop, step := 0, -1, 1
	var it, a1, a2, a3 Value
	var numargs int
	var lz *isliceobject

	st := find_state_by_type(type_)
	islice_type := st.islice_type
	if (type_ == islice_type || isFunc(type_.TpInit, islice_type.TpInit)) &&
		!_PyArg_NoKeywords(ts, "islice", kwds) {
		return NULL
	}

	if !PyArg_UnpackTuple(ts, args, "islice", 2, 4, &seq, &a1, &a2, &a3) {
		return NULL
	}

	numargs = PyTuple_Size(ts, args.value())
	if numargs == 2 {
		if !Is(a1, Py_None) {
			stop = PyNumber_AsSsize_t(ts, a1, PyExc_OverflowError)
			if stop == -1 {
				if PyErr_Occurred(ts) != nil {
					PyErr_Clear(ts)
				}
				PyErr_SetString(ts, PyExc_ValueError,
					"Stop argument for islice() must be None or "+
						"an integer: 0 <= x <= sys.maxsize.")
				return NULL
			}
		}
	} else {
		if !Is(a1, Py_None) {
			start = PyNumber_AsSsize_t(ts, a1, PyExc_OverflowError)
		}
		if start == -1 && PyErr_Occurred(ts) != nil {
			PyErr_Clear(ts)
		}
		if !Is(a2, Py_None) {
			stop = PyNumber_AsSsize_t(ts, a2, PyExc_OverflowError)
			if stop == -1 {
				if PyErr_Occurred(ts) != nil {
					PyErr_Clear(ts)
				}
				PyErr_SetString(ts, PyExc_ValueError,
					"Stop argument for islice() must be None or "+
						"an integer: 0 <= x <= sys.maxsize.")
				return NULL
			}
		}
	}
	if start < 0 || stop < -1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Indices for islice() must be None or "+
				"an integer: 0 <= x <= sys.maxsize.")
		return NULL
	}

	if !a3.IsNULL() {
		if !Is(a3, Py_None) {
			step = PyNumber_AsSsize_t(ts, a3, PyExc_OverflowError)
		}
		if step == -1 && PyErr_Occurred(ts) != nil {
			PyErr_Clear(ts)
		}
	}
	if step < 1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Step for islice() must be a positive integer or None.")
		return NULL
	}

	/* Get iterator. */
	it = PyObject_GetIter(ts, seq)
	if it.IsNULL() {
		return NULL
	}

	/* create isliceobject structure */
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = isliceobject_CAST(op)
	lz.depth = depth
	lz.it = it
	lz.next = start
	lz.stop = stop
	lz.step = step
	lz.cnt = 0

	return op
}

// islice_next returns the next item of the slice.
func islice_next(ts *ThreadState, op Value) Value {
	lz := isliceobject_CAST(op)
	var item Value
	it := lz.it
	stop := lz.stop
	var oldnext int
	var iternext iternextfunc

	if it.IsNULL() {
		return NULL
	}

	iternext = Py_TYPE(it).TpIternext
	for lz.cnt < lz.next {
		item = iternext(ts, it)
		if item.IsNULL() {
			goto empty
		}
		lz.cnt++
	}
	if stop != -1 && lz.cnt >= stop {
		goto empty
	}
	item = iternext(ts, it)
	if item.IsNULL() {
		goto empty
	}
	lz.cnt++
	oldnext = lz.next
	/* The (size_t) cast below avoids the danger of undefined
	   behaviour from signed integer overflow. */
	lz.next = int(uint(lz.next) + uint(lz.step))
	if lz.next < oldnext || (stop != -1 && lz.next > stop) {
		lz.next = stop
	}
	return item

empty:
	lz.it = NULL
	return NULL
}

const islice_doc = "islice(iterable, stop) --> islice object\n" +
	"islice(iterable, start, stop[, step]) --> islice object\n" +
	"\n" +
	"Return an iterator whose next() method returns selected values from an\n" +
	"iterable.  If start is specified, will skip all preceding elements;\n" +
	"otherwise, start defaults to zero.  Step defaults to one.  If\n" +
	"specified as another value, step determines how many values are\n" +
	"skipped between successive calls.  Works like a slice() on a list\n" +
	"but returns an iterator."

func init() {
	islice_type = TypeObject{
		TpName:      "itertools.islice",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(isliceobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      islice_doc,
		TpIter:     PyObject_SelfIter,
		TpIternext: islice_next,
		TpNew:      islice_new,
		layout:     layoutOf[isliceobject](0),
	}
	registerStaticType(&islice_type)
}

/* starmap object ************************************************************/

// starmapobject is a starmap.
type starmapobject struct {
	Object
	func_  Value
	it     Value
	depth  int32 // see iternest.go
	checks bool  // see iternest.go
}

// starmapobject_CAST returns the starmap op refers to.
func starmapobject_CAST(op Value) *starmapobject { return cast[starmapobject](op.O) }

const itertools_starmap__doc__ = "starmap(function, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Return an iterator whose values are returned from the function evaluated with an argument tuple taken from the given sequence."

// itertools_starmap is starmap.__new__: the parsing that Argument Clinic
// generates.
func itertools_starmap(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := find_state_by_type(type_).starmap_type
	var func_, seq Value

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "starmap", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "starmap", PyTuple_GET_SIZE(args), 2, 2) {
		goto exit
	}
	func_ = PyTuple_GET_ITEM(args, 0)
	seq = PyTuple_GET_ITEM(args, 1)
	return_value = itertools_starmap_impl(ts, type_, func_, seq)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.starmap.__new__
    function as func: object
    iterable as seq: object
    /
Return an iterator whose values are returned from the function evaluated with an argument tuple taken from the given sequence.
[clinic start generated code]*/

func itertools_starmap_impl(ts *ThreadState, type_ *TypeObject, func_, seq Value) Value {
	var it Value
	var lz *starmapobject

	/* Get iterator. */
	it = PyObject_GetIter(ts, seq)
	if it.IsNULL() {
		return NULL
	}

	/* create starmapobject structure */
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = starmapobject_CAST(op)
	lz.depth = depth
	lz.func_ = func_
	lz.checks = call_iterates(func_)
	lz.it = it

	return op
}

// starmap_next returns the function's result for the next argument tuple.
func starmap_next(ts *ThreadState, op Value) Value {
	lz := starmapobject_CAST(op)
	var args, result Value
	it := lz.it

	if _Py_CheckVisit(ts) {
		return NULL
	}
	args = Py_TYPE(it).TpIternext(ts, it)
	if args.IsNULL() {
		return NULL
	}
	if !PyTuple_CheckExact(args) {
		if iterator_stack_check(ts, " while calling a Python object") < 0 {
			return NULL
		}
		newargs := PySequence_Tuple(ts, args)
		if newargs.IsNULL() {
			return NULL
		}
		args = newargs
	}
	if lz.checks && iterator_stack_check(ts, " while calling a Python object") < 0 {
		return NULL
	}
	result = PyObject_Call(ts, lz.func_, asTuple(args), nil)
	return result
}

func init() {
	starmap_type = TypeObject{
		TpName:      "itertools.starmap",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(starmapobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_starmap__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: starmap_next,
		TpNew:      itertools_starmap,
		layout:     layoutOf[starmapobject](0),
	}
	registerStaticType(&starmap_type)
}

/* chain object **************************************************************/

// chainobject is a chain.
type chainobject struct {
	Object
	source Value /* Iterator over input iterables */
	active Value /* Currently running input iterator */
	depth  int32 // see iternest.go
	nested bool  // active has a depth
	guard  bool  // see iterator_guard
}

// chainobject_CAST returns the chain op refers to.
func chainobject_CAST(op Value) *chainobject { return cast[chainobject](op.O) }

// chain_new_internal returns a new chain of the iterables of source.
func chain_new_internal(ts *ThreadState, type_ *TypeObject, source Value) Value {
	var lz *chainobject

	depth, source := iterator_depth_over(ts, source)
	if depth < 0 {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = chainobject_CAST(op)
	lz.depth = depth

	lz.source = source
	lz.active = NULL
	return op
}

// chain_new is chain(*iterables).
func chain_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var source Value

	state := find_state_by_type(type_)
	chain_type := state.chain_type
	if (type_ == chain_type || isFunc(type_.TpInit, chain_type.TpInit)) &&
		!_PyArg_NoKeywords(ts, "chain", kwds) {
		return NULL
	}

	source = PyObject_GetIter(ts, args.value())
	if source.IsNULL() {
		return NULL
	}

	return chain_new_internal(ts, type_, source)
}

const itertools_chain_from_iterable__doc__ = "from_iterable($type, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Alternative chain() constructor taking a single iterable argument that evaluates lazily."

// itertools_chain_from_iterable is chain.from_iterable(): the code that
// Argument Clinic generates.
func itertools_chain_from_iterable(ts *ThreadState, type_, arg Value) Value {
	return_value := NULL

	return_value = itertools_chain_from_iterable_impl(ts, asType(type_), arg)

	return return_value
}

/*[clinic input]
@classmethod
itertools.chain.from_iterable
    iterable as arg: object
    /
Alternative chain() constructor taking a single iterable argument that evaluates lazily.
[clinic start generated code]*/

func itertools_chain_from_iterable_impl(ts *ThreadState, type_ *TypeObject, arg Value) Value {
	var source Value

	source = PyObject_GetIter(ts, arg)
	if source.IsNULL() {
		return NULL
	}

	return chain_new_internal(ts, type_, source)
}

// chain_next returns the next item of the current iterable, moving to the
// next iterable when it ends.
func chain_next(ts *ThreadState, op Value) Value {
	lz := chainobject_CAST(op)
	var item Value

	/* lz->source is the iterator of iterables. If it's NULL, we've already
	 * consumed them all. lz->active is the current iterator. If it's NULL,
	 * we should grab a new one from lz->source. */
	for !lz.source.IsNULL() {
		if lz.active.IsNULL() {
			iterable := PyIter_Next(ts, lz.source)
			if iterable.IsNULL() {
				lz.source = NULL
				return NULL /* no more input sources */
			}
			lz.active = PyObject_GetIter(ts, iterable)
			if lz.active.IsNULL() {
				lz.source = NULL
				return NULL /* input not iterable */
			}
			lz.nested = iterator_depth(lz.active) != 0
		}
		if lz.nested {
			item = chain_next_nested(ts, lz)
			if lz.guard {
				return item
			}
		} else {
			item = Py_TYPE(lz.active).TpIternext(ts, lz.active)
		}
		if !item.IsNULL() {
			return item
		}
		if PyErr_Occurred(ts) != nil {
			if PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
				PyErr_Clear(ts)
			} else {
				return NULL /* input raised an exception */
			}
		}
		/* lz->active is consumed, try with the next iterable. */
		lz.active = NULL
		// orochi: the same long list can be the next iterable a million times.
		if _Py_CheckVisit(ts) {
			return NULL
		}
	}
	/* Everything had been consumed already. */
	return NULL
}

// chain_next_nested returns the next item of the iterator over iterators that
// lz has come to. orochi: see iternest.go.
func chain_next_nested(ts *ThreadState, lz *chainobject) Value {
	where := " in a chain of iterators"
	if lz.guard {
		where = " in nested iterators"
	}
	if iterator_stack_check(ts, where) < 0 {
		return NULL
	}
	return Py_TYPE(lz.active).TpIternext(ts, lz.active)
}

const chain_doc = "chain(*iterables)\n" +
	"--\n" +
	"\n" +
	"Return a chain object whose .__next__() method returns elements from the\n" +
	"first iterable until it is exhausted, then elements from the next\n" +
	"iterable, until all of the iterables are exhausted."

const chain_class_getitem_doc = "chain is generic over the type of its contents.\n" +
	"This is the union of the types of the input iterable contents."

func init() {
	chain_type = TypeObject{
		TpName:      "itertools.chain",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(chainobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      chain_doc,
		TpIter:     PyObject_SelfIter,
		TpIternext: chain_next,
		TpMethods: []PyMethodDef{
			// ITERTOOLS_CHAIN_FROM_ITERABLE_METHODDEF
			{MlName: "from_iterable", MlMeth: methO(itertools_chain_from_iterable), MlFlags: METH_O | METH_CLASS,
				MlDoc: itertools_chain_from_iterable__doc__},
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: chain_class_getitem_doc},
		},
		TpNew:  chain_new,
		layout: layoutOf[chainobject](0),
	}
	registerStaticType(&chain_type)
}

/* product object ************************************************************/

// productobject is a product.
type productobject struct {
	Object
	pools   Value /* tuple of pool tuples */
	indices []int /* one index per pool */
	result  Value /* most recently returned result tuple */
	stopped int   /* set to 1 when the iterator is exhausted */
}

// productobject_CAST returns the product op refers to.
func productobject_CAST(op Value) *productobject { return cast[productobject](op.O) }

// product_new is product(*iterables, repeat=1).
func product_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var lz *productobject
	var nargs, npools int
	repeat := 1
	var pools *TupleObject
	var indices []int
	var i int
	var op Value

	if kwds != nil {
		kwlist := []string{"repeat"}
		tmpargs := PyTuple_New(0)
		if !PyArg_ParseTupleAndKeywords(ts, tmpargs, kwds, "|n:product",
			kwlist, &repeat) {
			return NULL
		}
		if repeat < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"repeat argument cannot be negative")
			return NULL
		}
	}

	if repeat == 0 {
		nargs = 0
	} else {
		nargs = PyTuple_GET_SIZE(args)
		if uint(nargs) > uint(maxSsize)/8/uint(repeat) { // PY_SSIZE_T_MAX/sizeof(Py_ssize_t)/repeat
			PyErr_SetString(ts, PyExc_OverflowError, "repeat argument too large")
			return NULL
		}
	}
	npools = nargs * repeat

	indices = itertools_PyMem_New(npools)
	if indices == nil {
		PyErr_NoMemory(ts)
		goto error
	}

	// orochi: PyTuple_New with C's MemoryError (see itertools_PyTuple_New).
	pools = itertools_PyTuple_New(ts, npools)
	if pools == nil {
		goto error
	}

	for i = 0; i < nargs; i++ {
		item := PyTuple_GET_ITEM(args, i)
		pool := PySequence_Tuple(ts, item)
		if pool.IsNULL() {
			goto error
		}
		PyTuple_SET_ITEM(pools, i, pool)
		indices[i] = 0
	}
	for ; i < npools; i++ {
		pool := PyTuple_GET_ITEM(pools, i-nargs)
		PyTuple_SET_ITEM(pools, i, pool)
		indices[i] = 0
	}

	/* create productobject structure */
	op = PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = productobject_CAST(op)

	lz.pools = pools.value()
	lz.indices = indices
	lz.result = NULL
	lz.stopped = 0

	return op

error:
	return NULL
}

// product_sizeof is product.__sizeof__().
func product_sizeof(ts *ThreadState, op Value) Value {
	lz := productobject_CAST(op)
	res := uint(Py_TYPE(op).TpBasicsize)                 // _PyObject_SIZE(Py_TYPE(lz))
	res += uint(PyTuple_GET_SIZE(asTuple(lz.pools))) * 8 // sizeof(Py_ssize_t)
	return PyLong_FromSize_t(res)
}

const sizeof_doc = "Returns size in memory, in bytes."

// product_next returns the next tuple of the product.
func product_next(ts *ThreadState, op Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	lz := productobject_CAST(op)
	var pool *TupleObject
	var elem Value
	pools := asTuple(lz.pools)
	result := lz.result
	npools := PyTuple_GET_SIZE(pools)
	var i int

	if lz.stopped != 0 {
		return NULL
	}

	if result.IsNULL() {
		/* On the first pass, return an initial tuple filled with the
		   first element from each pool. */
		t := itertools_PyTuple_New(ts, npools)
		if t == nil {
			goto empty
		}
		result = t.value()
		lz.result = result
		for i = 0; i < npools; i++ {
			pool = asTuple(PyTuple_GET_ITEM(pools, i))
			if PyTuple_GET_SIZE(pool) == 0 {
				goto empty
			}
			elem = PyTuple_GET_ITEM(pool, 0)
			PyTuple_SET_ITEM(t, i, elem)
		}
	} else {
		indices := lz.indices

		/* Copy the previous result tuple or re-use it if available */
		// orochi: the copy, as the tuple is never known to be unique (see
		// the file's comment).
		{
			old_result := result
			result = _PyTuple_FromArray(asTuple(old_result).ObItem[:npools]).value()
			lz.result = result
		}
		/* Now, we've got the only copy so we can update it in-place */
		t := asTuple(result)

		/* Update the pool indices right-to-left.  Only advance to the
		   next pool when the previous one rolls-over */
		for i = npools - 1; i >= 0; i-- {
			pool = asTuple(PyTuple_GET_ITEM(pools, i))
			indices[i]++
			if indices[i] == PyTuple_GET_SIZE(pool) {
				/* Roll-over and advance to next pool */
				indices[i] = 0
				elem = PyTuple_GET_ITEM(pool, 0)
				PyTuple_SET_ITEM(t, i, elem)
			} else {
				/* No rollover. Just increment and stop here. */
				elem = PyTuple_GET_ITEM(pool, indices[i])
				PyTuple_SET_ITEM(t, i, elem)
				break
			}
		}

		/* If i is negative, then the indices have all rolled-over
		   and we're done. */
		if i < 0 {
			goto empty
		}
	}

	return result

empty:
	lz.stopped = 1
	return NULL
}

const product_doc = "product(*iterables, repeat=1)\n" +
	"--\n" +
	"\n" +
	"Cartesian product of input iterables.  Equivalent to nested for-loops.\n" +
	"\n" +
	"For example, product(A, B) returns the same as:  ((x,y) for x in A for y in B).\n" +
	"The leftmost iterators are in the outermost for-loop, so the output tuples\n" +
	"cycle in a manner similar to an odometer (with the rightmost element changing\n" +
	"on every iteration).\n" +
	"\n" +
	"To compute the product of an iterable with itself, specify the number\n" +
	"of repetitions with the optional repeat keyword argument. For example,\n" +
	"product(A, repeat=4) means the same as product(A, A, A, A).\n" +
	"\n" +
	"product('ab', range(3)) --> ('a',0) ('a',1) ('a',2) ('b',0) ('b',1) ('b',2)\n" +
	"product((0,1), (0,1), (0,1)) --> (0,0,0) (0,0,1) (0,1,0) (0,1,1) (1,0,0) ..."

func init() {
	product_type = TypeObject{
		TpName:      "itertools.product",
		specSlots:   true,
		TpBasicsize: 48, // sizeof(productobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      product_doc,
		TpIter:     PyObject_SelfIter,
		TpIternext: product_next,
		TpMethods: []PyMethodDef{
			{MlName: "__sizeof__", MlMeth: methNoargs(product_sizeof), MlFlags: METH_NOARGS, MlDoc: sizeof_doc},
		},
		TpNew:  product_new,
		layout: layoutOf[productobject](0),
	}
	registerStaticType(&product_type)
}

/* combinations object *******************************************************/

// combinationsobject is a combinations.
type combinationsobject struct {
	Object
	pool    Value /* input converted to a tuple */
	indices []int /* one index per result element */
	result  Value /* most recently returned result tuple */
	r       int   /* size of result tuple */
	stopped int   /* set to 1 when the iterator is exhausted */
}

// combinationsobject_CAST returns the combinations op refers to.
func combinationsobject_CAST(op Value) *combinationsobject {
	return cast[combinationsobject](op.O)
}

const itertools_combinations__doc__ = "combinations(iterable, r)\n" +
	"--\n" +
	"\n" +
	"Return successive r-length combinations of elements in the iterable.\n" +
	"\n" +
	"combinations(range(4), 3) --> (0,1,2), (0,1,3), (0,2,3), (1,2,3)"

var itertools_combinations_parser = _PyArg_Parser{keywords: []string{"iterable", "r"}, fname: "combinations"}

// itertools_combinations is combinations.__new__: the parsing that
// Argument Clinic generates.
func itertools_combinations(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	var iterable Value
	var r int

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &itertools_combinations_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	iterable = fastargs[0]
	{
		ival := -1
		iobj := _PyNumber_Index(ts, fastargs[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		r = ival
		if r < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"r cannot be negative")
			goto exit
		}
	}
	return_value = itertools_combinations_impl(ts, type_, iterable, r)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.combinations.__new__
    iterable: object
    r: Py_ssize_t(allow_negative=False)
Return successive r-length combinations of elements in the iterable.

combinations(range(4), 3) --> (0,1,2), (0,1,3), (0,2,3), (1,2,3)
[clinic start generated code]*/

func itertools_combinations_impl(ts *ThreadState, type_ *TypeObject, iterable Value, r int) Value {
	var co *combinationsobject
	var n int
	var pool Value
	var indices []int
	var i int
	var op Value

	pool = PySequence_Tuple(ts, iterable)
	if pool.IsNULL() {
		goto error
	}
	n = PyTuple_GET_SIZE(asTuple(pool))

	indices = itertools_PyMem_New(r)
	if indices == nil {
		PyErr_NoMemory(ts)
		goto error
	}

	for i = 0; i < r; i++ {
		indices[i] = i
	}

	/* create combinationsobject structure */
	op = PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	co = combinationsobject_CAST(op)

	co.pool = pool
	co.indices = indices
	co.result = NULL
	co.r = r
	co.stopped = b2i(r > n)

	return op

error:
	return NULL
}

// combinations_sizeof is combinations.__sizeof__().
func combinations_sizeof(ts *ThreadState, op Value) Value {
	co := combinationsobject_CAST(op)
	res := uint(Py_TYPE(op).TpBasicsize) // _PyObject_SIZE(Py_TYPE(co))
	res += uint(co.r) * 8                // sizeof(Py_ssize_t)
	return PyLong_FromSize_t(res)
}

// combinations_next returns the next combination.
func combinations_next(ts *ThreadState, op Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	co := combinationsobject_CAST(op)
	var elem Value
	pool := asTuple(co.pool)
	indices := co.indices
	result := co.result
	n := PyTuple_GET_SIZE(pool)
	r := co.r
	var i, j, index int
	var t *TupleObject

	if co.stopped != 0 {
		return NULL
	}

	if result.IsNULL() {
		/* On the first pass, initialize result tuple using the indices */
		t = itertools_PyTuple_New(ts, r)
		if t == nil {
			goto empty
		}
		result = t.value()
		co.result = result
		for i = 0; i < r; i++ {
			index = indices[i]
			elem = PyTuple_GET_ITEM(pool, index)
			PyTuple_SET_ITEM(t, i, elem)
		}
	} else {
		/* Copy the previous result tuple or re-use it if available */
		// orochi: the copy, as the tuple is never known to be unique (see
		// the file's comment).
		{
			old_result := result
			result = _PyTuple_FromArray(asTuple(old_result).ObItem[:r]).value()
			co.result = result
		}
		/* Now, we've got the only copy so we can update it in-place
		 * CPython's empty tuple is a singleton and cached in
		 * PyTuple's freelist.
		 */
		t = asTuple(result)

		/* Scan indices right-to-left until finding one that is not
		   at its maximum (i + n - r). */
		for i = r - 1; i >= 0 && indices[i] == i+n-r; i-- {
		}

		/* If i is negative, then the indices are all at
		   their maximum value and we're done. */
		if i < 0 {
			goto empty
		}

		/* Increment the current index which we know is not at its
		   maximum.  Then move back to the right setting each index
		   to its lowest possible value (one higher than the index
		   to its left -- this maintains the sort order invariant). */
		indices[i]++
		for j = i + 1; j < r; j++ {
			indices[j] = indices[j-1] + 1
		}

		/* Update the result tuple for the new indices
		   starting with i, the leftmost index that changed */
		for ; i < r; i++ {
			index = indices[i]
			elem = PyTuple_GET_ITEM(pool, index)
			PyTuple_SET_ITEM(t, i, elem)
		}
	}

	return result

empty:
	co.stopped = 1
	return NULL
}

func init() {
	combinations_type = TypeObject{
		TpName:      "itertools.combinations",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(combinationsobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_combinations__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: combinations_next,
		TpMethods: []PyMethodDef{
			{MlName: "__sizeof__", MlMeth: methNoargs(combinations_sizeof), MlFlags: METH_NOARGS, MlDoc: sizeof_doc},
		},
		TpNew:  itertools_combinations,
		layout: layoutOf[combinationsobject](0),
	}
	registerStaticType(&combinations_type)
}

/* combinations with replacement object **************************************/

/* Equivalent to:

   def combinations_with_replacement(iterable, r):
       "combinations_with_replacement('ABC', 2) --> AA AB AC BB BC CC"
       # number items returned:  (n+r-1)! / r! / (n-1)!
       pool = tuple(iterable)
       n = len(pool)
       indices = [0] * r
       yield tuple(pool[i] for i in indices)
       while 1:
           for i in reversed(range(r)):
               if indices[i] != n - 1:
                   break
           else:
               return
           indices[i:] = [indices[i] + 1] * (r - i)
           yield tuple(pool[i] for i in indices)

   def combinations_with_replacement2(iterable, r):
       'Alternate version that filters from product()'
       pool = tuple(iterable)
       n = len(pool)
       for indices in product(range(n), repeat=r):
           if sorted(indices) == list(indices):
               yield tuple(pool[i] for i in indices)
*/

// cwrobject is a combinations_with_replacement.
type cwrobject struct {
	Object
	pool    Value /* input converted to a tuple */
	indices []int /* one index per result element */
	result  Value /* most recently returned result tuple */
	r       int   /* size of result tuple */
	stopped int   /* set to 1 when the cwr iterator is exhausted */
}

// cwrobject_CAST returns the combinations_with_replacement op refers to.
func cwrobject_CAST(op Value) *cwrobject { return cast[cwrobject](op.O) }

const itertools_combinations_with_replacement__doc__ = "combinations_with_replacement(iterable, r)\n" +
	"--\n" +
	"\n" +
	"Return successive r-length combinations of elements in the iterable allowing individual elements to have successive repeats.\n" +
	"\n" +
	"combinations_with_replacement('ABC', 2) --> ('A','A'), ('A','B'), ('A','C'), ('B','B'), ('B','C'), ('C','C')"

var itertools_combinations_with_replacement_parser = _PyArg_Parser{keywords: []string{"iterable", "r"},
	fname: "combinations_with_replacement"}

// itertools_combinations_with_replacement is
// combinations_with_replacement.__new__: the parsing that Argument Clinic
// generates.
func itertools_combinations_with_replacement(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	var iterable Value
	var r int

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &itertools_combinations_with_replacement_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	iterable = fastargs[0]
	{
		ival := -1
		iobj := _PyNumber_Index(ts, fastargs[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		r = ival
		if r < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"r cannot be negative")
			goto exit
		}
	}
	return_value = itertools_combinations_with_replacement_impl(ts, type_, iterable, r)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.combinations_with_replacement.__new__
    iterable: object
    r: Py_ssize_t(allow_negative=False)
Return successive r-length combinations of elements in the iterable allowing individual elements to have successive repeats.

combinations_with_replacement('ABC', 2) --> ('A','A'), ('A','B'), ('A','C'), ('B','B'), ('B','C'), ('C','C')
[clinic start generated code]*/

func itertools_combinations_with_replacement_impl(ts *ThreadState, type_ *TypeObject,
	iterable Value, r int) Value {
	var co *cwrobject
	var n int
	var pool Value
	var indices []int
	var i int
	var op Value

	pool = PySequence_Tuple(ts, iterable)
	if pool.IsNULL() {
		goto error
	}
	n = PyTuple_GET_SIZE(asTuple(pool))

	indices = itertools_PyMem_New(r)
	if indices == nil {
		PyErr_NoMemory(ts)
		goto error
	}

	for i = 0; i < r; i++ {
		indices[i] = 0
	}

	/* create cwrobject structure */
	op = PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	co = cwrobject_CAST(op)

	co.pool = pool
	co.indices = indices
	co.result = NULL
	co.r = r
	co.stopped = b2i(n == 0 && r != 0) // !n && r

	return op

error:
	return NULL
}

// cwr_sizeof is combinations_with_replacement.__sizeof__().
func cwr_sizeof(ts *ThreadState, op Value) Value {
	co := cwrobject_CAST(op)
	res := uint(Py_TYPE(op).TpBasicsize) // _PyObject_SIZE(Py_TYPE(co))
	res += uint(co.r) * 8                // sizeof(Py_ssize_t)
	return PyLong_FromSize_t(res)
}

// cwr_next returns the next combination with replacement.
func cwr_next(ts *ThreadState, op Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	co := cwrobject_CAST(op)
	var elem Value
	pool := asTuple(co.pool)
	indices := co.indices
	result := co.result
	n := PyTuple_GET_SIZE(pool)
	r := co.r
	var i, index int
	var t *TupleObject

	if co.stopped != 0 {
		return NULL
	}

	if result.IsNULL() {
		/* On the first pass, initialize result tuple with pool[0] */
		t = itertools_PyTuple_New(ts, r)
		if t == nil {
			goto empty
		}
		result = t.value()
		co.result = result
		if n > 0 {
			elem = PyTuple_GET_ITEM(pool, 0)
			for i = 0; i < r; i++ {
				PyTuple_SET_ITEM(t, i, elem)
			}
		}
	} else {
		/* Copy the previous result tuple or re-use it if available */
		// orochi: the copy, as the tuple is never known to be unique (see
		// the file's comment).
		{
			old_result := result
			result = _PyTuple_FromArray(asTuple(old_result).ObItem[:r]).value()
			co.result = result
		}
		/* Now, we've got the only copy so we can update it in-place CPython's
		   empty tuple is a singleton and cached in PyTuple's freelist. */
		t = asTuple(result)

		/* Scan indices right-to-left until finding one that is not
		 * at its maximum (n-1). */
		for i = r - 1; i >= 0 && indices[i] == n-1; i-- {
		}

		/* If i is negative, then the indices are all at
		   their maximum value and we're done. */
		if i < 0 {
			goto empty
		}

		/* Increment the current index which we know is not at its
		   maximum.  Then set all to the right to the same value. */
		index = indices[i] + 1
		elem = PyTuple_GET_ITEM(pool, index)
		for ; i < r; i++ {
			indices[i] = index
			PyTuple_SET_ITEM(t, i, elem)
		}
	}

	return result

empty:
	co.stopped = 1
	return NULL
}

func init() {
	cwr_type = TypeObject{
		TpName:      "itertools.combinations_with_replacement",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(cwrobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_combinations_with_replacement__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: cwr_next,
		TpMethods: []PyMethodDef{
			{MlName: "__sizeof__", MlMeth: methNoargs(cwr_sizeof), MlFlags: METH_NOARGS, MlDoc: sizeof_doc},
		},
		TpNew:  itertools_combinations_with_replacement,
		layout: layoutOf[cwrobject](0),
	}
	registerStaticType(&cwr_type)
}

/* permutations object ********************************************************

def permutations(iterable, r=None):
    # permutations('ABCD', 2) --> AB AC AD BA BC BD CA CB CD DA DB DC
    # permutations(range(3)) --> 012 021 102 120 201 210
    pool = tuple(iterable)
    n = len(pool)
    r = n if r is None else r
    if r > n:
        return
    indices = list(range(n))
    cycles = list(range(n, n-r, -1))
    yield tuple(pool[i] for i in indices[:r])
    while n:
        for i in reversed(range(r)):
            cycles[i] -= 1
            if cycles[i] == 0:
                indices[i:] = indices[i+1:] + indices[i:i+1]
                cycles[i] = n - i
            else:
                j = cycles[i]
                indices[i], indices[-j] = indices[-j], indices[i]
                yield tuple(pool[i] for i in indices[:r])
                break
        else:
            return
*/

// permutationsobject is a permutations.
type permutationsobject struct {
	Object
	pool    Value /* input converted to a tuple */
	indices []int /* one index per element in the pool */
	cycles  []int /* one rollover counter per element in the result */
	result  Value /* most recently returned result tuple */
	r       int   /* size of result tuple */
	stopped int   /* set to 1 when the iterator is exhausted */
}

// permutationsobject_CAST returns the permutations op refers to.
func permutationsobject_CAST(op Value) *permutationsobject {
	return cast[permutationsobject](op.O)
}

const itertools_permutations__doc__ = "permutations(iterable, r=None)\n" +
	"--\n" +
	"\n" +
	"Return successive r-length permutations of elements in the iterable.\n" +
	"\n" +
	"permutations(range(3), 2) --> (0,1), (0,2), (1,0), (1,2), (2,0), (2,1)"

var itertools_permutations_parser = _PyArg_Parser{keywords: []string{"iterable", "r"}, fname: "permutations"}

// itertools_permutations is permutations.__new__: the parsing that
// Argument Clinic generates.
func itertools_permutations(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 1
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var iterable Value
	robj := Py_None

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &itertools_permutations_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	iterable = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	robj = fastargs[1]
skip_optional_pos:
	return_value = itertools_permutations_impl(ts, type_, iterable, robj)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.permutations.__new__
    iterable: object
    r as robj: object = None
Return successive r-length permutations of elements in the iterable.

permutations(range(3), 2) --> (0,1), (0,2), (1,0), (1,2), (2,0), (2,1)
[clinic start generated code]*/

func itertools_permutations_impl(ts *ThreadState, type_ *TypeObject, iterable, robj Value) Value {
	var po *permutationsobject
	var n int
	var r int
	var pool Value
	var indices []int
	var cycles []int
	var i int
	var op Value

	pool = PySequence_Tuple(ts, iterable)
	if pool.IsNULL() {
		goto error
	}
	n = PyTuple_GET_SIZE(asTuple(pool))

	r = n
	if !Is(robj, Py_None) {
		if !PyLong_Check(robj) {
			PyErr_SetString(ts, PyExc_TypeError, "Expected int as r")
			goto error
		}
		r = PyLong_AsSsize_t(ts, robj)
		if r == -1 && PyErr_Occurred(ts) != nil {
			goto error
		}
	}
	if r < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "r must be non-negative")
		goto error
	}

	indices = itertools_PyMem_New(n)
	cycles = itertools_PyMem_New(r)
	if indices == nil || cycles == nil {
		PyErr_NoMemory(ts)
		goto error
	}

	for i = 0; i < n; i++ {
		indices[i] = i
	}
	for i = 0; i < r; i++ {
		cycles[i] = n - i
	}

	/* create permutationsobject structure */
	op = PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	po = permutationsobject_CAST(op)

	po.pool = pool
	po.indices = indices
	po.cycles = cycles
	po.result = NULL
	po.r = r
	po.stopped = b2i(r > n)

	return op

error:
	return NULL
}

// permutations_sizeof is permutations.__sizeof__().
func permutations_sizeof(ts *ThreadState, op Value) Value {
	po := permutationsobject_CAST(op)
	res := uint(Py_TYPE(op).TpBasicsize)                // _PyObject_SIZE(Py_TYPE(po))
	res += uint(PyTuple_GET_SIZE(asTuple(po.pool))) * 8 // sizeof(Py_ssize_t)
	res += uint(po.r) * 8                               // sizeof(Py_ssize_t)
	return PyLong_FromSize_t(res)
}

// permutations_next returns the next permutation.
func permutations_next(ts *ThreadState, op Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	po := permutationsobject_CAST(op)
	var elem Value
	pool := asTuple(po.pool)
	indices := po.indices
	cycles := po.cycles
	result := po.result
	n := PyTuple_GET_SIZE(pool)
	r := po.r
	var i, j, k, index int
	var t *TupleObject

	if po.stopped != 0 {
		return NULL
	}

	if result.IsNULL() {
		/* On the first pass, initialize result tuple using the indices */
		t = itertools_PyTuple_New(ts, r)
		if t == nil {
			goto empty
		}
		result = t.value()
		po.result = result
		for i = 0; i < r; i++ {
			index = indices[i]
			elem = PyTuple_GET_ITEM(pool, index)
			PyTuple_SET_ITEM(t, i, elem)
		}
	} else {
		if n == 0 {
			goto empty
		}

		/* Copy the previous result tuple or re-use it if available */
		// orochi: the copy, as the tuple is never known to be unique (see
		// the file's comment).
		{
			old_result := result
			result = _PyTuple_FromArray(asTuple(old_result).ObItem[:r]).value()
			po.result = result
		}
		/* Now, we've got the only copy so we can update it in-place */
		t = asTuple(result)

		/* Decrement rightmost cycle, moving leftward upon zero rollover */
		for i = r - 1; i >= 0; i-- {
			cycles[i] -= 1
			if cycles[i] == 0 {
				/* rotatation: indices[i:] = indices[i+1:] + indices[i:i+1] */
				index = indices[i]
				for j = i; j < n-1; j++ {
					indices[j] = indices[j+1]
				}
				indices[n-1] = index
				cycles[i] = n - i
			} else {
				j = cycles[i]
				index = indices[i]
				indices[i] = indices[n-j]
				indices[n-j] = index

				for k = i; k < r; k++ {
					/* start with i, the leftmost element that changed */
					/* yield tuple(pool[k] for k in indices[:r]) */
					index = indices[k]
					elem = PyTuple_GET_ITEM(pool, index)
					PyTuple_SET_ITEM(t, k, elem)
				}
				break
			}
		}
		/* If i is negative, then the cycles have all
		   rolled-over and we're done. */
		if i < 0 {
			goto empty
		}
	}
	return result

empty:
	po.stopped = 1
	return NULL
}

func init() {
	permutations_type = TypeObject{
		TpName:      "itertools.permutations",
		specSlots:   true,
		TpBasicsize: 64, // sizeof(permutationsobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_permutations__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: permutations_next,
		TpMethods: []PyMethodDef{ // permuations_methods
			{MlName: "__sizeof__", MlMeth: methNoargs(permutations_sizeof), MlFlags: METH_NOARGS, MlDoc: sizeof_doc},
		},
		TpNew:  itertools_permutations,
		layout: layoutOf[permutationsobject](0),
	}
	registerStaticType(&permutations_type)
}

/* accumulate object ********************************************************/

// accumulateobject is an accumulate.
type accumulateobject struct {
	Object
	total   Value
	it      Value
	binop   Value
	initial Value
	state   *itertools_state
	depth   int32 // see iternest.go
}

// accumulateobject_CAST returns the accumulate op refers to.
func accumulateobject_CAST(op Value) *accumulateobject { return cast[accumulateobject](op.O) }

const itertools_accumulate__doc__ = "accumulate(iterable, func=None, *, initial=None)\n" +
	"--\n" +
	"\n" +
	"Return series of accumulated sums (or other binary function results)."

var itertools_accumulate_parser = _PyArg_Parser{keywords: []string{"iterable", "func", "initial"}, fname: "accumulate"}

// itertools_accumulate is accumulate.__new__: the parsing that Argument
// Clinic generates.
func itertools_accumulate(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [3]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 1
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var iterable Value
	binop := Py_None
	initial := Py_None

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &itertools_accumulate_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	iterable = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[1].IsNULL() {
		binop = fastargs[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	initial = fastargs[2]
skip_optional_kwonly:
	return_value = itertools_accumulate_impl(ts, type_, iterable, binop, initial)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.accumulate.__new__
    iterable: object
    func as binop: object = None
    *
    initial: object = None
Return series of accumulated sums (or other binary function results).
[clinic start generated code]*/

func itertools_accumulate_impl(ts *ThreadState, type_ *TypeObject, iterable, binop, initial Value) Value {
	var it Value
	var lz *accumulateobject

	/* Get iterator. */
	it = PyObject_GetIter(ts, iterable)
	if it.IsNULL() {
		return NULL
	}

	/* create accumulateobject structure */
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = accumulateobject_CAST(op)
	lz.depth = depth

	if !Is(binop, Py_None) {
		lz.binop = binop
	}
	lz.total = NULL
	lz.it = it
	lz.initial = initial
	lz.state = find_state_by_type(type_)
	return op
}

// accumulate_next returns the next accumulated value.
func accumulate_next(ts *ThreadState, op Value) Value {
	lz := accumulateobject_CAST(op)
	var val, newtotal Value

	if !Is(lz.initial, Py_None) {
		lz.total = lz.initial
		lz.initial = Py_None
		return lz.total
	}
	if _Py_CheckVisit(ts) {
		return NULL
	}
	val = Py_TYPE(lz.it).TpIternext(ts, lz.it)
	if val.IsNULL() {
		return NULL
	}

	if lz.total.IsNULL() {
		lz.total = val
		return lz.total
	}

	if lz.binop.IsNULL() {
		newtotal = PyNumber_Add(ts, lz.total, val)
	} else {
		newtotal = PyObject_CallFunctionObjArgs(ts, lz.binop, lz.total, val)
	}
	if newtotal.IsNULL() {
		return NULL
	}

	lz.total = newtotal
	return newtotal
}

func init() {
	accumulate_type = TypeObject{
		TpName:      "itertools.accumulate",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(accumulateobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_accumulate__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: accumulate_next,
		TpNew:      itertools_accumulate,
		layout:     layoutOf[accumulateobject](0),
	}
	registerStaticType(&accumulate_type)
}

/* compress object ************************************************************/

/* Equivalent to:

   def compress(data, selectors):
       "compress('ABCDEF', [1,0,1,0,1,1]) --> A C E F"
       return (d for d, s in zip(data, selectors) if s)
*/

// compressobject is a compress.
type compressobject struct {
	Object
	data      Value
	selectors Value
	depth     int32 // see iternest.go
}

// compressobject_CAST returns the compress op refers to.
func compressobject_CAST(op Value) *compressobject { return cast[compressobject](op.O) }

const itertools_compress__doc__ = "compress(data, selectors)\n" +
	"--\n" +
	"\n" +
	"Return data elements corresponding to true selector elements.\n" +
	"\n" +
	"Forms a shorter iterator from selected data elements using the selectors\n" +
	"to choose the data elements."

var itertools_compress_parser = _PyArg_Parser{keywords: []string{"data", "selectors"}, fname: "compress"}

// itertools_compress is compress.__new__: the parsing that Argument Clinic
// generates.
func itertools_compress(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	var seq1, seq2 Value

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &itertools_compress_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	seq1 = fastargs[0]
	seq2 = fastargs[1]
	return_value = itertools_compress_impl(ts, type_, seq1, seq2)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.compress.__new__
    data as seq1: object
    selectors as seq2: object
Return data elements corresponding to true selector elements.

Forms a shorter iterator from selected data elements using the selectors
to choose the data elements.
[clinic start generated code]*/

func itertools_compress_impl(ts *ThreadState, type_ *TypeObject, seq1, seq2 Value) Value {
	var data, selectors Value
	var lz *compressobject
	var op Value
	var depth int32
	var its [2]Value

	data = PyObject_GetIter(ts, seq1)
	if data.IsNULL() {
		goto fail
	}
	selectors = PyObject_GetIter(ts, seq2)
	if selectors.IsNULL() {
		goto fail
	}
	its = [2]Value{data, selectors}
	if depth = iterator_depth_over_all(ts, its[:]); depth < 0 {
		goto fail
	}

	/* create compressobject structure */
	op = PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = compressobject_CAST(op)
	lz.data = its[0]
	lz.selectors = its[1]
	lz.depth = depth
	return op

fail:
	return NULL
}

// compress_next returns the next datum whose selector is true.
func compress_next(ts *ThreadState, op Value) Value {
	lz := compressobject_CAST(op)
	data, selectors := lz.data, lz.selectors
	var datum, selector Value
	datanext := Py_TYPE(data).TpIternext
	selectornext := Py_TYPE(selectors).TpIternext
	var ok int

	for {
		/* Steps:  get datum, get selector, evaluate selector.
		   Order is important (to match the pure python version
		   in terms of which input gets a chance to raise an
		   exception first).
		*/

		datum = datanext(ts, data)
		if datum.IsNULL() {
			return NULL
		}

		selector = selectornext(ts, selectors)
		if selector.IsNULL() {
			return NULL
		}

		ok = PyObject_IsTrue(ts, selector)
		if ok > 0 {
			return datum
		}
		if ok < 0 {
			return NULL
		}
	}
}

func init() {
	compress_type = TypeObject{
		TpName:      "itertools.compress",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(compressobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_compress__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: compress_next,
		TpNew:      itertools_compress,
		layout:     layoutOf[compressobject](0),
	}
	registerStaticType(&compress_type)
}

/* filterfalse object ************************************************************/

// filterfalseobject is a filterfalse.
type filterfalseobject struct {
	Object
	func_  Value
	it     Value
	depth  int32 // see iternest.go
	checks bool  // see iternest.go
}

// filterfalseobject_CAST returns the filterfalse op refers to.
func filterfalseobject_CAST(op Value) *filterfalseobject { return cast[filterfalseobject](op.O) }

const itertools_filterfalse__doc__ = "filterfalse(function, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Return those items of iterable for which function(item) is false.\n" +
	"\n" +
	"If function is None, return the items that are false."

// itertools_filterfalse is filterfalse.__new__: the parsing that Argument
// Clinic generates.
func itertools_filterfalse(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := find_state_by_type(type_).filterfalse_type
	var func_, seq Value

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "filterfalse", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "filterfalse", PyTuple_GET_SIZE(args), 2, 2) {
		goto exit
	}
	func_ = PyTuple_GET_ITEM(args, 0)
	seq = PyTuple_GET_ITEM(args, 1)
	return_value = itertools_filterfalse_impl(ts, type_, func_, seq)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.filterfalse.__new__
    function as func: object
    iterable as seq: object
    /
Return those items of iterable for which function(item) is false.

If function is None, return the items that are false.
[clinic start generated code]*/

func itertools_filterfalse_impl(ts *ThreadState, type_ *TypeObject, func_, seq Value) Value {
	var it Value
	var lz *filterfalseobject

	/* Get iterator. */
	it = PyObject_GetIter(ts, seq)
	if it.IsNULL() {
		return NULL
	}

	/* create filterfalseobject structure */
	depth, it := iterator_depth_over(ts, it)
	if depth < 0 {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = filterfalseobject_CAST(op)
	lz.depth = depth
	lz.func_ = func_
	lz.checks = call_iterates(func_)
	lz.it = it

	return op
}

// filterfalse_next returns the next item for which the function is false.
func filterfalse_next(ts *ThreadState, op Value) Value {
	lz := filterfalseobject_CAST(op)
	var item Value
	it := lz.it
	var ok int
	var iternext iternextfunc

	iternext = Py_TYPE(it).TpIternext
	for {
		if _Py_CheckVisit(ts) {
			return NULL
		}
		item = iternext(ts, it)
		if item.IsNULL() {
			return NULL
		}

		if Is(lz.func_, Py_None) || Is(lz.func_, typeValue(&PyBool_Type)) {
			ok = PyObject_IsTrue(ts, item)
		} else {
			var good Value
			if lz.checks && iterator_stack_check(ts, " while calling a Python object") < 0 {
				return NULL
			}
			good = PyObject_CallOneArg(ts, lz.func_, item)
			if good.IsNULL() {
				return NULL
			}
			ok = PyObject_IsTrue(ts, good)
		}
		if ok == 0 {
			return item
		}
		if ok < 0 {
			return NULL
		}
	}
}

func init() {
	filterfalse_type = TypeObject{
		TpName:      "itertools.filterfalse",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(filterfalseobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_filterfalse__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: filterfalse_next,
		TpNew:      itertools_filterfalse,
		layout:     layoutOf[filterfalseobject](0),
	}
	registerStaticType(&filterfalse_type)
}

/* count object ************************************************************/

// countobject is a count.
type countobject struct {
	Object
	cnt       int
	long_cnt  Value
	long_step Value
}

// countobject_CAST returns the count op refers to.
func countobject_CAST(op Value) *countobject { return cast[countobject](op.O) }

/* Counting logic and invariants:

fast_mode:  when cnt an integer < PY_SSIZE_T_MAX and no step is specified.

    assert(long_cnt == NULL && long_step==PyLong(1));
    Advances with:  cnt += 1
    When count hits PY_SSIZE_T_MAX, switch to slow_mode.

slow_mode:  when cnt == PY_SSIZE_T_MAX, step is not int(1), or cnt is a float.

    assert(cnt == PY_SSIZE_T_MAX && long_cnt != NULL && long_step != NULL);
    All counting is done with python objects (no overflows or underflows).
    Advances with:  long_cnt += long_step
    Step may be zero -- effectively a slow version of repeat(cnt).
    Either long_cnt or long_step may be a float, Fraction, or Decimal.
*/

const itertools_count__doc__ = "count(start=0, step=1)\n" +
	"--\n" +
	"\n" +
	"Return a count object whose .__next__() method returns consecutive values.\n" +
	"\n" +
	"Equivalent to:\n" +
	"    def count(firstval=0, step=1):\n" +
	"        x = firstval\n" +
	"        while 1:\n" +
	"            yield x\n" +
	"            x += step"

var itertools_count_parser = _PyArg_Parser{keywords: []string{"start", "step"}, fname: "count"}

// itertools_count is count.__new__: the parsing that Argument Clinic
// generates.
func itertools_count(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	long_cnt := NULL
	long_step := NULL

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &itertools_count_parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		long_cnt = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	long_step = fastargs[1]
skip_optional_pos:
	return_value = itertools_count_impl(ts, type_, long_cnt, long_step)

exit:
	return return_value
}

/*[clinic input]
@classmethod
itertools.count.__new__
    start as long_cnt: object(c_default="NULL") = 0
    step as long_step: object(c_default="NULL") = 1
Return a count object whose .__next__() method returns consecutive values.

Equivalent to:
    def count(firstval=0, step=1):
        x = firstval
        while 1:
            yield x
            x += step
[clinic start generated code]*/

func itertools_count_impl(ts *ThreadState, type_ *TypeObject, long_cnt, long_step Value) Value {
	var lz *countobject
	var fast_mode bool
	cnt := 0
	var step int64

	if (!long_cnt.IsNULL() && !PyNumber_Check(long_cnt)) ||
		(!long_step.IsNULL() && !PyNumber_Check(long_step)) {
		PyErr_SetString(ts, PyExc_TypeError, "a number is required")
		return NULL
	}

	fast_mode = (long_cnt.IsNULL() || PyLong_Check(long_cnt)) &&
		(long_step.IsNULL() || PyLong_Check(long_step))

	/* If not specified, start defaults to 0 */
	if !long_cnt.IsNULL() {
		if fast_mode {
			cnt = PyLong_AsSsize_t(ts, long_cnt)
			if cnt == -1 && PyErr_Occurred(ts) != nil {
				PyErr_Clear(ts)
				fast_mode = false
			}
		}
	} else {
		cnt = 0
		long_cnt = _PyLong_GetZero()
	}

	/* If not specified, step defaults to 1 */
	if long_step.IsNULL() {
		long_step = _PyLong_GetOne()
	}

	/* Fast mode only works when the step is 1 */
	if fast_mode {
		step = PyLong_AsLong(ts, long_step)
		if step != 1 {
			fast_mode = false
			if step == -1 && PyErr_Occurred(ts) != nil {
				PyErr_Clear(ts)
			}
		}
	}

	if fast_mode {
		long_cnt = NULL
	} else {
		cnt = maxSsize // PY_SSIZE_T_MAX
	}

	/* create countobject structure */
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = countobject_CAST(op)
	lz.cnt = cnt
	lz.long_cnt = long_cnt
	lz.long_step = long_step

	return op
}

// count_nextlong returns the next count of the slow mode, switching to it
// when the count reaches PY_SSIZE_T_MAX.
func count_nextlong(ts *ThreadState, lz *countobject) Value {
	var long_cnt, stepped_up Value

	long_cnt = lz.long_cnt
	if long_cnt.IsNULL() {
		/* Switch to slow_mode */
		long_cnt = PyLong_FromSsize_t(maxSsize) // PY_SSIZE_T_MAX
	}

	stepped_up = PyNumber_Add(ts, long_cnt, lz.long_step)
	if stepped_up.IsNULL() {
		return NULL
	}
	lz.long_cnt = stepped_up
	return long_cnt
}

// count_next returns the next count. orochi: it checks the bounds of the
// Run (_PyIter_CheckBounds) once in 1024 counts, which count 1024 steps,
// and at each count of the slow mode.
func count_next(ts *ThreadState, op Value) Value {
	lz := countobject_CAST(op)
	if lz.cnt == maxSsize { // PY_SSIZE_T_MAX
		if _PyIter_CheckBounds(ts, 1) != 0 {
			return NULL
		}
		return count_nextlong(ts, lz)
	}
	if lz.cnt&1023 == 0 {
		if _PyIter_CheckBounds(ts, 1024) != 0 {
			return NULL
		}
		// Another thread may have counted during the check.
		if lz.cnt == maxSsize {
			return count_nextlong(ts, lz)
		}
	}
	r := PyLong_FromSsize_t(lz.cnt)
	lz.cnt++
	return r
}

// count_repr is repr(count).
func count_repr(ts *ThreadState, op Value) Value {
	lz := countobject_CAST(op)
	if lz.long_cnt.IsNULL() {
		return PyUnicode_FromFormat(ts, "%s(%zd)",
			_PyType_Name(Py_TYPE(op)), lz.cnt)
	}

	if PyLong_Check(lz.long_step) {
		step := PyLong_AsLong(ts, lz.long_step)
		if step == -1 && PyErr_Occurred(ts) != nil {
			PyErr_Clear(ts)
		}
		if step == 1 {
			/* Don't display step when it is an integer equal to 1 */
			return PyUnicode_FromFormat(ts, "%s(%R)",
				_PyType_Name(Py_TYPE(op)),
				lz.long_cnt)
		}
	}
	return PyUnicode_FromFormat(ts, "%s(%R, %R)",
		_PyType_Name(Py_TYPE(op)),
		lz.long_cnt, lz.long_step)
}

func init() {
	count_type = TypeObject{
		TpName:      "itertools.count",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(countobject)
		TpRepr:      count_repr,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      itertools_count__doc__,
		TpIter:     PyObject_SelfIter,
		TpIternext: count_next,
		TpNew:      itertools_count,
		layout:     layoutOf[countobject](0),
	}
	registerStaticType(&count_type)
}

/* repeat object ************************************************************/

// repeatobject is a repeat.
type repeatobject struct {
	Object
	element Value
	cnt     int
}

// repeatobject_CAST returns the repeat op refers to.
func repeatobject_CAST(op Value) *repeatobject { return cast[repeatobject](op.O) }

// repeat_new is repeat(object[, times]).
func repeat_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var ro *repeatobject
	var element Value
	cnt := -1
	var n_args int
	kwargs := []string{"object", "times"}

	n_args = PyTuple_GET_SIZE(args)
	if kwds != nil {
		n_args += PyDict_GET_SIZE(kwds)
	}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "O|n:repeat", kwargs,
		&element, &cnt) {
		return NULL
	}
	/* Does user supply times argument? */
	if n_args == 2 && cnt < 0 {
		cnt = 0
	}

	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	ro = repeatobject_CAST(op)
	ro.element = element
	ro.cnt = cnt
	return op
}

// repeat_next returns the element while the count lasts. orochi: it checks
// the bounds of the Run (_PyIter_CheckBounds) once in 1024 elements of a
// count, which count 1024 steps, and at each element of an endless repeat.
func repeat_next(ts *ThreadState, op Value) Value {
	ro := repeatobject_CAST(op)
	cnt := ro.cnt
	if cnt == 0 {
		return NULL
	}
	if cnt < 0 {
		if _PyIter_CheckBounds(ts, 1) != 0 {
			return NULL
		}
	} else if cnt&1023 == 0 {
		if _PyIter_CheckBounds(ts, 1024) != 0 {
			return NULL
		}
		// Another thread may have taken elements during the check.
		if cnt = ro.cnt; cnt == 0 {
			return NULL
		}
	}
	if cnt > 0 {
		cnt--
		ro.cnt = cnt
	}
	return ro.element
}

// repeat_repr is repr(repeat).
func repeat_repr(ts *ThreadState, op Value) Value {
	ro := repeatobject_CAST(op)
	if ro.cnt == -1 {
		return PyUnicode_FromFormat(ts, "%s(%R)",
			_PyType_Name(Py_TYPE(op)), ro.element)
	} else {
		return PyUnicode_FromFormat(ts, "%s(%R, %zd)",
			_PyType_Name(Py_TYPE(op)), ro.element,
			ro.cnt)
	}
}

// repeat_len is repeat.__length_hint__().
func repeat_len(ts *ThreadState, op Value) Value {
	ro := repeatobject_CAST(op)
	if ro.cnt == -1 {
		PyErr_SetString(ts, PyExc_TypeError, "len() of unsized object")
		return NULL
	}
	return PyLong_FromSize_t(uint(ro.cnt))
}

// orochi: length_hint_doc is setobject.go's (see the file's comment).

const repeat_doc = "repeat(object [,times]) -> create an iterator which returns the object\n" +
	"for the specified number of times.  If not specified, returns the object\n" +
	"endlessly."

func init() {
	repeat_type = TypeObject{
		TpName:      "itertools.repeat",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(repeatobject)
		TpRepr:      repeat_repr,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      repeat_doc,
		TpIter:     PyObject_SelfIter,
		TpIternext: repeat_next,
		TpMethods: []PyMethodDef{
			{MlName: "__length_hint__", MlMeth: methNoargs(repeat_len), MlFlags: METH_NOARGS, MlDoc: length_hint_doc},
		},
		TpNew:  repeat_new,
		layout: layoutOf[repeatobject](0),
	}
	registerStaticType(&repeat_type)
}

/* ziplongest object *********************************************************/

// ziplongestobject is a zip_longest.
type ziplongestobject struct {
	Object
	tuplesize int
	numactive int
	ittuple   Value /* tuple of iterators */
	result    Value
	fillvalue Value
	depth     int32 // see iternest.go
}

// ziplongestobject_CAST returns the zip_longest op refers to.
func ziplongestobject_CAST(op Value) *ziplongestobject { return cast[ziplongestobject](op.O) }

// zip_longest_new is zip_longest(*iterables, fillvalue=None).
func zip_longest_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var lz *ziplongestobject
	var i int
	var ittuple *TupleObject /* tuple of iterators */
	var result *TupleObject
	fillvalue := Py_None
	var tuplesize int

	if kwds != nil && PyDict_CheckExact(kwds.value()) && PyDict_GET_SIZE(kwds) > 0 {
		fillvalue = NULL
		if PyDict_GET_SIZE(kwds) == 1 {
			fillvalue = PyDict_GetItemWithError(ts, kwds.value(), _Py_ID.fillvalue.value())
		}
		if fillvalue.IsNULL() {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_TypeError,
					"zip_longest() got an unexpected keyword argument")
			}
			return NULL
		}
	}

	/* args must be a tuple */
	tuplesize = PyTuple_GET_SIZE(args)

	/* obtain iterators */
	ittuple = PyTuple_New(tuplesize)
	for i = 0; i < tuplesize; i++ {
		item := PyTuple_GET_ITEM(args, i)
		it := PyObject_GetIter(ts, item)
		if it.IsNULL() {
			return NULL
		}
		PyTuple_SET_ITEM(ittuple, i, it)
	}

	/* create a result holder */
	result = PyTuple_New(tuplesize)
	for i = 0; i < tuplesize; i++ {
		PyTuple_SET_ITEM(result, i, Py_None)
	}

	/* create ziplongestobject structure */
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	lz = ziplongestobject_CAST(op)
	lz.ittuple = ittuple.value()
	lz.tuplesize = tuplesize
	lz.numactive = tuplesize
	lz.result = result.value()
	lz.fillvalue = fillvalue
	if lz.depth = iterator_depth_over_all(ts, ittuple.ObItem); lz.depth < 0 {
		return NULL
	}
	return op
}

// zip_longest_next returns the next tuple, with the fill value for the
// iterables that have ended.
func zip_longest_next(ts *ThreadState, op Value) Value {
	lz := ziplongestobject_CAST(op)
	var i int
	tuplesize := lz.tuplesize
	var result *TupleObject
	var it, item Value

	if tuplesize == 0 {
		return NULL
	}
	if lz.numactive == 0 {
		return NULL
	}
	// orochi: lz.result is never recycled (see the file's comment), so
	// this is C's path of a result that something else refers to.
	result = PyTuple_New(tuplesize)
	for i = 0; i < tuplesize; i++ {
		it = PyTuple_GET_ITEM(asTuple(lz.ittuple), i)
		if it.IsNULL() {
			item = lz.fillvalue
		} else {
			item = PyIter_Next(ts, it)
			if item.IsNULL() {
				// orochi: the iterator can have run this function for the same
				// zip_longest, which counted its end already. C counts it once
				// more and goes on without end after the last iterator.
				if lz.numactive > 0 && !PyTuple_GET_ITEM(asTuple(lz.ittuple), i).IsNULL() {
					lz.numactive -= 1
				}
				if lz.numactive == 0 || PyErr_Occurred(ts) != nil {
					lz.numactive = 0
					return NULL
				} else {
					item = lz.fillvalue
					PyTuple_SET_ITEM(asTuple(lz.ittuple), i, NULL)
				}
			}
		}
		PyTuple_SET_ITEM(result, i, item)
	}
	return result.value()
}

const zip_longest_doc = "zip_longest(*iterables, fillvalue=None)\n" +
	"--\n" +
	"\n" +
	"Return a zip_longest object whose .__next__() method returns a tuple where\n" +
	"the i-th element comes from the i-th iterable argument.  The .__next__()\n" +
	"method continues until the longest iterable in the argument sequence\n" +
	"is exhausted and then it raises StopIteration.  When the shorter iterables\n" +
	"are exhausted, the fillvalue is substituted in their place.  The fillvalue\n" +
	"defaults to None or can be specified by a keyword argument.\n"

func init() {
	ziplongest_type = TypeObject{
		TpName:      "itertools.zip_longest",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(ziplongestobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:      zip_longest_doc,
		TpIter:     PyObject_SelfIter,
		TpIternext: zip_longest_next,
		TpNew:      zip_longest_new,
		layout:     layoutOf[ziplongestobject](0),
	}
	registerStaticType(&ziplongest_type)
}

/* module level code ********************************************************/

const itertools_module_doc = "Functional tools for creating and using iterators.\n" +
	"\n" +
	"Infinite iterators:\n" +
	"count(start=0, step=1) --> start, start+step, start+2*step, ...\n" +
	"cycle(p) --> p0, p1, ... plast, p0, p1, ...\n" +
	"repeat(elem [,n]) --> elem, elem, elem, ... endlessly or up to n times\n" +
	"\n" +
	"Iterators terminating on the shortest input sequence:\n" +
	"accumulate(p[, func]) --> p0, p0+p1, p0+p1+p2\n" +
	"batched(p, n) --> [p0, p1, ..., p_n-1], [p_n, p_n+1, ..., p_2n-1], ...\n" +
	"chain(p, q, ...) --> p0, p1, ... plast, q0, q1, ...\n" +
	"chain.from_iterable([p, q, ...]) --> p0, p1, ... plast, q0, q1, ...\n" +
	"compress(data, selectors) --> (d[0] if s[0]), (d[1] if s[1]), ...\n" +
	"dropwhile(predicate, seq) --> seq[n], seq[n+1], starting when predicate fails\n" +
	"groupby(iterable[, keyfunc]) --> sub-iterators grouped by value of keyfunc(v)\n" +
	"filterfalse(predicate, seq) --> elements of seq where predicate(elem) is False\n" +
	"islice(seq, [start,] stop [, step]) --> elements from\n" +
	"       seq[start:stop:step]\n" +
	"pairwise(s) --> (s[0],s[1]), (s[1],s[2]), (s[2], s[3]), ...\n" +
	"starmap(fun, seq) --> fun(*seq[0]), fun(*seq[1]), ...\n" +
	"tee(it, n=2) --> (it1, it2 , ... itn) splits one iterator into n\n" +
	"takewhile(predicate, seq) --> seq[0], seq[1], until predicate fails\n" +
	"zip_longest(p, q, ...) --> (p[0], q[0]), (p[1], q[1]), ...\n" +
	"\n" +
	"Combinatoric generators:\n" +
	"product(p, q, ... [repeat=1]) --> cartesian product\n" +
	"permutations(p[, r])\n" +
	"combinations(p, r)\n" +
	"combinations_with_replacement(p, r)\n"

// itertools_ADD_TYPE adds the type to the module (C's macro ADD_TYPE).
// orochi: the type is static, and the state holds it already (see the
// file's comment), where C makes a heap type from its spec with
// PyType_FromModuleAndSpec and stores it in the state.
func itertools_ADD_TYPE(ts *ThreadState, module Value, type_ *TypeObject) int {
	if PyModule_AddType(ts, module, type_) < 0 {
		return -1
	}
	return 0
}

// itertoolsmodule_exec fills in the itertools module mod.
func itertoolsmodule_exec(ts *ThreadState, mod Value) int {
	// orochi: the state of the module is the package's (see the file's
	// comment), where C allocates m_size bytes of state for each module
	// object.
	PyModule_SetState(mod, &itertools_static_state)
	state := itertools_get_module_state(ts, mod)
	if itertools_ADD_TYPE(ts, mod, state.accumulate_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.batched_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.chain_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.combinations_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.compress_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.count_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.cwr_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.cycle_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.dropwhile_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.filterfalse_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.groupby_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state._grouper_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.islice_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.pairwise_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.permutations_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.product_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.repeat_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.starmap_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.takewhile_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.tee_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.teedataobject_type) < 0 ||
		itertools_ADD_TYPE(ts, mod, state.ziplongest_type) < 0 {
		return -1
	}

	// orochi: C's Py_SET_TYPE(state->teedataobject_type, &PyType_Type) is
	// gone: the type of the static type is type already.
	return 0
}

// itertools_module_methods are the functions of the itertools module.
var itertools_module_methods = []PyMethodDef{
	// ITERTOOLS_TEE_METHODDEF
	{MlName: "tee", MlMeth: methFastcall(itertools_tee), MlFlags: METH_FASTCALL, MlDoc: itertools_tee__doc__},
}

// itertoolsmodule is the definition of the itertools module.
var itertoolsmodule = PyModuleDef{
	MName:    "itertools",
	MDoc:     itertools_module_doc,
	MMethods: itertools_module_methods,
	MExec:    itertoolsmodule_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_itertools makes the itertools module.
func PyInit_itertools(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &itertoolsmodule)
}

func init() {
	PyImport_AppendInittab("itertools", PyInit_itertools)
}
