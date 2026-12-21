// Translates Modules/_abc.c of CPython 3.15.3 with Modules/clinic/_abc.c.h:
// the built-in module _abc, the C implementation of abc.ABCMeta's
// machinery (abc.py uses it when it can import it, else _py_abc).
//
// orochi: how this differs from CPython:
//   - The type _abc_data is a static type, shared by all interpreters
//     (registerStaticType), with CPython's name, slots, flags (without
//     Py_TPFLAGS_HEAPTYPE), size and docstring. CPython 3.14 makes it a
//     heap type per module object with PyType_FromModuleAndSpec, which
//     orochi does not have yet. So its __flags__ lack Py_TPFLAGS_HEAPTYPE
//     and have the flags that PyType_Ready gives static types (among them
//     Py_TPFLAGS_IMMUTABLETYPE, so its attributes cannot be set), __module__
//     is not in its __dict__, and every _abc module object of every
//     interpreter has the same type.
//   - The module state (_abcmodule_state) is one per interpreter, made when
//     it is first needed (by _abcmodule_exec, or by abc_data_new, whose
//     static type cannot lead to the module that C's
//     _PyType_GetModuleState finds), and every _abc module object of the
//     interpreter holds it. So a second _abc module object of an
//     interpreter (after del sys.modules['_abc']) shares the
//     abc_invalidation_counter of the first, where CPython gives it its own
//     state, starting at 0, with a new _abc_data type. _abcmodule_exec does
//     not reset the counter, as that would leave the negative caches of the
//     ABCs made through the first module object stale.
//   - The free-threaded build's atomics and critical sections, which
//     guard the counter, the cache version and the lazily made sets, are
//     gone: get_invalidation_counter, increment_invalidation_counter,
//     get_cache_version and set_cache_version read and write the fields.
//   - Reference counting, GC traversal and clearing (abc_data_traverse,
//     abc_data_clear), the deallocator and the module's traverse, clear and
//     free functions disappear.

/* ABCMeta implementation */

package vm

import (
	"runtime"
	"sync"
	"weak"
)

/*[clinic input]
module _abc
[clinic start generated code]*/

const _abc__doc__ = "Module contains faster C implementation of abc.ABCMeta"

// _abcmodule_state is the state of the _abc module (orochi: one per
// interpreter, see the file's comment).
type _abcmodule_state struct {
	_abc_data_type           *TypeObject
	abc_invalidation_counter uint64
}

// abcStates maps each interpreter to the state of its _abc module
// (orochi: see the file's comment).
var abcStates struct {
	sync.Mutex
	m map[weak.Pointer[Interpreter]]*_abcmodule_state
}

// _abc_get_state returns the state of the _abc module of the interpreter
// of ts, making it the first time with the _abc_data type (made by
// _abcmodule_exec in C) and the counter at 0. orochi: see the file's
// comment.
func _abc_get_state(ts *ThreadState) *_abcmodule_state {
	interp := ts.interp
	key := weak.Make(interp)
	abcStates.Lock()
	defer abcStates.Unlock()
	if state := abcStates.m[key]; state != nil {
		return state
	}
	state := &_abcmodule_state{_abc_data_type: &_abc_data_type}
	if abcStates.m == nil {
		abcStates.m = make(map[weak.Pointer[Interpreter]]*_abcmodule_state)
	}
	abcStates.m[key] = state
	runtime.AddCleanup(interp, func(key weak.Pointer[Interpreter]) {
		abcStates.Lock()
		delete(abcStates.m, key)
		abcStates.Unlock()
	}, key)
	return state
}

// get_abc_state returns the state of the module.
func get_abc_state(ts *ThreadState, module Value) *_abcmodule_state {
	state, _ := PyModule_GetState(ts, module).(*_abcmodule_state)
	return state
}

func get_invalidation_counter(state *_abcmodule_state) uint64 {
	return state.abc_invalidation_counter
}

func increment_invalidation_counter(state *_abcmodule_state) {
	state.abc_invalidation_counter++
}

// This object stores internal state for ABCs.
// Note that we can use normal sets for caches,
// since they are never iterated over.
type _abc_data struct {
	Object
	/* These sets of weak references are lazily created. Once created, they
	   will point to the same sets until the ABCMeta object is destroyed or
	   cleared, both of which will only happen while the object is visible to a
	   single thread. */
	_abc_registry               Value
	_abc_cache                  Value
	_abc_negative_cache         Value
	_abc_negative_cache_version uint64
}

