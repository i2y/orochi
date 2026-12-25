// Translates the frozendict implementation of Objects/dictobject.c of
// CPython 3.15.3 (PEP 814): the type object, its constructor, repr, hash,
// copy and pickling support. The storage and the operations shared with
// dict are in dictobject.go.
//
// orochi: left out are what dictobject.go leaves out (split tables, the
// free-threaded build, watchers, reference counts and freelists) and the
// cyclic GC: the frozendict of CPython is built GC-untracked and tracked
// once filled, which gh-151722 and the constructor comments describe;
// Go's GC scans every object at all times, so nothing of that remains.

package vm

// frozendict_getnewargs is frozendict.__getnewargs__: it returns
// (dict(op),), so that pickling a frozendict rebuilds it through the
// constructor.
func frozendict_getnewargs(ts *ThreadState, op Value) Value {
	// Call dict(op): convert 'op' frozendict to a dict
	arg := PyObject_CallOneArg(ts, typeValue(&PyDict_Type), op)
	if arg.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(arg)
}

// frozendict_repr is repr(frozendict): the type's name around the repr of
// the contents, which dict_repr_lock_held (anydict_repr_impl) builds.
func frozendict_repr(ts *ThreadState, self Value) Value {
	mp := asDict(self)
	if mp.maUsed == 0 {
		return PyUnicode_FromFormat(ts, "%s()", Py_TYPE(self).TpName)
	}

	repr := dict_repr_lock_held(ts, self)
	if repr.IsNULL() {
		return NULL
	}

	return PyUnicode_FromFormat(ts, "%s(%U)", Py_TYPE(self).TpName, repr)
}

// Compute hash((key, value)).
// Code copied from tuple_hash().
func frozendict_pair_hash(ts *ThreadState, key_hash Py_hash_t, value Value) Py_hash_t {
	const length = 2
	acc := uint64(_PyTuple_HASH_XXPRIME_5)

	lane := uint64(key_hash)
	acc += lane * _PyTuple_HASH_XXPRIME_2
	acc = _PyTuple_HASH_XXROTATE(acc)
	acc *= _PyTuple_HASH_XXPRIME_1

	lane = uint64(PyObject_Hash(ts, value))
	if lane == ^uint64(0) {
		return -1
	}
	acc += lane * _PyTuple_HASH_XXPRIME_2
	acc = _PyTuple_HASH_XXROTATE(acc)
	acc *= _PyTuple_HASH_XXPRIME_1

	/* Add input length, mangled to keep the historical value of hash(()). */
	acc += uint64(length) ^ (_PyTuple_HASH_XXPRIME_5 ^ 3527539)

	if acc == ^uint64(0) {
		acc = 1546275796
	}
	return Py_hash_t(acc)
}

// frozendict_hash is hash(frozendict), computed once and cached in the
// object. Code copied from frozenset_hash().
func frozendict_hash(ts *ThreadState, op Value) Py_hash_t {
	self := asFrozenDict(op)
	shash := self.maHash
	if shash != -1 {
		return shash
	}

	mp := asDict(op)
	var hash uint64

	/* Hashing a value recurses back into frozendict_hash() when that value
	   is itself a frozendict, so guard the descent to raise RecursionError
	   rather than overflow the C stack on a deeply nested frozendict.  Keys
	   are safe: their hashes are already computed at construction time. */
	if _Py_EnterRecursiveVisit(ts, " while hashing a frozendict") != 0 {
		return -1
	}

	var value Value
	pos := 0
	var keyHash Py_hash_t
	for _PyDict_Next(op, &pos, nil, &value, &keyHash) {
		pairHash := frozendict_pair_hash(ts, keyHash, value)
		if pairHash == -1 {
			_Py_LeaveRecursiveCallTstate(ts)
			return -1
		}
		hash ^= _shuffle_bits(uint64(pairHash))
	}
	_Py_LeaveRecursiveCallTstate(ts)

	/* Factor in the number of active entries */
	hash ^= (uint64(mp.maUsed) + 1) * 1927868237

	/* Disperse patterns arising in nested frozendicts */
	hash ^= (hash >> 11) ^ (hash >> 25)
	hash = hash*69069 + 907133923

	/* -1 is reserved as an error code */
	if hash == ^uint64(0) {
		hash = 590923713
	}

	self.maHash = Py_hash_t(hash)
	return Py_hash_t(hash)
}

// frozendict_new_untracked allocates an empty frozendict of type, which
// the constructor fills before it can be shared. orochi: nothing is
// tracked or untracked (no cyclic GC); the name keeps the C structure.
func frozendict_new_untracked(ts *ThreadState, type_ *TypeObject) Value {
	self := PyType_GenericAlloc(ts, type_, 0)
	if self.IsNULL() {
		return NULL
	}
	d := asDict(self)

	d.maUsed = 0
	// We don't inc ref empty keys because they're immortal
	d.maKeys = Py_EMPTY_KEYS
	asFrozenDict(self).maHash = -1
	return self
}

func frozendict_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	d := frozendict_new_untracked(ts, type_)
	if d.IsNULL() {
		return NULL
	}

	if args != nil {
		if dict_update_common(ts, d, args, kwds, "frozendict") < 0 {
			return NULL
		}
	}

	return d
}