func _abc_data_CAST(op Value) *_abc_data { return cast[_abc_data](op.O) }

func get_cache_version(impl *_abc_data) uint64 {
	return impl._abc_negative_cache_version
}

func set_cache_version(impl *_abc_data, version uint64) {
	impl._abc_negative_cache_version = version
}

// _abc_data_type is _abc._abc_data (orochi: a static type, see the file's
// comment).
var _abc_data_type TypeObject

// abc_data_new is _abc_data.__new__: new state of an ABC, whose negative
// cache version is the current invalidation counter.
func abc_data_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	selfv := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	var state *_abcmodule_state
	if selfv.IsNULL() {
		return NULL
	}
	self := _abc_data_CAST(selfv)

	state = _abc_get_state(ts) // _PyType_GetModuleState(type): see the file's comment
	if state == nil {
		return NULL
	}

	self._abc_registry = NULL
	self._abc_cache = NULL
	self._abc_negative_cache = NULL
	self._abc_negative_cache_version = get_invalidation_counter(state)
	return selfv
}

const abc_data_doc = "Internal state held by ABC machinery."

// _get_impl returns self._abc_impl, which must be an _abc_data, or nil
// with an exception set.
func _get_impl(ts *ThreadState, module, self Value) *_abc_data {
	state := get_abc_state(ts, module)
	impl := PyObject_GetAttr(ts, self, _Py_ID._abc_impl.value())
	if impl.IsNULL() {
		return nil
	}
	if !Py_IS_TYPE(impl, state._abc_data_type) {
		PyErr_SetString(ts, PyExc_TypeError, "_abc_impl is set to a wrong type")
		return nil
	}
	return _abc_data_CAST(impl)
}

// _in_weak_set reports whether the set *pset has a weak reference to obj:
// 1, 0 (also when obj has no weak references), or -1 with an exception
// set.
func _in_weak_set(ts *ThreadState, impl *_abc_data, pset *Value, obj Value) int {
	var set Value
	set = *pset
	if set.IsNULL() || PySet_GET_SIZE(set) == 0 {
		return 0
	}
	ref := PyWeakref_NewRef(ts, obj, NULL)
	if ref.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Clear(ts)
			return 0
		}
		return -1
	}
	res := PySet_Contains(ts, set, ref)
	return res
}

// _destroy is the callback of the weak references in the sets of
// _add_to_weak_set: it takes objweakref, whose referent is gone, out of
// the set setweakref refers to.
func _destroy(ts *ThreadState, setweakref, objweakref Value) Value {
	set := _PyWeakref_GET_REF(setweakref)
	if set.IsNULL() {
		return Py_None
	}
	if PySet_Discard(ts, set, objweakref) < 0 {
		return NULL
	}
	return Py_None
}

var _destroy_def = PyMethodDef{
	MlName: "_destroy", MlMeth: methO(_destroy), MlFlags: METH_O,
}

// _add_to_weak_set adds a weak reference to obj to the set *pset, making
// the set the first time; the reference takes itself out of the set when
// obj goes. It returns 0, or -1 with an exception set.
func _add_to_weak_set(ts *ThreadState, impl *_abc_data, pset *Value, obj Value) int {
	var set Value
	set = *pset
	if set.IsNULL() {
		set = PySet_New(ts, NULL)
		*pset = set
	}
	if set.IsNULL() {
		return -1
	}

	var ref, wr Value
	var destroy_cb Value
	wr = PyWeakref_NewRef(ts, set, NULL)
	if wr.IsNULL() {
		return -1
	}
	destroy_cb = PyCFunction_NewEx(&_destroy_def, wr, NULL)
	if destroy_cb.IsNULL() {
		return -1
	}
	ref = PyWeakref_NewRef(ts, obj, destroy_cb)
	if ref.IsNULL() {
		return -1
	}
	ret := PySet_Add(ts, set, ref)
	return ret
}

/*[clinic input]
_abc._reset_registry

    self: object
    /

Internal ABC helper to reset registry of a given class.

Should be only used by refleak.py
[clinic start generated code]*/

func _abc__reset_registry(ts *ThreadState, module, self Value) Value {
	impl := _get_impl(ts, module, self)
	if impl == nil {
		return NULL
	}
	var registry Value
	registry = impl._abc_registry
	if !registry.IsNULL() && PySet_Clear(ts, registry) < 0 {
		return NULL
	}
	return Py_None
}

const _abc__reset_registry__doc__ = "_reset_registry($module, self, /)\n" +
	"--\n" +
	"\n" +
	"Internal ABC helper to reset registry of a given class.\n" +
	"\n" +
	"Should be only used by refleak.py"

/*[clinic input]
_abc._reset_caches

    self: object
    /

Internal ABC helper to reset both caches of a given class.

Should be only used by refleak.py
[clinic start generated code]*/

func _abc__reset_caches(ts *ThreadState, module, self Value) Value {
	impl := _get_impl(ts, module, self)
	if impl == nil {
		return NULL
	}
	var cache, negative_cache Value
	cache = impl._abc_cache
	negative_cache = impl._abc_negative_cache
	if !cache.IsNULL() && PySet_Clear(ts, cache) < 0 {
		return NULL
	}
	/* also the second cache */
	if !negative_cache.IsNULL() && PySet_Clear(ts, negative_cache) < 0 {
		return NULL
	}
	return Py_None
}

const _abc__reset_caches__doc__ = "_reset_caches($module, self, /)\n" +
	"--\n" +
	"\n" +
	"Internal ABC helper to reset both caches of a given class.\n" +
	"\n" +
	"Should be only used by refleak.py"

/*[clinic input]
_abc._get_dump

    self: object
    /

Internal ABC helper for cache and registry debugging.

Return shallow copies of registry, of both caches, and
negative cache version. Don't call this function directly,
instead use ABC._dump_registry() for a nice repr.
[clinic start generated code]*/

func _abc__get_dump(ts *ThreadState, module, self Value) Value {
	impl := _get_impl(ts, module, self)
	if impl == nil {
		return NULL
	}
	var res Value
	// orochi: Py_BuildValue("NNNK", ...) builds the tuple from its format;
	// it fails when one of the sets is NULL.
	registry := PySet_New(ts, impl._abc_registry)
	cache := PySet_New(ts, impl._abc_cache)
	negative_cache := PySet_New(ts, impl._abc_negative_cache)
	if registry.IsNULL() || cache.IsNULL() || negative_cache.IsNULL() {
		return NULL
	}
	res = PyTuple_Pack(registry, cache, negative_cache,
		PyLong_FromUnsignedLongLong(get_cache_version(impl)))
	return res
}

const _abc__get_dump__doc__ = "_get_dump($module, self, /)\n" +
	"--\n" +
	"\n" +
	"Internal ABC helper for cache and registry debugging.\n" +
	"\n" +
	"Return shallow copies of registry, of both caches, and\n" +
	"negative cache version. Don't call this function directly,\n" +
	"instead use ABC._dump_registry() for a nice repr."