// PyFrozenDict_New returns a new frozendict with the items of the mapping
// or the pairs of iterable; PyFrozenDict_New(frozendict) returns the same
// object.
func PyFrozenDict_New(ts *ThreadState, iterable Value) Value {
	if !iterable.IsNULL() {
		if PyFrozenDict_CheckExact(iterable) {
			// PyFrozenDict_New(frozendict) returns the same object unmodified
			return iterable
		}

		args := PyTuple_Pack(iterable)
		return frozendict_new(ts, &PyFrozenDict_Type, asTuple(args), nil)
	}
	return frozendict_new(ts, &PyFrozenDict_Type, asTuple(tuple_get_empty().value()), nil)
}

func frozendict_vectorcall(ts *ThreadState, type_ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if !_PyArg_CheckPositional(ts, "frozendict", nargs, 0, 1) {
		return NULL
	}

	if nargs == 1 && kwnames == nil &&
		PyFrozenDict_CheckExact(args[0]) &&
		asType(type_) == &PyFrozenDict_Type {
		// frozendict(frozendict) returns the same object unmodified
		return args[0]
	}

	self := frozendict_new_untracked(ts, asType(type_))
	if self.IsNULL() {
		return NULL
	}
	if nargs == 1 {
		if dict_update_arg(ts, self, args[0]) < 0 {
			return NULL
		}
		args = args[1:]
	}
	if kwnames != nil {
		for i := 0; i < PyTuple_GET_SIZE(kwnames); i++ {
			key := PyTuple_GET_ITEM(kwnames, i)
			if _PyDict_SetItem_Take2(ts, asDict(self), key, args[i]) < 0 {
				return NULL
			}
		}
	}

	return self
}

const frozendict_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a shallow copy of the frozendict."

func frozendict_copy(ts *ThreadState, self Value) Value {
	return frozendict_copy_impl(ts, self)
}

/*[clinic input]
frozendict.copy

Return a shallow copy of the frozendict.
[clinic start generated code]*/

func frozendict_copy_impl(ts *ThreadState, self Value) Value {
	if PyFrozenDict_CheckExact(self) {
		return self
	}

	return anydict_copy(ts, self)
}

const frozendict_doc = "frozendict() -> new empty immutable dictionary\n" +
	"frozendict(mapping) -> new immutable dictionary initialized from a mapping\n" +
	"    object's (key, value) pairs\n" +
	"frozendict(iterable) -> new immutable dictionary initialized as if via:\n" +
	"    d = {}\n" +
	"    for k, v in iterable:\n" +
	"        d[k] = v\n" +
	"    d = frozendict(d)\n" +
	"frozendict(**kwargs) -> new immutable dictionary initialized with the name=value\n" +
	"    pairs in the keyword argument list.  For example:  frozendict(one=1, two=2)"

var frozenDict_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbOr: frozendict_or,
	},
	PySequenceMethods: PySequenceMethods{
		SqContains: PyDict_Contains,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:    dict_length,
		MpSubscript: dict_subscript,
	},
}

func init() {
	frozendict_methods := []PyMethodDef{
		{MlName: "__contains__", MlMeth: methO(dict___contains__), MlFlags: METH_O | METH_COEXIST,
			MlDoc: dict___contains____doc__},
		{MlName: "__getitem__", MlMeth: methO(dict_subscript), MlFlags: METH_O | METH_COEXIST,
			MlDoc: getitem__doc__},
		{MlName: "__sizeof__", MlMeth: methNoargs(dict___sizeof__), MlFlags: METH_NOARGS,
			MlDoc: dict___sizeof____doc__},
		{MlName: "get", MlMeth: methFastcall(dict_get), MlFlags: METH_FASTCALL,
			MlDoc: dict_get__doc__},
		{MlName: "keys", MlMeth: methNoargs(dict_keys), MlFlags: METH_NOARGS,
			MlDoc: dict_keys__doc__},
		{MlName: "items", MlMeth: methNoargs(dict_items), MlFlags: METH_NOARGS,
			MlDoc: dict_items__doc__},
		{MlName: "values", MlMeth: methNoargs(dict_values), MlFlags: METH_NOARGS,
			MlDoc: dict_values__doc__},
		{MlName: "fromkeys", MlMeth: methFastcall(dict_fromkeys), MlFlags: METH_FASTCALL | METH_CLASS,
			MlDoc: dict_fromkeys__doc__},
		{MlName: "copy", MlMeth: methNoargs(frozendict_copy), MlFlags: METH_NOARGS,
			MlDoc: frozendict_copy__doc__},
		{MlName: "__reversed__", MlMeth: methNoargs(dict___reversed__), MlFlags: METH_NOARGS,
			MlDoc: dict___reversed____doc__},
		{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
			MlDoc: "frozendicts are generic over two types, signifying (respectively) the types of the frozendict's keys and values"},
		{MlName: "__getnewargs__", MlMeth: methNoargs(frozendict_getnewargs), MlFlags: METH_NOARGS},
	}
	PyFrozenDict_Type = TypeObject{
		TpName:      "frozendict",
		TpBasicsize: sizeofPyFrozenDictObject,
		TpRepr:      frozendict_repr,
		TypeSlots:   &frozenDict_slots,
		/* Hack to implement "key in dict" */
		TpHash:     frozendict_hash,
		TpGetattro: PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_BASETYPE |
			_Py_TPFLAGS_MATCH_SELF | Py_TPFLAGS_MAPPING,
		TpDoc:         frozendict_doc,
		TpRichcompare: dict_richcompare,
		TpIter:        dict_iter,
		TpMethods:     frozendict_methods,
		TpNew:         frozendict_new,
		TpVectorcall:  frozendict_vectorcall,
		layout:        layoutOf[FrozenDictObject](0),
	}

	registerStaticType(&PyFrozenDict_Type)
}