// Compute set of abstract method names.
func compute_abstract_methods(ts *ThreadState, self Value) int {
	ret := -1
	abstracts := PyFrozenSet_New(ts, NULL)
	if abstracts.IsNULL() {
		return -1
	}

	var ns, items, bases Value

	/* Stage 1: direct abstract methods. */
	ns = PyObject_GetAttr(ts, self, _Py_ID.__dict__.value())
	if ns.IsNULL() {
		goto error
	}

	// We can't use PyDict_Next(ns) even when ns is dict because
	// _PyObject_IsAbstract() can mutate ns.
	items = PyMapping_Items(ts, ns)
	if items.IsNULL() {
		goto error
	}
	for pos := 0; pos < PyList_GET_SIZE(asList(items)); pos++ {
		it := PySequence_Fast(ts,
			PyList_GET_ITEM(asList(items), pos),
			"items() returned non-iterable")
		if it.IsNULL() {
			goto error
		}
		if len(PySequence_Fast_ITEMS(it)) != 2 { // PySequence_Fast_GET_SIZE(it)
			PyErr_SetString(ts, PyExc_TypeError,
				"items() returned item which size is not 2")
			goto error
		}

		// borrowed
		key := PySequence_Fast_ITEMS(it)[0]   // PySequence_Fast_GET_ITEM(it, 0)
		value := PySequence_Fast_ITEMS(it)[1] // PySequence_Fast_GET_ITEM(it, 1)
		// items or it may be cleared while accessing __abstractmethod__
		// So we need to keep strong reference for key
		is_abstract := _PyObject_IsAbstract(ts, value)
		if is_abstract < 0 ||
			(is_abstract != 0 && PySet_Add(ts, abstracts, key) < 0) {
			goto error
		}
	}

	/* Stage 2: inherited abstract methods. */
	bases = PyObject_GetAttr(ts, self, _Py_ID.__bases__.value())
	if bases.IsNULL() {
		goto error
	}
	if !PyTuple_Check(bases) {
		PyErr_SetString(ts, PyExc_TypeError, "__bases__ is not tuple")
		goto error
	}

	for pos := 0; pos < PyTuple_GET_SIZE(asTuple(bases)); pos++ {
		item := PyTuple_GET_ITEM(asTuple(bases), pos) // borrowed
		var base_abstracts, iter Value

		if PyObject_GetOptionalAttr(ts, item, _Py_ID.__abstractmethods__.value(),
			&base_abstracts) < 0 {
			goto error
		}
		if base_abstracts.IsNULL() {
			continue
		}
		if iter = PyObject_GetIter(ts, base_abstracts); iter.IsNULL() {
			goto error
		}
		var key, value Value
		for key = PyIter_Next(ts, iter); !key.IsNULL(); key = PyIter_Next(ts, iter) {
			if PyObject_GetOptionalAttr(ts, self, key, &value) < 0 {
				goto error
			}
			if value.IsNULL() {
				continue
			}

			is_abstract := _PyObject_IsAbstract(ts, value)
			if is_abstract < 0 ||
				(is_abstract != 0 && PySet_Add(ts, abstracts, key) < 0) {
				goto error
			}
		}
		if PyErr_Occurred(ts) != nil {
			goto error
		}
	}

	if PyObject_SetAttr(ts, self, _Py_ID.__abstractmethods__.value(), abstracts) < 0 {
		goto error
	}

	ret = 0
error:
	return ret
}

// COLLECTION_FLAGS (Py_TPFLAGS_SEQUENCE | Py_TPFLAGS_MAPPING) is
// typeready.go's, of the same name and value.

/*[clinic input]
_abc._abc_init

    self: object
    /

Internal ABC helper for class set-up. Should be never used outside abc module.
[clinic start generated code]*/

func _abc__abc_init(ts *ThreadState, module, self Value) Value {
	state := get_abc_state(ts, module)
	var data Value
	if compute_abstract_methods(ts, self) < 0 {
		return NULL
	}

	/* Set up inheritance registry. */
	data = abc_data_new(ts, state._abc_data_type, nil, nil)
	if data.IsNULL() {
		return NULL
	}
	if PyObject_SetAttr(ts, self, _Py_ID._abc_impl.value(), data) < 0 {
		return NULL
	}
	/* If __abc_tpflags__ & COLLECTION_FLAGS is set, then set the corresponding bit(s)
	 * in the new class.
	 * Used by collections.abc.Sequence and collections.abc.Mapping to indicate
	 * their special status w.r.t. pattern matching. */
	if PyType_Check(self) {
		cls := asType(self)
		dict := _PyType_GetDict(ts, cls)
		flags := NULL
		if PyDict_Pop(ts, dict.value(), _Py_ID.__abc_tpflags__.value(), &flags) < 0 {
			return NULL
		}
		if flags.IsNULL() || !PyLong_CheckExact(flags) {
			return Py_None
		}

		val := PyLong_AsLong(ts, flags)
		if val == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if (val & COLLECTION_FLAGS) == COLLECTION_FLAGS {
			PyErr_SetString(ts, PyExc_TypeError, "__abc_tpflags__ cannot be both Py_TPFLAGS_SEQUENCE and Py_TPFLAGS_MAPPING")
			return NULL
		}
		_PyType_SetFlags(asType(self), 0, uint64(val&COLLECTION_FLAGS))
	}
	return Py_None
}

const _abc__abc_init__doc__ = "_abc_init($module, self, /)\n" +
	"--\n" +
	"\n" +
	"Internal ABC helper for class set-up. Should be never used outside abc module."

// abcCompanions maps a type to orochi's types that _abc_register
// registers with each ABC the type is registered with, right after it
// (orochi). The raw stream of orochi's embedded standard streams is
// stdioRawIO (stdio_rawio_unix.go), where CPython's is _io.FileIO, which
// io.py registers with io.RawIOBase as it is imported: stdioRawIO is
// FileIO's companion, so the start-up need not import io to register it,
// as CPython's start-up does not import io. The map is filled by init
// functions and only read afterwards.
var abcCompanions = map[*TypeObject][]*TypeObject{}

/*[clinic input]
_abc._abc_register

    self: object
    subclass: object
    /

Internal ABC helper for subclasss registration. Should be never used outside abc module.
[clinic start generated code]*/

func _abc__abc_register_impl(ts *ThreadState, module, self, subclass Value) Value {
	if _abc_register_one(ts, module, self, subclass).IsNULL() {
		return NULL
	}
	// orochi: abcCompanions. _abc_register_one has checked that subclass
	// is a type.
	for _, t := range abcCompanions[asType(subclass)] {
		if _abc_register_one(ts, module, self, typeValue(t)).IsNULL() {
			return NULL
		}
	}
	return subclass
}

// _abc_register_one registers subclass with the ABC self: the body of
// CPython's _abc__abc_register_impl.
func _abc_register_one(ts *ThreadState, module, self, subclass Value) Value {
	if !PyType_Check(subclass) {
		PyErr_SetString(ts, PyExc_TypeError, "Can only register classes")
		return NULL
	}
	result := PyObject_IsSubclass(ts, subclass, self)
	if result > 0 {
		return subclass /* Already a subclass. */
	}
	if result < 0 {
		return NULL
	}
	/* Subtle: test for cycles *after* testing for "already a subclass";
	   this means we allow X.register(X) and interpret it as a no-op. */
	result = PyObject_IsSubclass(ts, self, subclass)
	if result > 0 {
		/* This would create a cycle, which is bad for the algorithm below. */
		PyErr_SetString(ts, PyExc_RuntimeError, "Refusing to create an inheritance cycle")
		return NULL
	}
	if result < 0 {
		return NULL
	}
	impl := _get_impl(ts, module, self)
	if impl == nil {
		return NULL
	}
	if _add_to_weak_set(ts, impl, &impl._abc_registry, subclass) < 0 {
		return NULL
	}

	/* Invalidate negative cache */
	increment_invalidation_counter(get_abc_state(ts, module))

	/* Set Py_TPFLAGS_SEQUENCE or Py_TPFLAGS_MAPPING flag */
	if PyType_Check(self) {
		collection_flag := PyType_GetFlags(asType(self)) & COLLECTION_FLAGS
		if collection_flag != 0 {
			_PyType_SetFlagsRecursive(ts, asType(subclass),
				COLLECTION_FLAGS,
				collection_flag)
		}
	}
	return subclass
}

const _abc__abc_register__doc__ = "_abc_register($module, self, subclass, /)\n" +
	"--\n" +
	"\n" +
	"Internal ABC helper for subclasss registration. Should be never used outside abc module."

func _abc__abc_register(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "_abc_register", nargs, 2, 2) {
		return NULL
	}
	self := args[0]
	subclass := args[1]
	return _abc__abc_register_impl(ts, module, self, subclass)
}

/*[clinic input]
_abc._abc_instancecheck

    self: object
    instance: object
    /

Internal ABC helper for instance checks. Should be never used outside abc module.
[clinic start generated code]*/

func _abc__abc_instancecheck_impl(ts *ThreadState, module, self, instance Value) Value {
	var subtype, result, subclass Value
	var incache int
	impl := _get_impl(ts, module, self)
	if impl == nil {
		return NULL
	}

	if PyObject_GetOptionalAttr(ts, instance, _Py_ID.__class__.value(), &subclass) < 0 {
		return NULL
	}
	if subclass.IsNULL() {
		/* Fall back to the type when the instance has no __class__, matching
		   the behaviour of the built-in isinstance() (gh-153772). */
		subclass = typeValue(Py_TYPE(instance))
	}
	/* Inline the cache checking. */
	incache = _in_weak_set(ts, impl, &impl._abc_cache, subclass)
	if incache < 0 {
		goto end
	}
	if incache > 0 {
		result = Py_True
		goto end
	}
	subtype = typeValue(Py_TYPE(instance))
	if Is(subtype, subclass) {
		if get_cache_version(impl) == get_invalidation_counter(get_abc_state(ts, module)) {
			incache = _in_weak_set(ts, impl, &impl._abc_negative_cache, subclass)
			if incache < 0 {
				goto end
			}
			if incache > 0 {
				result = Py_False
				goto end
			}
		}
		/* Fall back to the subclass check. */
		result = PyObject_CallMethodOneArg(ts, self, _Py_ID.__subclasscheck__.value(),
			subclass)
		goto end
	}
	// orochi: C takes a reference to subtype here, as __subclasscheck__
	// can change the instance's type; Go's subtype stays valid on its own.
	result = PyObject_CallMethodOneArg(ts, self, _Py_ID.__subclasscheck__.value(),
		subclass)
	if result.IsNULL() {
		goto end
	}

	switch PyObject_IsTrue(ts, result) {
	case -1:
		result = NULL
	case 0:
		result = PyObject_CallMethodOneArg(ts, self, _Py_ID.__subclasscheck__.value(),
			subtype)
	case 1: // Nothing to do.
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}

end:
	return result
}

const _abc__abc_instancecheck__doc__ = "_abc_instancecheck($module, self, instance, /)\n" +
	"--\n" +
	"\n" +
	"Internal ABC helper for instance checks. Should be never used outside abc module."

func _abc__abc_instancecheck(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "_abc_instancecheck", nargs, 2, 2) {
		return NULL
	}
	self := args[0]
	instance := args[1]
	return _abc__abc_instancecheck_impl(ts, module, self, instance)
}

/*[clinic input]
_abc._abc_subclasscheck

    self: object
    subclass: object
    /

Internal ABC helper for subclasss checks. Should be never used outside abc module.
[clinic start generated code]*/

func _abc__abc_subclasscheck_impl(ts *ThreadState, module, self, subclass Value) Value {
	if !PyType_Check(subclass) {
		PyErr_SetString(ts, PyExc_TypeError, "issubclass() arg 1 must be a class")
		return NULL
	}

	var ok, subclasses, result Value
	var state *_abcmodule_state
	var pos int
	var incache int
	var invalidation_counter uint64
	impl := _get_impl(ts, module, self)
	if impl == nil {
		return NULL
	}

	/* 1. Check cache. */
	incache = _in_weak_set(ts, impl, &impl._abc_cache, subclass)
	if incache < 0 {
		goto end
	}
	if incache > 0 {
		result = Py_True
		goto end
	}

	state = get_abc_state(ts, module)
	/* 2. Check negative cache; may have to invalidate. */
	invalidation_counter = get_invalidation_counter(state)
	if get_cache_version(impl) < invalidation_counter {
		/* Invalidate the negative cache. */
		var negative_cache Value
		negative_cache = impl._abc_negative_cache
		if !negative_cache.IsNULL() && PySet_Clear(ts, negative_cache) < 0 {
			goto end
		}
		set_cache_version(impl, invalidation_counter)
	} else {
		incache = _in_weak_set(ts, impl, &impl._abc_negative_cache, subclass)
		if incache < 0 {
			goto end
		}
		if incache > 0 {
			result = Py_False
			goto end
		}
	}

	/* 3. Check the subclass hook. */
	ok = PyObject_CallMethodOneArg(ts,
		self, _Py_ID.__subclasshook__.value(), subclass)
	if ok.IsNULL() {
		goto end
	}
	if Is(ok, Py_True) {
		if _add_to_weak_set(ts, impl, &impl._abc_cache, subclass) < 0 {
			goto end
		}
		result = Py_True
		goto end
	}
	if Is(ok, Py_False) {
		if _add_to_weak_set(ts, impl, &impl._abc_negative_cache, subclass) < 0 {
			goto end
		}
		result = Py_False
		goto end
	}
	if !Is(ok, Py_NotImplemented) {
		PyErr_SetString(ts, PyExc_AssertionError, "__subclasshook__ must return either"+
			" False, True, or NotImplemented")
		goto end
	}

	/* 4. Check if it's a direct subclass. */
	if PyType_IsSubtype(asType(subclass), asType(self)) {
		if _add_to_weak_set(ts, impl, &impl._abc_cache, subclass) < 0 {
			goto end
		}
		result = Py_True
		goto end
	}

	/* 5. Check if it's a subclass of a registered class (recursive). */
	if subclasscheck_check_registry(ts, impl, subclass, &result) != 0 {
		// Exception occurred or result is set.
		goto end
	}

	/* 6. Check if it's a subclass of a subclass (recursive). */
	// orochi: PyObject_CallMethod(self, "__subclasses__", NULL), written
	// out as Objects/call.c's callmethod makes the call: the attribute,
	// which must be callable, called without arguments.
	subclasses = PyObject_GetAttrString(ts, self, "__subclasses__")
	if !subclasses.IsNULL() {
		if !PyCallable_Check(subclasses) {
			PyErr_Format(ts, PyExc_TypeError,
				"attribute of type '%.200s' is not callable",
				Py_TYPE(subclasses).TpName)
			subclasses = NULL
		} else {
			subclasses = _PyObject_CallNoArgs(ts, subclasses)
		}
	}
	if subclasses.IsNULL() {
		goto end
	}
	if !PyList_Check(subclasses) {
		PyErr_SetString(ts, PyExc_TypeError, "__subclasses__() must return a list")
		goto end
	}
	for pos = 0; pos < PyList_GET_SIZE(asList(subclasses)); pos++ {
		scls := PyList_GetItemRef(ts, subclasses, pos)
		if scls.IsNULL() {
			goto end
		}
		r := PyObject_IsSubclass(ts, subclass, scls)
		if r > 0 {
			if _add_to_weak_set(ts, impl, &impl._abc_cache, subclass) < 0 {
				goto end
			}
			result = Py_True
			goto end
		}
		if r < 0 {
			goto end
		}
	}

	/* No dice; update negative cache. */
	if _add_to_weak_set(ts, impl, &impl._abc_negative_cache, subclass) < 0 {
		goto end
	}
	result = Py_False

end:
	return result
}

const _abc__abc_subclasscheck__doc__ = "_abc_subclasscheck($module, self, subclass, /)\n" +
	"--\n" +
	"\n" +
	"Internal ABC helper for subclasss checks. Should be never used outside abc module."

func _abc__abc_subclasscheck(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "_abc_subclasscheck", nargs, 2, 2) {
		return NULL
	}
	self := args[0]
	subclass := args[1]
	return _abc__abc_subclasscheck_impl(ts, module, self, subclass)
}

// subclasscheck_check_registry checks whether subclass is a subclass of a
// class in the registry of impl.
// Return -1 when exception occurred.
// Return 1 when result is set.
// Return 0 otherwise.
func subclasscheck_check_registry(ts *ThreadState, impl *_abc_data, subclass Value,
	result *Value) int {
	// Fast path: check subclass is in weakref directly.
	ret := _in_weak_set(ts, impl, &impl._abc_registry, subclass)
	if ret < 0 {
		*result = NULL
		return -1
	}
	if ret > 0 {
		*result = Py_True
		return 1
	}

	var registry_shared Value
	registry_shared = impl._abc_registry
	if registry_shared.IsNULL() {
		return 0
	}

	// Make a local copy of the registry to protect against concurrent
	// modifications of _abc_registry.
	registry := PyFrozenSet_New(ts, registry_shared)
	if registry.IsNULL() {
		return -1
	}
	var key Value
	pos := 0
	var hash Py_hash_t

	for _PySet_NextEntry(registry, &pos, &key, &hash) {
		var rkey Value
		if PyWeakref_GetRef(ts, key, &rkey) < 0 {
			// Someone inject non-weakref type in the registry.
			ret = -1
			break
		}

		if rkey.IsNULL() {
			continue
		}
		r := PyObject_IsSubclass(ts, subclass, rkey)
		if r < 0 {
			ret = -1
			break
		}
		if r > 0 {
			if _add_to_weak_set(ts, impl, &impl._abc_cache, subclass) < 0 {
				ret = -1
				break
			}
			*result = Py_True
			ret = 1
			break
		}
	}

	return ret
}

/*[clinic input]
_abc.get_cache_token

Returns the current ABC cache token.

The token is an opaque object (supporting equality testing) identifying
the current version of the ABC cache for virtual subclasses.  The token
changes with every call to register() on any ABC.
[clinic start generated code]*/

func _abc_get_cache_token_impl(ts *ThreadState, module Value) Value {
	state := get_abc_state(ts, module)
	return PyLong_FromUnsignedLongLong(get_invalidation_counter(state))
}

const _abc_get_cache_token__doc__ = "get_cache_token($module, /)\n" +
	"--\n" +
	"\n" +
	"Returns the current ABC cache token.\n" +
	"\n" +
	"The token is an opaque object (supporting equality testing) identifying\n" +
	"the current version of the ABC cache for virtual subclasses.  The token\n" +
	"changes with every call to register() on any ABC."

func _abc_get_cache_token(ts *ThreadState, module Value) Value {
	return _abc_get_cache_token_impl(ts, module)
}

var (
	_ABC__RESET_REGISTRY_METHODDEF = PyMethodDef{MlName: "_reset_registry",
		MlMeth: methO(_abc__reset_registry), MlFlags: METH_O, MlDoc: _abc__reset_registry__doc__}
	_ABC__RESET_CACHES_METHODDEF = PyMethodDef{MlName: "_reset_caches",
		MlMeth: methO(_abc__reset_caches), MlFlags: METH_O, MlDoc: _abc__reset_caches__doc__}
	_ABC__GET_DUMP_METHODDEF = PyMethodDef{MlName: "_get_dump",
		MlMeth: methO(_abc__get_dump), MlFlags: METH_O, MlDoc: _abc__get_dump__doc__}
	_ABC__ABC_INIT_METHODDEF = PyMethodDef{MlName: "_abc_init",
		MlMeth: methO(_abc__abc_init), MlFlags: METH_O, MlDoc: _abc__abc_init__doc__}
	_ABC__ABC_REGISTER_METHODDEF = PyMethodDef{MlName: "_abc_register",
		MlMeth: methFastcall(_abc__abc_register), MlFlags: METH_FASTCALL, MlDoc: _abc__abc_register__doc__}
	_ABC__ABC_INSTANCECHECK_METHODDEF = PyMethodDef{MlName: "_abc_instancecheck",
		MlMeth: methFastcall(_abc__abc_instancecheck), MlFlags: METH_FASTCALL, MlDoc: _abc__abc_instancecheck__doc__}
	_ABC__ABC_SUBCLASSCHECK_METHODDEF = PyMethodDef{MlName: "_abc_subclasscheck",
		MlMeth: methFastcall(_abc__abc_subclasscheck), MlFlags: METH_FASTCALL, MlDoc: _abc__abc_subclasscheck__doc__}
	_ABC_GET_CACHE_TOKEN_METHODDEF = PyMethodDef{MlName: "get_cache_token",
		MlMeth: methNoargs(_abc_get_cache_token), MlFlags: METH_NOARGS, MlDoc: _abc_get_cache_token__doc__}
)

var _abcmodule_methods = []PyMethodDef{
	_ABC_GET_CACHE_TOKEN_METHODDEF,
	_ABC__ABC_INIT_METHODDEF,
	_ABC__RESET_REGISTRY_METHODDEF,
	_ABC__RESET_CACHES_METHODDEF,
	_ABC__GET_DUMP_METHODDEF,
	_ABC__ABC_REGISTER_METHODDEF,
	_ABC__ABC_INSTANCECHECK_METHODDEF,
	_ABC__ABC_SUBCLASSCHECK_METHODDEF,
}

// _abcmodule_exec fills in the _abc module.
func _abcmodule_exec(ts *ThreadState, module Value) int {
	// orochi: the state is the interpreter's, which _abc_get_state makes
	// the first time with the counter at 0 (C sets it to 0 here) and the
	// static _abc_data type (C makes it here with
	// PyType_FromModuleAndSpec); see the file's comment.
	state := _abc_get_state(ts)
	if state == nil {
		return -1
	}
	PyModule_SetState(module, state)

	return 0
}

var _abcmodule = PyModuleDef{
	MName:    "_abc",
	MDoc:     _abc__doc__,
	MMethods: _abcmodule_methods,
	MExec:    _abcmodule_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__abc makes the _abc module.
func PyInit__abc(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_abcmodule)
}

func init() {
	// _abc_data_type_spec_slots and _abc_data_type_spec.
	_abc_data_type = TypeObject{
		TpName:      "_abc._abc_data",
		TpBasicsize: 48, // sizeof(_abc_data)
		TpDoc:       abc_data_doc,
		TpNew:       abc_data_new,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		layout:      layoutOf[_abc_data](0),
	}

	registerStaticType(&_abc_data_type)

	PyImport_AppendInittab("_abc", PyInit__abc)
}
