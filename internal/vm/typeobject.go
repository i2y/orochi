// Translates the core of Objects/typeobject.c of CPython 3.15.3: type and
// object, readying types (inheritance of slots, the MRO), attribute lookup
// on types, instance layout and the creation of classes (type.__new__).
// The slot machinery (slotdefs, update_slot, slot_* and wrap_*) is in
// typeslots.go.

package vm

import (
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"unsafe"
	"weak"
)

// layout says how the instances of a type are laid out in Go memory
// (orochi: in place of the Go-invisible parts of tp_basicsize, tp_itemsize,
// tp_dictoffset and tp_weaklistoffset, which keep CPython's values for
// solid_base and the __basicsize__ family).
type layout struct {
	// newObject allocates a zeroed instance.
	newObject func() *Object

	// goType is the Go type of the instance, for gc.get_referents, which
	// scans the fields of types without a translation of tp_traverse.
	goType reflect.Type

	// dictOffset is the offset of the *DictObject that holds the
	// instance's __dict__, or 0 when instances have none.
	dictOffset uintptr

	// weaklistOffset is the offset of the *weakrefList that holds the
	// instance's weak references, or 0 when instances have none
	// (_PyObject_GET_WEAKREFS_LISTPTR in weakrefobject.go).
	weaklistOffset uintptr

	// extOffset is the offset of the instExt of the instance, or 0 when
	// instances have none (they are not instances of a class).
	extOffset uintptr

	// nslots is the length of instExt.slots: the __slots__ of the class and
	// of its bases.
	nslots int

	// extended is the layout of the instances of classes that derive from
	// a type of this layout: extended[T] of the type's struct T.
	extended *layout

	// bare says that this is the layout of a class whose instances have
	// nothing beyond the struct of the solid built-in base, and so no instExt.
	bare bool

	// host is what the host keeps with the types of this layout, the host
	// types (hosttype.go), or nil for every other type.
	host any
}

// instExt is what instances of classes add to the struct of their solid
// built-in base: the attribute dict (or shape storage), __slots__ and weak
// references.
type instExt struct {
	instExtTestcapi
	dict        *DictObject
	slots       []Value
	weaklist    *weakrefList
	shape       *instanceShape
	shapeValues []Value
}

// extended is the struct of the instances of classes whose solid built-in
// base has the struct T.
type extended[T any] struct {
	base T
	ext  instExt
}

// layoutOf returns the layout of a built-in type whose instances are a T,
// which starts with Object. dictOffset is the offset of T's own dict
// field, or 0.
func layoutOf[T any](dictOffset uintptr) *layout {
	var e extended[T]
	extDict := dictOffset
	if extDict == 0 {
		extDict = unsafe.Offsetof(e.ext) + unsafe.Offsetof(e.ext.dict)
	}
	return &layout{
		newObject:  func() *Object { return (*Object)(unsafe.Pointer(new(T))) },
		goType:     reflect.TypeOf((*T)(nil)).Elem(),
		dictOffset: dictOffset,
		extended: &layout{
			newObject:  func() *Object { return (*Object)(unsafe.Pointer(new(extended[T]))) },
			goType:     reflect.TypeOf((*extended[T])(nil)).Elem(),
			dictOffset: extDict,
			extOffset:  unsafe.Offsetof(e.ext),
		},
	}
}

// layoutOfWeak returns the layout of a built-in type whose instances are a
// T that holds its list of weak references in the field that weaklist
// returns the address of (tp_weaklistoffset != 0). dictOffset is as for
// layoutOf.
func layoutOfWeak[T any](dictOffset uintptr, weaklist func(*T) **weakrefList) *layout {
	var x T
	offset := uintptr(unsafe.Pointer(weaklist(&x))) - uintptr(unsafe.Pointer(&x))
	if offset == 0 || offset >= unsafe.Sizeof(x) {
		panic("orochi: layoutOfWeak: the weak reference list is not a field of the struct")
	}
	l := layoutOf[T](dictOffset)
	l.weaklistOffset = offset
	l.extended.weaklistOffset = offset
	return l
}

// instExtOf returns the instExt of obj, whose type's layout has one.
func instExtOf(obj Value, l *layout) *instExt {
	return (*instExt)(unsafe.Add(unsafe.Pointer(obj.O), l.extOffset))
}

// isFunc reports whether the function values a and b are the same
// function: C's comparison of function pointers, which Go only allows with
// nil. Top-level functions have one function value each.
func isFunc[F any](a, b F) bool {
	return *(*unsafe.Pointer)(unsafe.Pointer(&a)) == *(*unsafe.Pointer)(unsafe.Pointer(&b))
}

// funcPtr returns the pointer that the function value f holds.
func funcPtr[F any](f F) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&f)) }

// slotIs is isFunc for the slot of a type object at slot, which it reads in
// place: isFunc's copy of the slot's value is a variable whose address is
// taken, which can cost evalFast a store to its stack frame.
func slotIs[F any](slot *F, f F) bool { return *(*unsafe.Pointer)(unsafe.Pointer(slot)) == funcPtr(f) }

// The static built-in types, readied once per process (orochi: CPython
// readies them per interpreter, keeping per-interpreter state for their
// subclasses; here they are immutable once ready and shared, and the heap
// subclasses of each are kept per interpreter).
var (
	staticTypes     []*TypeObject
	staticTypesOnce failOnce
	// staticTypeSubclasses are the static subclasses of each static type.
	staticTypeSubclasses map[*TypeObject][]*TypeObject
	// staticTypesReady is set once the static types are ready.
	staticTypesReady bool
)

// registerStaticType adds t to the static types to ready. The init
// functions that fill in the static types call it.
func registerStaticType(t *TypeObject) { staticTypes = append(staticTypes, t) }

// initStaticTypes readies the static types once.
func initStaticTypes() {
	staticTypesOnce.Do(func() {
		// The hashes of the static strings are made below, with the
		// secret that the first run's configuration has set by now
		// (pycore_init_runtime); it is random for a caller without one.
		_Py_HashRandomization_Init(&PyConfig{})
		interp := &Interpreter{
			typeCache:        new_type_cache(),
			staticSubclasses: make(map[*TypeObject][]weak.Pointer[TypeObject]),
			keepsInterned:    true,
		}
		ts := &ThreadState{interp: interp, cRecursionRemaining: defaultCRecursionLimit, pyRecursionRemaining: defaultRecursionLimit}
		// init_global_interned_strings: the static strings are interned
		// before anything else, so that interning an equal string gives
		// them (_PyUnicode_InitStaticStrings).
		for _, g := range globalStrings {
			if internStr(interp, *g.field) != *g.field {
				panic("orochi: two static strings are " + g.s)
			}
		}
		// ... and so are the one-character strings of the code points below
		// 256 (LATIN1), which are singletons: a string of one of them is
		// always interned, whichever process marshals it.
		for _, s := range latin1 {
			if internStr(interp, s) != s {
				panic("orochi: two static strings are " + PyUnicode_AsUTF8(s))
			}
		}
		staticTypeSubclasses = make(map[*TypeObject][]*TypeObject)
		for _, t := range staticTypes {
			if PyType_Ready(ts, t) < 0 {
				panic("orochi: cannot ready the static type " + t.TpName + ": " + formatExceptionForPanic(ts))
			}
		}
		// orochi: NoneType has its comparison methods now, which call
		// _Py_BaseObject_RichCompare. That function answers what a
		// comparison without the slot falls back to, so the slot is taken
		// out: a comparison with None, of which there are many, then makes no
		// call for it.
		_PyNone_Type.TpRichcompare = nil
		_PyExc_InitTypes()
		if _PyInterpolation_InitTypes(ts) < 0 {
			panic("orochi: cannot initialize the interpolation type: " + formatExceptionForPanic(ts))
		}
		// pycore_init_types: _PyErr_InitTypes (sys.unraisablehook's
		// argument type).
		if _PyStatus_EXCEPTION(_PyErr_InitTypes(ts)) {
			panic("orochi: cannot initialize the UnraisableHookArgs type: " + formatExceptionForPanic(ts))
		}
		// pycore_init_types: _PyContext_Init (Token.MISSING).
		if _PyStatus_EXCEPTION(_PyContext_Init(ts, interp)) {
			panic("orochi: cannot initialize the context types: " + formatExceptionForPanic(ts))
		}
		// orochi: what modules put in the dicts of their static types.
		for _, init := range staticTypeInits {
			if init(ts) < 0 {
				panic("orochi: cannot initialize the static types: " + formatExceptionForPanic(ts))
			}
		}
		for _, t := range staticTypes {
			if !assign_version_tag(ts, t) {
				panic("orochi: no version tag for the static type " + t.TpName)
			}
		}
		// The empty string is CPython's _Py_STR(empty), one of the static
		// strings that are interned at start-up.
		if internStr(interp, unicode_empty) != unicode_empty {
			panic("orochi: two empty static strings")
		}
		// The other literals of struct _Py_global_strings: strings whose
		// identity every interpreter shares.
		for _, s := range []string{
			"<dictcomp>", "<genexpr>", "<lambda>", "<listcomp>", "<module>",
			"<NULL>", "<setcomp>", "<string>", "<unknown>", "}}", "{{", "%%",
			".defaults", ".<locals>", ".format", "<GC>", ".generic_base",
			"json.decoder", ".kwdefaults", "list index out of range",
			"<native>", "1e309", ".type_params", "utf-8",
		} {
			PyUnicode_InternFromString(ts, s)
		}
		// The strings interned while the static types were readied are those
		// that every interpreter shares.
		for _, s := range interp.interned.strs {
			if s != nil {
				s.interned = SSTATE_INTERNED_IMMORTAL_STATIC
				unicodeHash(s)
			}
		}
		sharedStrs.add(&interp.interned)
		nstatic = sharedStrs.n.Load()
		freezeSharedObjects(ts)
		staticTypesReady = true
	})
}

// formatExceptionForPanic describes the exception being raised, for
// panics about broken invariants.
func formatExceptionForPanic(ts *ThreadState) string {
	exc := ts.currentException
	if exc.IsNULL() {
		return "no exception"
	}
	name := Py_TYPE(exc).TpName
	if PyExceptionInstance_Check(exc) {
		args := asBaseException(exc).args
		if args != nil && len(args.ObItem) > 0 && PyUnicode_Check(args.ObItem[0]) {
			return name + ": " + PyUnicode_AsUTF8(asStr(args.ObItem[0]))
		}
	}
	return name
}

// _PyType_IsReady reports whether PyType_Ready has run on t.
func _PyType_IsReady(t *TypeObject) bool { return t.TpDict != nil }

func start_readying(t *TypeObject) { t.TpFlags |= Py_TPFLAGS_READYING }
func stop_readying(t *TypeObject)  { t.TpFlags &^= Py_TPFLAGS_READYING }
func is_readying(t *TypeObject) bool {
	return t.TpFlags&Py_TPFLAGS_READYING != 0
}

func lookup_tp_bases(t *TypeObject) *TupleObject { return t.TpBases }
func lookup_tp_mro(t *TypeObject) *TupleObject   { return t.TpMro }

// add_subclass records type as a subclass of base.
func add_subclass(ts *ThreadState, base, typ *TypeObject) int {
	if base.TpFlags&_Py_TPFLAGS_STATIC_BUILTIN != 0 {
		if !staticTypesReady {
			staticTypeSubclasses[base] = append(staticTypeSubclasses[base], typ)
			return 0
		}
		ts.interp.staticSubclasses[base] = appendSubclass(ts.interp.staticSubclasses[base], typ)
		return 0
	}
	base.tpSubclasses = appendSubclass(base.tpSubclasses, typ)
	return 0
}

// appendSubclass appends typ to refs, the subclasses of a type. It drops the
// ones that Go has freed before the list grows (C's type_dealloc_common removes
// a type from the subclasses of its bases). A loop may still run over refs, so
// what is kept is copied.
func appendSubclass(refs []weak.Pointer[TypeObject], typ *TypeObject) []weak.Pointer[TypeObject] {
	if len(refs) == cap(refs) && len(refs) >= 16 {
		live := make([]weak.Pointer[TypeObject], 0, len(refs))
		for _, r := range refs {
			if r.Value() != nil {
				live = append(live, r)
			}
		}
		if len(live) > len(refs)/2 {
			live = slices.Grow(live, len(refs))
		}
		refs = live
	}
	return append(refs, weak.Make(typ))
}

// subclassesOf returns the live subclasses of t, in the order they were
// added (CPython's lookup_tp_subclasses, as a list).
func subclassesOf(ts *ThreadState, t *TypeObject) []*TypeObject {
	var refs []weak.Pointer[TypeObject]
	var res []*TypeObject
	if t.TpFlags&_Py_TPFLAGS_STATIC_BUILTIN != 0 {
		res = append(res, staticTypeSubclasses[t]...)
		refs = ts.interp.staticSubclasses[t]
	} else {
		refs = t.tpSubclasses
	}
	for _, r := range refs {
		if s := r.Value(); s != nil {
			res = append(res, s)
		}
	}
	return res
}

// remove_subclass removes typ from the subclasses of base.
func remove_subclass(ts *ThreadState, base, typ *TypeObject) {
	var refs []weak.Pointer[TypeObject]
	if base.TpFlags&_Py_TPFLAGS_STATIC_BUILTIN != 0 {
		refs = ts.interp.staticSubclasses[base]
	} else {
		refs = base.tpSubclasses
	}
	var kept []weak.Pointer[TypeObject]
	for _, r := range refs {
		if s := r.Value(); s != nil && s != typ {
			kept = append(kept, r)
		}
	}
	if base.TpFlags&_Py_TPFLAGS_STATIC_BUILTIN != 0 {
		ts.interp.staticSubclasses[base] = kept
	} else {
		base.tpSubclasses = kept
	}
}

// The version tags of types: static types have tags up to
// _Py_MAX_GLOBAL_TYPE_VERSION_TAG, heap types the tags after.
const (
	_Py_TYPE_BASE_VERSION_TAG       = 2 << 16
	_Py_MAX_GLOBAL_TYPE_VERSION_TAG = _Py_TYPE_BASE_VERSION_TAG - 1
	MAX_VERSIONS_PER_CLASS          = 1000
	_Py_ATTR_CACHE_UNUSED           = 30000 // (see tp_versions_used)
)

// nextGlobalVersionTag is the next version tag of a type with
// Py_TPFLAGS_IMMUTABLETYPE. orochi: the static types are shared by the
// interpreters, which run in parallel, so it is atomic where CPython takes
// the type lock.
var nextGlobalVersionTag atomic.Uint32

func init() { nextGlobalVersionTag.Store(1) }

// type_modified_unlocked invalidates any cached data for the specified
// type and all subclasses. This function is called after the base
// classes, mro, or attributes of the type are altered.
//
// Invariants:
//
//   - before tp_version_tag can be set on a type, it must first be set on
//     all super types.
//
// This function clears the tp_version_tag of a type (so it must first
// clear it on all subclasses). The tp_version_tag value is meaningless when
// equal to zero. We don't assign new version tags eagerly, but only as
// needed.
//
// orochi: a loop, and so are the other walks over the subclasses below. With a
// metaclass that has a short mro(), a chain of classes can be longer than what
// fits on the stack of Go.
func type_modified_unlocked(ts *ThreadState, t *TypeObject) {
	if t.TpVersionTag == 0 {
		return
	}
	// Cannot modify static builtin types.
	todo := subclassesOf(ts, t)
	t.invalidate()
	for len(todo) != 0 {
		t := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if t.TpVersionTag != 0 {
			todo = append(todo, subclassesOf(ts, t)...)
			t.invalidate()
		}
	}
}

// invalidate takes the version tag of t away, without its subclasses.
func (t *TypeObject) invalidate() {
	if t.aotWatch != nil {
		t.aotWatch.changed()
	}
	t.TpVersionTag = 0 // 0 is not a valid version tag
	t.forgetMethods()
}

// PyType_Modified invalidates the version tags of t and its subclasses.
func PyType_Modified(ts *ThreadState, t *TypeObject) {
	// Quick check without the lock held
	if t.TpVersionTag == 0 {
		return
	}
	type_modified_unlocked(ts, t)
}

// PyType_ModifiedInPlace is PyType_Modified for a class in whose __bases__ and __mro__ its
// module has put other classes than it was made with. The class gets no version any more,
// so nothing keeps what a look-up finds: those classes do not have it in their lists of
// subclasses, and a change of one of them does not reach it.
func PyType_ModifiedInPlace(ts *ThreadState, t *TypeObject) {
	type_modified_unlocked(ts, t)
	t.tpVersionsUsed = _Py_ATTR_CACHE_UNUSED
}

// type_set_flags sets the flags of tp. (orochi: C stores them with a
// relaxed atomic store under the type lock; the interpreter's threads run
// one at a time, so this is a plain store.)
func type_set_flags(tp *TypeObject, flags uint64) {
	tp.TpFlags = flags
}

// type_set_flags_with_mask replaces the flags of tp that mask selects with
// flags.
func type_set_flags_with_mask(tp *TypeObject, mask, flags uint64) {
	new_flags := (tp.TpFlags &^ mask) | flags
	type_set_flags(tp, new_flags)
}

// _PyType_GetSubclasses returns a new list of the live subclasses of self.
func _PyType_GetSubclasses(ts *ThreadState, self *TypeObject) Value {
	list := PyList_New(0)
	if list == nil {
		return NULL
	}
	// orochi: subclassesOf is lookup_tp_subclasses with type_from_ref
	// applied, skipping the subclasses that are gone.
	for _, subclass := range subclassesOf(ts, self) {
		if PyList_Append(ts, valueOf(list), typeValue(subclass)) < 0 {
			return NULL
		}
	}
	return valueOf(list)
}

// PyType_GetFlags returns the flags of type.
func PyType_GetFlags(t *TypeObject) uint64 {
	return t.TpFlags
}

// _PyType_IsHeapType reports whether type is a heap type in CPython: one
// that has Py_TPFLAGS_HEAPTYPE, or a static type that stands for a heap
// type of a spec (specSlots).
//
// orochi: CPython makes the types of most extension modules from specs, once
// per module object. orochi makes them once per process, as static types that
// the interpreters share, and what Python code sees of them is what it sees
// of the heap types: __flags__, __module__ in the dict, __annotations__,
// __sizeof__(). The internal checks of Py_TPFLAGS_HEAPTYPE are about the
// fields that only a type made at run time has.
func _PyType_IsHeapType(t *TypeObject) bool {
	return t.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 || t.specSlots
}

// type_get_flags is type.__flags__.
func type_get_flags(ts *ThreadState, tp Value) Value {
	t := asType(tp)
	flags := t.TpFlags
	if t.specSlots {
		flags = flags&^_Py_TPFLAGS_STATIC_BUILTIN | Py_TPFLAGS_HEAPTYPE
	}
	return MakeInt(int64(flags))
}

// PyType_GetModuleName returns type.__module__.
func PyType_GetModuleName(ts *ThreadState, t *TypeObject) Value {
	return type_module(ts, t)
}

// PyType_GetModuleByDef returns the module, made from def, of the first
// superclass of t that has one, in the order of t's MRO.
func PyType_GetModuleByDef(ts *ThreadState, t *TypeObject, def *PyModuleDef) Value {
	hasDef := func(module Value) bool {
		return !module.IsNULL() && PyModule_Check(module) && asModule(module).mdDef == def
	}
	if hasDef(t.HtModule.value()) {
		return t.HtModule.value()
	}
	if t.TpMro != nil {
		// The first item in the MRO is the type itself, which we already
		// checked above. We skip it in the loop.
		for _, super := range t.TpMro.ObItem[1:] {
			// Static types, which have no module, are skipped.
			if PyType_Check(super) && hasDef(asType(super).HtModule.value()) {
				return asType(super).HtModule.value()
			}
		}
	}
	return PyErr_Format(ts, PyExc_TypeError,
		"PyType_GetModuleByDef: No superclass of '%s' has the given module",
		t.TpName)
}

// _PyType_SetFlags replaces the flags of self that mask selects with flags.
func _PyType_SetFlags(self *TypeObject, mask, flags uint64) {
	type_set_flags_with_mask(self, mask, flags)
}

func set_flags_recursive(ts *ThreadState, self *TypeObject, mask, flags uint64) {
	for todo := []*TypeObject{self}; len(todo) != 0; {
		t := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if PyType_HasFeature(t, Py_TPFLAGS_IMMUTABLETYPE) || (t.TpFlags&mask) == flags {
			continue
		}
		type_set_flags_with_mask(t, mask, flags)
		todo = append(todo, subclassesOf(ts, t)...)
	}
}

// _PyType_SetFlagsRecursive replaces the flags of self and of its mutable
// subclasses that mask selects with flags.
func _PyType_SetFlagsRecursive(ts *ThreadState, self *TypeObject, mask, flags uint64) {
	/* Ideally, changing flags and invalidating the old version tag would happen
	   in one step. Invalidate first while holding TYPE_LOCK so readers
	   cannot assign a fresh tag from stale flags. Immutable types are skipped by
	   set_flags_recursive(). */
	if !PyType_HasFeature(self, Py_TPFLAGS_IMMUTABLETYPE) &&
		(self.TpFlags&mask) != flags {
		type_modified_unlocked(ts, self)
	}
	set_flags_recursive(ts, self, mask, flags)
}

// has_custom_mro checks if the mro method on type is overridden, i.e.,
// type(tp).mro is not type.mro.
func has_custom_mro(ts *ThreadState, tp *TypeObject) bool {
	ref1 := _PyType_Lookup(ts, Py_TYPE(typeValue(tp)), _Py_ID.mro)
	ref2 := _PyType_Lookup(ts, &PyType_Type, _Py_ID.mro)
	return !Is(ref1, ref2)
}

// type_mro_modified checks that all base classes or elements of the MRO
// of type are able to be cached. This function is called after the base
// classes or mro of the type are altered.
//
// Unset HAVE_VERSION_TAG and VALID_VERSION_TAG if the type has a custom MRO
// that includes a type which is not officially super type, or if the type
// implements its own mro() method (custom).
//
// Called from mro_internal, which will subsequently be called on each
// subclass when their mro is recursively updated.
func type_mro_modified(ts *ThreadState, t *TypeObject, bases *TupleObject, custom bool) {
	if custom {
		goto clear
	}
	for _, b := range bases.ObItem {
		cls := asType(b)
		if cls.tpVersionsUsed >= _Py_ATTR_CACHE_UNUSED {
			goto clear
		}
		if !is_subtype_with_mro(t.TpMro, t, cls) {
			goto clear
		}
	}
	return
clear:
	// orochi: the subclasses lose their versions here too, and not in the walk that
	// sets their MROs after this: an exception in the mro() of one of them ends it.
	type_modified_unlocked(ts, t)
	t.tpVersionsUsed = _Py_ATTR_CACHE_UNUSED
}

// assign_version_tag ensures that the tp_version_tag is valid. To respect
// the invariant, this must first be done on all super classes. Return false
// if this cannot be done, true if tp_version_tag is set.
func assign_version_tag(ts *ThreadState, t *TypeObject) bool {
	if t.TpVersionTag != 0 {
		return true
	}
	if !version_tag_possible(ts, t) {
		return false
	}
	for _, b := range t.TpBases.ObItem {
		if asType(b).TpVersionTag == 0 {
			return assign_version_tags(ts, t)
		}
	}
	return assign_version_tag_only(ts, t)
}

// assign_version_tags is assign_version_tag for t and the bases without a tag.
//
// orochi: C calls itself for the bases. todo has t, a base of it, a base of
// that and so on.
func assign_version_tags(ts *ThreadState, t *TypeObject) bool {
	todo := []*TypeObject{t}
next:
	for len(todo) != 0 {
		t := todo[len(todo)-1]
		if t.TpVersionTag == 0 {
			if !version_tag_possible(ts, t) {
				return false
			}
			for _, b := range t.TpBases.ObItem {
				if asType(b).TpVersionTag == 0 {
					todo = append(todo, asType(b))
					continue next
				}
			}
			if !assign_version_tag_only(ts, t) {
				return false
			}
		}
		todo = todo[:len(todo)-1]
	}
	return true
}

// version_tag_possible reports whether t can have a version tag.
func version_tag_possible(ts *ThreadState, t *TypeObject) bool {
	if !_PyType_HasFeature(t, Py_TPFLAGS_READY) {
		return false
	}
	if t.tpVersionsUsed >= MAX_VERSIONS_PER_CLASS {
		// (this includes `tp_versions_used == _Py_ATTR_CACHE_UNUSED`)
		return false
	}
	if bases_changing(ts, t) {
		return false // see type_set_bases
	}
	return true
}

// assign_version_tag_only is assign_version_tag for t, whose bases have tags.
func assign_version_tag_only(ts *ThreadState, t *TypeObject) bool {
	if t.TpFlags&Py_TPFLAGS_IMMUTABLETYPE != 0 {
		// static types
		// orochi: and the other immutable types. The interpreters share
		// the static types: a tag from one interpreter's counter could be
		// the tag of a heap type of another, whose caches that key on tags
		// would take one type for the other.
		for {
			tag := nextGlobalVersionTag.Load()
			if tag > _Py_MAX_GLOBAL_TYPE_VERSION_TAG {
				// We have run out of version numbers
				return false
			}
			if nextGlobalVersionTag.CompareAndSwap(tag, tag+1) {
				t.TpVersionTag = tag
				break
			}
		}
	} else {
		// heap types
		if !mro_from_bases(t) {
			t.tpVersionsUsed = _Py_ATTR_CACHE_UNUSED
			return false
		}
		if ts.interp.nextVersionTag == 0 {
			// We have run out of version numbers
			return false
		}
		t.TpVersionTag = ts.interp.nextVersionTag
		ts.interp.nextVersionTag++
	}
	t.tpVersionsUsed++
	return true
}

// mro_from_bases reports whether each class of the MRO of t, other than t, is in the
// MRO of one of its bases, which have versions. A change of such a class finds t
// through the subclasses (type_modified_unlocked).
//
// orochi: an MRO can hold other classes in more ways than type_mro_modified sees:
// through an mro() that takes itself out of the metaclass before has_custom_mro looks
// for it, and by an assignment of __bases__ that fails, or in the middle of which a new
// base gets other bases. C gives t a version all the same.
func mro_from_bases(t *TypeObject) bool {
	bases, mro := t.TpBases.ObItem, t.TpMro.ObItem
	first := asType(bases[0]).TpMro.ObItem
	var known map[*Object]bool // the classes of the bases' MROs, when there is much to compare
	for i, c := range mro {
		// The MRO of a class with one base is the class and the MRO of the base.
		if c.O == &t.Object || i > 0 && i <= len(first) && first[i-1].O == c.O {
			continue
		}
		if known == nil && len(bases)*len(mro) > 256 {
			known = map[*Object]bool{}
			for _, b := range bases {
				for _, c := range asType(b).TpMro.ObItem {
					known[c.O] = true
				}
			}
		}
		if known != nil {
			if !known[c.O] {
				return false
			}
		} else if !slices.ContainsFunc(bases, func(b Value) bool { return is_subtype_with_mro(asType(b).TpMro, asType(b), asType(c)) }) {
			return false
		}
	}
	return true
}

// check_set_special_type_attr checks that the special attribute name of
// type can be set to value.
func check_set_special_type_attr(ts *ThreadState, t *TypeObject, value Value, name string) bool {
	if value.IsNULL() {
		PyErr_Format(ts, PyExc_TypeError, "cannot delete '%s' attribute of type '%s'", name, t.TpName)
		return false
	}
	if t.TpFlags&Py_TPFLAGS_IMMUTABLETYPE != 0 {
		PyErr_Format(ts, PyExc_TypeError, "cannot set '%s' attribute of immutable type '%s'", name, t.TpName)
		return false
	}
	if PySys_Audit(ts, "object.__setattr__", typeValue(t), name, value) < 0 {
		return false
	}
	return true
}

// _PyType_Name returns the name of t after its last dot.
func _PyType_Name(t *TypeObject) string {
	if i := strings.LastIndexByte(t.TpName, '.'); i >= 0 {
		return t.TpName[i+1:]
	}
	return t.TpName
}

// type_name is type.__name__.
func type_name(ts *ThreadState, tp Value, closure any) Value {
	t := asType(tp)
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
		return t.HtName.value()
	}
	return PyUnicode_FromString(_PyType_Name(t))
}

// type_qualname is type.__qualname__.
func type_qualname(ts *ThreadState, tp Value, closure any) Value {
	t := asType(tp)
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
		return t.HtQualname.value()
	}
	return PyUnicode_FromString(_PyType_Name(t))
}

// type_set_name sets type.__name__.
func type_set_name(ts *ThreadState, tp, value Value, closure any) int {
	t := asType(tp)
	if !check_set_special_type_attr(ts, t, value, "__name__") {
		return -1
	}
	if !PyUnicode_Check(value) {
		PyErr_Format(ts, PyExc_TypeError, "can only assign string to %s.__name__, not '%s'",
			t.TpName, Py_TYPE(value).TpName)
		return -1
	}
	tpName, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(value))
	if !ok {
		return -1
	}
	if strings.IndexByte(tpName, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "type name must not contain null characters")
		return -1
	}
	t.TpName = tpName
	t.HtName = asStr(value)
	return 0
}

// type_set_qualname sets type.__qualname__.
func type_set_qualname(ts *ThreadState, tp, value Value, closure any) int {
	t := asType(tp)
	if !check_set_special_type_attr(ts, t, value, "__qualname__") {
		return -1
	}
	if !PyUnicode_Check(value) {
		PyErr_Format(ts, PyExc_TypeError, "can only assign string to %s.__qualname__, not '%s'",
			t.TpName, Py_TYPE(value).TpName)
		return -1
	}
	t.HtQualname = asStr(value)
	return 0
}

// type_module returns type.__module__.
func type_module(ts *ThreadState, t *TypeObject) Value {
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
		var mod Value
		if PyDict_GetItemRef(ts, t.TpDict.value(), _Py_ID.__module__.value(), &mod) == 0 {
			PyErr_Format(ts, PyExc_AttributeError, "__module__")
		}
		return mod
	}
	if i := strings.LastIndexByte(t.TpName, '.'); i >= 0 {
		return internedValue(ts, t.TpName[:i])
	}
	return _Py_ID.builtins.value()
}

func type_get_module(ts *ThreadState, tp Value, closure any) Value {
	return type_module(ts, asType(tp))
}

func type_set_module(ts *ThreadState, tp, value Value, closure any) int {
	t := asType(tp)
	if !check_set_special_type_attr(ts, t, value, "__module__") {
		return -1
	}
	PyType_Modified(ts, t)
	dict := t.TpDict.value()
	if PyDict_Pop(ts, dict, _Py_ID.__firstlineno__.value(), nil) < 0 {
		return -1
	}
	return PyDict_SetItem(ts, dict, _Py_ID.__module__.value(), value)
}

// _PyType_GetFullyQualifiedName returns the module and qualified name of
// t, joined by sep.
func _PyType_GetFullyQualifiedName(ts *ThreadState, t *TypeObject, sep rune) Value {
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		return PyUnicode_FromString(t.TpName)
	}
	qualname := type_qualname(ts, typeValue(t), nil)
	if qualname.IsNULL() {
		return NULL
	}
	module := type_module(ts, t)
	if module.IsNULL() {
		return NULL
	}
	if PyUnicode_Check(module) && !_PyUnicode_EqualToASCIIString(asStr(module), "builtins") &&
		!_PyUnicode_EqualToASCIIString(asStr(module), "__main__") {
		return PyUnicode_FromFormat(ts, "%U%c%U", module, sep, qualname)
	}
	return qualname
}

// PyType_GetQualName returns t.__qualname__.
func PyType_GetQualName(ts *ThreadState, t *TypeObject) Value {
	return type_qualname(ts, typeValue(t), nil)
}

// PyType_GetName returns the __name__ of t.
func PyType_GetName(ts *ThreadState, t *TypeObject) Value {
	return type_name(ts, typeValue(t), nil)
}

// type_abstractmethods is type.__abstractmethods__.
func type_abstractmethods(ts *ThreadState, tp Value, closure any) Value {
	t := asType(tp)
	var res Value
	// type itself has an __abstractmethods__ descriptor (this). Don't
	// return that.
	if t == &PyType_Type {
		PyErr_SetObject(ts, PyExc_AttributeError, _Py_ID.__abstractmethods__.value())
	} else if PyDict_GetItemRef(ts, lookup_tp_dict(ts, t).value(), _Py_ID.__abstractmethods__.value(), &res) == 0 {
		PyErr_SetObject(ts, PyExc_AttributeError, _Py_ID.__abstractmethods__.value())
	}
	return res
}

func type_set_abstractmethods(ts *ThreadState, tp, value Value, closure any) int {
	t := asType(tp)
	// __abstractmethods__ should only be set once on a type, in
	// abc.ABCMeta.__new__, so this function doesn't do anything special
	// to update subclasses.
	var abstract, res int
	dict := t.TpDict.value()
	if !value.IsNULL() {
		abstract = PyObject_IsTrue(ts, value)
		if abstract < 0 {
			return -1
		}
		res = PyDict_SetItem(ts, dict, _Py_ID.__abstractmethods__.value(), value)
	} else {
		abstract = 0
		res = PyDict_Pop(ts, dict, _Py_ID.__abstractmethods__.value(), nil)
		if res == 0 {
			PyErr_SetObject(ts, PyExc_AttributeError, _Py_ID.__abstractmethods__.value())
			return -1
		}
	}
	if res < 0 {
		return -1
	}
	type_modified_unlocked(ts, t)
	if abstract != 0 {
		t.TpFlags |= Py_TPFLAGS_IS_ABSTRACT
	} else {
		t.TpFlags &^= Py_TPFLAGS_IS_ABSTRACT
	}
	return 0
}

func type_get_bases(ts *ThreadState, tp Value, closure any) Value {
	bases := asType(tp).TpBases
	if bases == nil {
		return Py_None
	}
	return bases.value()
}

func type_get_mro(ts *ThreadState, tp Value, closure any) Value {
	mro := asType(tp).TpMro
	if mro == nil {
		return Py_None
	}
	return mro.value()
}

// mroUndo is an entry of the list that mro_hierarchy_for_complete_type
// keeps for type_set_bases to roll back: a type, the MRO the call set and
// the MRO it replaced (CPython's (type, new_mro, old_mro) tuples).
type mroUndo struct {
	cls            *TypeObject
	newMro, oldMro *TupleObject
}

// mro_hierarchy_for_complete_type recomputes the MRO of type and of its
// subclasses, and records each one it set in temp: 1 if it set type's MRO,
// 0 if a reentrant call (a custom mro()) set it, -1 on error.
func mro_hierarchy_for_complete_type(ts *ThreadState, t *TypeObject, temp *[]mroUndo) int {
	// orochi: a subclass is visited once for each way to it, and a few tens
	// of classes can have more ways than a computer walks.
	if _Py_CheckVisit(ts) || native_stack_check(ts, " in a chain of classes") < 0 {
		return -1
	}
	var oldMro *TupleObject
	res := mro_internal(ts, t, &oldMro)
	if res <= 0 {
		// error / reentrance
		return res
	}
	newMro := lookup_tp_mro(t)
	*temp = append(*temp, mroUndo{t, newMro, oldMro})

	// Iterate over a copy of the subclasses (subclassesOf makes one):
	// otherwise the subclasses might be altered in the middle of the loop,
	// for example, through a custom mro(), by invoking type_set_bases on
	// some subclass of the type which in turn calls
	// remove_subclass/add_subclass on this type.
	for _, subclass := range subclassesOf(ts, t) {
		res = mro_hierarchy_for_complete_type(ts, subclass, temp)
		if res < 0 {
			break
		}
	}
	return res
}

// type_check_new_bases checks the new __bases__ value of type: the
// checks that do not depend on mutable type state (CPython's
// type_check_new_bases).
func type_check_new_bases(ts *ThreadState, t *TypeObject, newBasesV Value) int {
	if !check_set_special_type_attr(ts, t, newBasesV, "__bases__") {
		return -1
	}
	if !PyTuple_Check(newBasesV) {
		PyErr_Format(ts, PyExc_TypeError, "can only assign tuple to %s.__bases__, not %s",
			t.TpName, Py_TYPE(newBasesV).TpName)
		return -1
	}
	newBases := asTuple(newBasesV)
	if len(newBases.ObItem) == 0 {
		PyErr_Format(ts, PyExc_TypeError, "can only assign non-empty tuple to %s.__bases__, not ()", t.TpName)
		return -1
	}
	for _, ob := range newBases.ObItem {
		if !PyType_Check(ob) {
			PyErr_Format(ts, PyExc_TypeError, "%s.__bases__ must be tuple of classes, not '%s'",
				t.TpName, Py_TYPE(ob).TpName)
			return -1
		}
		base := asType(ob)
		if !_PyType_IsReady(base) {
			if PyType_Ready(ts, base) < 0 {
				return -1
			}
		}
		if !_PyType_HasFeature(base, Py_TPFLAGS_BASETYPE) {
			PyErr_Format(ts, PyExc_TypeError, "type '%.100s' is not an acceptable base type", base.TpName)
			return -1
		}
	}
	return 0
}

// The results of type_validate_new_bases (CPython's new_bases_check_t).
const (
	NEW_BASES_OK = iota
	NEW_BASES_CYCLE
	NEW_BASES_LAYOUT_CONFLICT
	NEW_BASES_LAYOUT_DIFFERS
)

// update_best_base updates the best base candidate base (with solid base
// winner) for the next base baseI: false when the instance layouts
// conflict. It does not raise (CPython's update_best_base).
func update_best_base(baseI *TypeObject, base, winner **TypeObject) bool {
	candidate := solid_base(baseI)
	if *winner == nil {
		*winner = candidate
		*base = baseI
	} else if PyType_IsSubtype(*winner, candidate) {
	} else if PyType_IsSubtype(candidate, *winner) {
		*winner = candidate
		*base = baseI
	} else {
		return false
	}
	return true
}

// type_validate_new_bases checks the new __bases__ value of type: the
// checks that depend on the current state of the type hierarchy
// (inheritance cycles, layout compatibility). It does not raise; on
// success bestBase is the new tp_base (CPython's
// type_validate_new_bases).
func type_validate_new_bases(ts *ThreadState, t *TypeObject, newBases *TupleObject, bestBase **TypeObject) int {
	for _, ob := range newBases.ObItem {
		base := asType(ob)
		if is_subtype_with_mro(lookup_tp_mro(base), base, t) {
			return NEW_BASES_CYCLE
		}
	}
	// In case of reentering here again through a custom mro() the above check
	// is not enough since it relies on base's MRO which would gonna be updated
	// inside mro_internal only upon returning from the mro().
	//
	// However, base.TpBases has already been assigned (see below), which in
	// turn may cause an inheritance cycle. And this is definitely not what you
	// want to ever happen.
	//
	// orochi: C follows the TpBase chain only, and a cycle can go through the
	// other bases too.
	if bases_reach(ts, newBases, t) {
		return NEW_BASES_CYCLE
	}

	// Compute the new base class. The bases are known to be ready and
	// acceptable as base types (see type_check_new_bases).
	var winner *TypeObject
	*bestBase = nil
	for _, ob := range newBases.ObItem {
		if !update_best_base(asType(ob), bestBase, &winner) {
			return NEW_BASES_LAYOUT_CONFLICT
		}
	}

	if !compatible_layout(t, *bestBase, false) {
		return NEW_BASES_LAYOUT_DIFFERS
	}
	return NEW_BASES_OK
}

// basesChange is an assignment to the __bases__ of t that is under way.
type basesChange struct {
	t   *TypeObject
	old *TupleObject // the bases that t had, and gets back when it fails
}

// bases_changing reports whether an assignment to the __bases__ of t is under way.
func bases_changing(ts *ThreadState, t *TypeObject) bool {
	return slices.ContainsFunc(ts.interp.basesChanges, func(c *basesChange) bool { return c.t == t })
}

// bases_reach reports whether t is one of bases, or one of their bases, and so on.
//
// A class whose __bases__ are being assigned has the old ones too: it gets them back
// when the assignment fails, and is among their subclasses until it ends. So neither
// the bases of classes nor their subclasses ever lead back to where they began, which
// the functions that follow them rely on.
func bases_reach(ts *ThreadState, bases *TupleObject, t *TypeObject) bool {
	seen := map[*TypeObject]bool{}
	for todo := []*TupleObject{bases}; len(todo) != 0; {
		bases := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, b := range bases.ObItem {
			c := asType(b)
			if c == t {
				return true
			}
			if seen[c] {
				continue
			}
			seen[c] = true
			if c.TpBases != nil {
				todo = append(todo, c.TpBases)
			}
			for _, change := range ts.interp.basesChanges {
				if change.t == c {
					todo = append(todo, change.old)
				}
			}
		}
	}
	return false
}

// raise_new_bases_error raises the error for a failed
// type_validate_new_bases check; oldBase is the tp_base of the type when
// the check was done (CPython's raise_new_bases_error).
func raise_new_bases_error(ts *ThreadState, check int, bestBase, oldBase *TypeObject) {
	switch check {
	case NEW_BASES_CYCLE:
		PyErr_SetString(ts, PyExc_TypeError, "a __bases__ item causes an inheritance cycle")
	case NEW_BASES_LAYOUT_CONFLICT:
		PyErr_SetString(ts, PyExc_TypeError, "multiple bases have instance lay-out conflict")
	case NEW_BASES_LAYOUT_DIFFERS:
		raise_layout_differs(ts, "__bases__", bestBase, oldBase)
	}
}

// type_set_bases is the setter of type.__bases__ (CPython's
// type_set_bases and type_set_bases_unlocked).
func type_set_bases(ts *ThreadState, tp, newBasesV Value, closure any) int {
	t := asType(tp)
	if type_check_new_bases(ts, t, newBasesV) < 0 {
		return -1
	}
	newBases := asTuple(newBasesV)

	var bestBase *TypeObject
	oldBases := lookup_tp_bases(t)
	oldBase := t.TpBase
	oldMro := lookup_tp_mro(t)
	check := type_validate_new_bases(ts, t, newBases, &bestBase)
	if check != NEW_BASES_OK {
		raise_new_bases_error(ts, check, bestBase, oldBase)
		return -1
	}
	t.TpBases = newBases
	t.TpBase = bestBase

	// orochi: the mro() of a subclass's metaclass can look attributes up in t
	// while t has its new MRO and its new bases do not list it as a subclass
	// yet, so that a change of theirs would not end a version that t took now;
	// nor would the undo below. So t, and with it its subclasses, takes none
	// before the bases are settled. C gives it one, and finds attributes of the
	// new bases in t after an assignment that failed.
	//
	// When a panic of the host's code goes through here, the change stays in the list:
	// t is left in the middle of it, and takes no version any more.
	var temp []mroUndo
	change := &basesChange{t, oldBases}
	ts.interp.basesChanges = append(ts.interp.basesChanges, change)
	r := mro_hierarchy_for_complete_type(ts, t, &temp)
	ts.interp.basesChanges = slices.DeleteFunc(ts.interp.basesChanges, func(c *basesChange) bool { return c == change })
	if r < 0 {
		// undo: roll back the MROs this call set, newest first.
		for i := len(temp) - 1; i >= 0; i-- {
			u := temp[i]
			// Do not rollback if cls has a newer version of MRO.
			if lookup_tp_mro(u.cls) == u.newMro {
				u.cls.TpMro = u.oldMro
			}
		}
		// bail: restore the bases, unless a reentrant call replaced them.
		// orochi: the call may have been given the same tuple, which its MRO
		// tells. C then restores the old bases and leaves the new MRO.
		if lookup_tp_bases(t) == newBases && lookup_tp_mro(t) == oldMro {
			t.TpBases = oldBases
			t.TpBase = oldBase
		}
		type_bases_settled(ts, t, oldBases, newBases)
		return -1
	}

	// Take no action in case if type->tp_bases has been replaced through
	// reentrance.
	res := 0
	if lookup_tp_bases(t) == newBases {
		// any base that was in __bases__ but now isn't, we need to remove
		// |type| from its tp_subclasses. conversely, any class now in
		// __bases__ that wasn't needs to have |type| added to its
		// subclasses.

		// for now, sod that: just remove from all old_bases, add to all
		// new_bases
		remove_all_subclasses(ts, t, oldBases)
		res = add_all_subclasses(ts, t, newBases)
		// An mro() of the metaclass, or a key of the namespace, can assign while t is
		// being made.
		t.listedEarly = t.TpFlags&Py_TPFLAGS_READY == 0
		// This also clears the VALID_VERSION flag of 'type' and all its
		// subclasses.
		update_all_slots(ts, t)
	} else {
		type_bases_settled(ts, t, oldBases, newBases)
	}
	return res
}

// type_bases_settled ends an assignment of __bases__ after which t does not have the
// bases newBases, or has them from another one: the bases that t has now get it as a
// subclass, those of oldBases and newBases that it does not have lose it, and its slots
// are made anew.
//
// orochi: another assignment, made by an mro() or by another thread, can have given t
// its bases, or given them back when it failed, while this one was under way. C leaves
// the subclasses and the slots as they are. t would not see what changes in its bases,
// and could become a base of one that still has it as a subclass.
func type_bases_settled(ts *ThreadState, t *TypeObject, oldBases, newBases *TupleObject) {
	bases := lookup_tp_bases(t)
	for _, b := range slices.Concat(oldBases.ObItem, newBases.ObItem) {
		if !slices.ContainsFunc(bases.ObItem, func(o Value) bool { return Is(o, b) }) {
			remove_subclass(ts, asType(b), t)
		}
	}
	if t.TpFlags&Py_TPFLAGS_READY == 0 {
		return // PyType_Ready does the rest
	}
	add_all_subclasses(ts, t, bases)
	exc := PyErr_GetRaisedException(ts)
	update_all_slots(ts, t)
	PyErr_SetRaisedException(ts, exc)
}

// add_all_subclasses records type as a subclass of each of bases.
//
// orochi: C's tp_subclasses is a dict, in which a type is only once. A list
// can have it already: a metaclass with an mro() of its own allows a base twice
// in bases, and mro() or another thread can assign __bases__ in the middle of
// type_set_bases.
func add_all_subclasses(ts *ThreadState, t *TypeObject, bases *TupleObject) int {
	res := 0
	for _, obj := range bases.ObItem {
		// bases tuple must only contain types
		base := asType(obj)
		if slices.Contains(subclassesOf(ts, base), t) {
			continue
		}
		if add_subclass(ts, base, t) < 0 {
			res = -1
		}
	}
	return res
}

// remove_all_subclasses removes type from the subclasses of each of bases.
func remove_all_subclasses(ts *ThreadState, t *TypeObject, bases *TupleObject) {
	for _, base := range bases.ObItem {
		if PyType_Check(base) {
			remove_subclass(ts, asType(base), t)
		}
	}
}

// type_dict is type.__dict__: a mappingproxy of the type's dict.
func type_dict(ts *ThreadState, tp Value, closure any) Value {
	t := asType(tp)
	if t.TpDict == nil {
		return Py_None
	}
	return PyDictProxy_New(ts, lookup_tp_dict(ts, t).value())
}

// type_get_doc is type.__doc__.
func type_get_doc(ts *ThreadState, tp Value, closure any) Value {
	t := asType(tp)
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 && t.TpDoc != "" {
		return _PyType_GetDocFromInternalDoc(t.TpName, t.TpDoc)
	}
	var result Value
	if PyDict_GetItemRef(ts, lookup_tp_dict(ts, t).value(), _Py_ID.__doc__.value(), &result) == 0 {
		result = Py_None
	} else if !result.IsNULL() {
		if descrGet := Py_TYPE(result).TpDescrGet; descrGet != nil {
			result = descrGet(ts, result, NULL, tp)
		}
	}
	return result
}

func type_get_text_signature(ts *ThreadState, tp Value, closure any) Value {
	t := asType(tp)
	return _PyType_GetTextSignatureFromInternalDoc(t.TpName, t.TpDoc, 0)
}

func type_set_doc(ts *ThreadState, tp, value Value, closure any) int {
	t := asType(tp)
	if !check_set_special_type_attr(ts, t, value, "__doc__") {
		return -1
	}
	PyType_Modified(ts, t)
	return PyDict_SetItem(ts, t.TpDict.value(), _Py_ID.__doc__.value(), value)
}

// type_get_annotate is type.__annotate__.
func type_get_annotate(ts *ThreadState, tp Value, closure any) Value {
	type_ := asType(tp)
	if !_PyType_IsHeapType(type_) {
		PyErr_Format(ts, PyExc_AttributeError, "type object '%s' has no attribute '__annotate__'", type_.TpName)
		return NULL
	}

	var annotate Value
	dict := lookup_tp_dict(ts, type_).value()
	// First try __annotate__, in case that's been set explicitly
	if PyDict_GetItemRef(ts, dict, _Py_ID.__annotate__.value(), &annotate) < 0 {
		return NULL
	}
	if annotate.IsNULL() {
		if PyDict_GetItemRef(ts, dict, _Py_ID.__annotate_func__.value(), &annotate) < 0 {
			return NULL
		}
	}
	if !annotate.IsNULL() {
		if get := Py_TYPE(annotate).TpDescrGet; get != nil {
			annotate = get(ts, annotate, NULL, tp)
		}
	} else {
		annotate = Py_None
		if PyDict_SetItem(ts, dict, _Py_ID.__annotate_func__.value(), annotate) < 0 {
			return NULL
		}
	}
	return annotate
}

// type_set_annotate sets type.__annotate__.
func type_set_annotate(ts *ThreadState, tp, value Value, closure any) int {
	type_ := asType(tp)
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "cannot delete __annotate__ attribute")
		return -1
	}
	if _PyType_HasFeature(type_, Py_TPFLAGS_IMMUTABLETYPE) {
		PyErr_Format(ts, PyExc_TypeError,
			"cannot set '__annotate__' attribute of immutable type '%s'",
			type_.TpName)
		return -1
	}

	if !Is(value, Py_None) && !PyCallable_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__annotate__ must be callable or None")
		return -1
	}

	dict := lookup_tp_dict(ts, type_).value()
	if PyDict_SetItem(ts, dict, _Py_ID.__annotate_func__.value(), value) < 0 {
		return -1
	}
	if !Is(value, Py_None) {
		if PyDict_Pop(ts, dict, _Py_ID.__annotations_cache__.value(), nil) == -1 {
			PyType_Modified(ts, type_)
			return -1
		}
	}
	PyType_Modified(ts, type_)
	return 0
}

// type_get_annotations is type.__annotations__.
func type_get_annotations(ts *ThreadState, tp Value, closure any) Value {
	type_ := asType(tp)
	if !_PyType_IsHeapType(type_) {
		PyErr_Format(ts, PyExc_AttributeError, "type object '%s' has no attribute '__annotations__'", type_.TpName)
		return NULL
	}

	var annotations Value
	dict := lookup_tp_dict(ts, type_).value()
	// First try __annotations__ (e.g. for "from __future__ import annotations")
	if PyDict_GetItemRef(ts, dict, _Py_ID.__annotations__.value(), &annotations) < 0 {
		return NULL
	}
	if annotations.IsNULL() {
		if PyDict_GetItemRef(ts, dict, _Py_ID.__annotations_cache__.value(), &annotations) < 0 {
			return NULL
		}
	}

	if !annotations.IsNULL() {
		if get := Py_TYPE(annotations).TpDescrGet; get != nil {
			annotations = get(ts, annotations, NULL, tp)
		}
	} else {
		annotate := PyObject_GetAttrString(ts, tp, "__annotate__")
		if annotate.IsNULL() {
			return NULL
		}
		if PyCallable_Check(annotate) {
			one := _PyLong_GetOne()
			annotations = PyObject_CallOneArg(ts, annotate, one)
			if annotations.IsNULL() {
				return NULL
			}
			if !PyDict_Check(annotations) {
				PyErr_Format(ts, PyExc_TypeError, "__annotate__() must return a dict, not %T",
					annotations)
				return NULL
			}
		} else {
			annotations = PyDict_New()
		}
		if !annotations.IsNULL() {
			if PyDict_SetItem(ts, dict, _Py_ID.__annotations_cache__.value(), annotations) != 0 {
				annotations = NULL
			} else if type_.staticIndex == 0 {
				// orochi: the version tag of a static type that
				// stands for a heap type is the interpreters', and
				// no lookup goes to the key set here.
				PyType_Modified(ts, type_)
			}
		}
	}
	return annotations
}

// type_set_annotations sets or deletes type.__annotations__.
func type_set_annotations(ts *ThreadState, tp, value Value, closure any) int {
	type_ := asType(tp)
	if _PyType_HasFeature(type_, Py_TPFLAGS_IMMUTABLETYPE) {
		PyErr_Format(ts, PyExc_TypeError,
			"cannot set '__annotations__' attribute of immutable type '%s'",
			type_.TpName)
		return -1
	}

	dict := lookup_tp_dict(ts, type_).value()
	result := PyDict_ContainsString(ts, dict, "__annotations__")
	if result < 0 {
		return -1
	}
	if result != 0 {
		// If __annotations__ is currently in the dict, we update it,
		if !value.IsNULL() {
			result = PyDict_SetItem(ts, dict, _Py_ID.__annotations__.value(), value)
		} else {
			result = PyDict_Pop(ts, dict, _Py_ID.__annotations__.value(), nil)
			if result == 0 {
				// Somebody else just deleted it?
				PyErr_SetString(ts, PyExc_AttributeError, "__annotations__")
				return -1
			}
		}
		if result < 0 {
			return -1
		}
		// Also clear __annotations_cache__ just in case.
		result = PyDict_Pop(ts, dict, _Py_ID.__annotations_cache__.value(), nil)
	} else {
		// Else we update only __annotations_cache__.
		if !value.IsNULL() {
			/* set */
			result = PyDict_SetItem(ts, dict, _Py_ID.__annotations_cache__.value(), value)
		} else {
			/* delete */
			result = PyDict_Pop(ts, dict, _Py_ID.__annotations_cache__.value(), nil)
			if result == 0 {
				PyErr_SetString(ts, PyExc_AttributeError, "__annotations__")
				return -1
			}
		}
	}
	if result < 0 {
		return -1
	} else { // result can be 0 or 1
		if PyDict_Pop(ts, dict, _Py_ID.__annotate_func__.value(), nil) < 0 {
			PyType_Modified(ts, type_)
			return -1
		}
		if PyDict_Pop(ts, dict, _Py_ID.__annotate__.value(), nil) < 0 {
			PyType_Modified(ts, type_)
			return -1
		}
	}
	PyType_Modified(ts, type_)
	return 0
}

// type_get_type_params is type.__type_params__.
func type_get_type_params(ts *ThreadState, tp Value, closure any) Value {
	t := asType(tp)
	if t == &PyType_Type {
		return emptyTuple.value()
	}
	var params Value
	if PyDict_GetItemRef(ts, lookup_tp_dict(ts, t).value(), _Py_ID.__type_params__.value(), &params) != 0 {
		return params
	}
	return emptyTuple.value()
}

func type_set_type_params(ts *ThreadState, tp, value Value, closure any) int {
	t := asType(tp)
	if !check_set_special_type_attr(ts, t, value, "__type_params__") {
		return -1
	}
	dict := lookup_tp_dict(ts, t).value()
	result := PyDict_SetItem(ts, dict, _Py_ID.__type_params__.value(), value)
	if result == 0 {
		PyType_Modified(ts, t)
	}
	return result
}

// type___instancecheck__ is type.__instancecheck__.
func type___instancecheck__(ts *ThreadState, self, instance Value) Value {
	r := _PyObject_RealIsInstance(ts, instance, self)
	if r < 0 {
		return NULL
	}
	return PyBool_FromLong(r != 0)
}

// type___subclasscheck__ is type.__subclasscheck__.
func type___subclasscheck__(ts *ThreadState, self, subclass Value) Value {
	r := _PyObject_RealIsSubclass(ts, subclass, self)
	if r < 0 {
		return NULL
	}
	return PyBool_FromLong(r != 0)
}

// type_repr is repr(type).
func type_repr(ts *ThreadState, self Value) Value {
	t := asType(self)
	if tp_name_is_null(t) {
		// type_repr() called before the type is fully initialized by
		// PyType_Ready().
		return PyUnicode_FromFormat(ts, "<class at %p>", self)
	}
	mod := type_module(ts, t)
	if mod.IsNULL() {
		PyErr_Clear(ts)
	} else if !PyUnicode_Check(mod) {
		mod = NULL
	}
	name := type_qualname(ts, self, nil)
	if name.IsNULL() {
		return NULL
	}
	if !mod.IsNULL() && !_PyUnicode_EqualToASCIIString(asStr(mod), "builtins") {
		return PyUnicode_FromFormat(ts, "<class '%U.%U'>", mod, name)
	}
	return PyUnicode_FromFormat(ts, "<class '%s'>", t.TpName)
}

// type_call is type.__call__: type(x), or creating an instance of type
// (tp_new, then tp_init when the result is an instance).
func type_call(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	t := asType(self)
	// Special case: type(x) should return Py_TYPE(x)
	// We only want type itself to accept the one-argument form (#27157)
	if t == &PyType_Type {
		nargs := len(args.ObItem)
		if nargs == 1 && (kwds == nil || kwds.maUsed == 0) {
			return typeValue(Py_TYPE(args.ObItem[0]))
		}
		// SF bug 475327 -- if that didn't trigger, we need 3 arguments.
		// But PyArg_ParseTuple in type_new may give a msg saying type()
		// needs exactly 3.
		if nargs != 3 {
			PyErr_SetString(ts, PyExc_TypeError, "type() takes 1 or 3 arguments")
			return NULL
		}
	}
	if t.TpNew == nil {
		return PyErr_Format(ts, PyExc_TypeError, "cannot create '%s' instances", t.TpName)
	}
	obj := t.TpNew(ts, t, args, kwds)
	obj = _Py_CheckFunctionResult(ts, self, obj, "")
	if obj.IsNULL() {
		return NULL
	}
	// If the returned object is not an instance of type, it won't be
	// initialized.
	if !PyObject_TypeCheck(obj, t) {
		return obj
	}
	t = Py_TYPE(obj)
	if t.TpInit != nil {
		if t.TpInit(ts, obj, args, kwds) < 0 {
			return NULL
		}
	}
	return obj
}

// type_tp_call is the tp_call of type and of metaclasses that do not
// define __call__: a type's own vectorcall when it has one (CPython reaches
// it through tp_vectorcall_offset), else type_call. The ordinary Python
// class case (object.__new__ and the __init__ slot wrapper) is vectorcall's
// counterpart of CPython's CALL_ALLOC_AND_ENTER_INIT: it allocates no
// argument tuple or keyword dict before entering __init__.
func type_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	t := asType(callable)
	if vc := t.TpVectorcall; vc != nil {
		return vc(ts, callable, args, kwnames)
	}
	if type_allocs_and_enters_init(t) {
		// object_new checks the excess arguments only when object_init is
		// the init slot too. Here it never is (slot_tp_init is), so it only
		// allocates. Abstract classes take the ordinary path, whose error
		// message enumerates the missing methods. orochi: object_new
		// allocates with PyType_GenericAlloc, every type's tp_alloc (there
		// is no other), so the tp_alloc check of CPython's specialization
		// of this call always holds.
		obj := PyType_GenericAlloc(ts, t, 0)
		if obj.IsNULL() {
			return NULL
		}

		var meth Value
		unbound := lookup_method(ts, obj, _Py_ID.__init__, &meth)
		if unbound < 0 {
			return NULL
		}
		callargs := args
		if unbound != 0 {
			var small [8]Value
			if len(args)+1 <= len(small) {
				small[0] = obj
				copy(small[1:], args)
				callargs = small[:len(args)+1]
			} else {
				callargs = make([]Value, len(args)+1)
				callargs[0] = obj
				copy(callargs[1:], args)
			}
		}
		var res Value
		if Py_IS_TYPE(meth, &PyFunction_Type) {
			res = PyObject_Vectorcall(ts, meth, callargs, kwnames)
		} else {
			// CPython counts every call of a type (_PyObject_MakeTpCall).
			// The frame of a Python function counts itself; an __init__
			// that is a class (A.__init__ = A) would recurse without end.
			if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
				return NULL
			}
			res = PyObject_Vectorcall(ts, meth, callargs, kwnames)
			_Py_LeaveRecursiveCallTstate(ts)
		}
		if res.IsNULL() {
			return NULL
		}
		if !Is(res, Py_None) {
			PyErr_Format(ts, PyExc_TypeError, "__init__() should return None, not '%.200s'", Py_TYPE(res).TpName)
			return NULL
		}
		return obj
	}
	if len(args) == 1 && kwnames == nil && t.TpInit != nil && isFunc(t.TpInit, object_init) {
		// orochi: class T(str) and the like, without a tuple for the argument
		// and for an object_init that does nothing after another tp_new.
		switch {
		case slotIs(&t.TpNew, unicode_new):
			return unicode_new_impl(ts, t, args[0], "", false, "", false)
		case slotIs(&t.TpNew, tuple_new):
			return tuple_new_impl(ts, t, args[0])
		case slotIs(&t.TpNew, long_new):
			return long_new_impl(ts, t, args[0], NULL)
		case slotIs(&t.TpNew, float_new):
			return float_new_impl(ts, t, args[0])
		}
	}
	return callTupleDict(ts, type_call, callable, args, kwnames)
}

// type_allocs_and_enters_init reports whether a call of t is object_new and
// the __init__ of a Python class.
func type_allocs_and_enters_init(t *TypeObject) bool {
	return isFunc(t.TpNew, object_new) && isFunc(t.TpInit, slot_tp_init) &&
		t.TpFlags&Py_TPFLAGS_IS_ABSTRACT == 0
}

// type_has_vectorcall reports whether type_tp_call calls t without a tuple
// of its arguments.
func type_has_vectorcall(t *TypeObject) bool {
	return t.TpVectorcall != nil || type_allocs_and_enters_init(t)
}

// type_vectorcall is the tp_vectorcall of type: type(x) without a tuple.
func type_vectorcall(ts *ThreadState, metatype Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args) // PyVectorcall_NARGS(nargsf)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if nargs == 1 && asType(metatype) == &PyType_Type {
		if !_PyArg_NoKwnames(ts, "type", kwnames) {
			return NULL
		}
		return typeValue(Py_TYPE(args[0]))
	}
	// In other (much less common) cases, fall back to more flexible
	// calling conventions.
	return callTupleDict(ts, type_call, metatype, args, kwnames)
}

// PyType_GenericAlloc returns a new zeroed instance of t.
func PyType_GenericAlloc(ts *ThreadState, t *TypeObject, nitems int) Value {
	l := t.layout
	o := l.newObject()
	o.ObType = t
	obj := Value{O: o}
	if l.extOffset != 0 {
		ext := instExtOf(obj, l)
		if l.nslots > 0 {
			ext.slots = make([]Value, l.nslots)
		}
		if layoutHasManagedExtDict(l) {
			ext.shape = rootShapeOfType(t)
		}
	}
	if t.TpFinalize != nil {
		finalizerAllocated(ts, t, obj)
	}
	return obj
}

// PyType_GenericNew is a tp_new that allocates an instance.
func PyType_GenericNew(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	return PyType_GenericAlloc(ts, t, 0)
}

// type_is_subtype_base_chain reports whether b is a or one of its bases
// through tp_base.
func type_is_subtype_base_chain(a, b *TypeObject) bool {
	for {
		if a == b {
			return true
		}
		a = a.TpBase
		if a == nil {
			break
		}
	}
	return b == &PyBaseObject_Type
}

// is_subtype_with_mro reports whether b is in aMro (or in a's base chain
// when a has no MRO yet).
func is_subtype_with_mro(aMro *TupleObject, a, b *TypeObject) bool {
	if aMro != nil {
		// Deal with multiple inheritance without recursion by walking the
		// MRO tuple
		bo := &b.Object
		for _, t := range aMro.ObItem {
			if t.O == bo {
				return true
			}
		}
		return false
	}
	// a is not completely initialized yet; follow tp_base
	return type_is_subtype_base_chain(a, b)
}

// PyType_IsSubtype reports whether a is a subtype of b.
func PyType_IsSubtype(a, b *TypeObject) bool {
	return is_subtype_with_mro(a.TpMro, a, b)
}

// PyObject_TypeCheck reports whether ob is an instance of t.
func PyObject_TypeCheck(ob Value, t *TypeObject) bool {
	return Py_IS_TYPE(ob, t) || PyType_IsSubtype(Py_TYPE(ob), t)
}

// _PyObject_LookupSpecial looks up the special method attr on the type of
// self and binds it: NULL without an exception when it is missing.
func _PyObject_LookupSpecial(ts *ThreadState, self Value, attr *StrObject) Value {
	res := _PyType_Lookup(ts, Py_TYPE(self), attr)
	if !res.IsNULL() {
		if f := Py_TYPE(res).TpDescrGet; f != nil {
			res = f(ts, res, self, typeValue(Py_TYPE(self)))
		}
	}
	return res
}

// lookup_method_ex looks up the method attr on the type of self: 1 with
// the unbound function in *out (call it with self first), 0 with the bound
// method, or -1 with *out NULL (an exception set when raising, or a
// missing attribute).
func lookup_method_ex(ts *ThreadState, self Value, attr *StrObject, out *Value, raiseAttributeError bool) int {
	*out = _PyType_Lookup(ts, Py_TYPE(self), attr)
	if out.IsNULL() {
		if raiseAttributeError {
			PyErr_SetObject(ts, PyExc_AttributeError, attr.value())
		}
		return -1
	}
	value := *out
	if _PyType_HasFeature(Py_TYPE(value), Py_TPFLAGS_METHOD_DESCRIPTOR) {
		// Avoid temporary PyMethodObject
		return 1
	}
	if f := Py_TYPE(value).TpDescrGet; f != nil {
		value = f(ts, value, self, typeValue(Py_TYPE(self)))
		*out = value
		if value.IsNULL() {
			if !raiseAttributeError && PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
				PyErr_Clear(ts)
			}
			return -1
		}
	}
	return 0
}

func lookup_maybe_method(ts *ThreadState, self Value, attr *StrObject, out *Value) int {
	return lookup_method_ex(ts, self, attr, out, false)
}

func lookup_method(ts *ThreadState, self Value, attr *StrObject, out *Value) int {
	return lookup_method_ex(ts, self, attr, out, true)
}

// vectorcall_unbound calls func with args, whose first item is self,
// which an unbound function takes.
func vectorcall_unbound(ts *ThreadState, unbound int, fn Value, args []Value) Value {
	if unbound == 0 {
		// Skip self argument
		args = args[1:]
	}
	return vectorcallStack(ts, fn, args, nil)
}

func call_unbound_noarg(ts *ThreadState, unbound int, fn, self Value) Value {
	if unbound != 0 {
		return PyObject_CallOneArg(ts, fn, self)
	}
	return _PyObject_CallNoArgs(ts, fn)
}

// call_method_noarg calls the method attr of self: NULL with an exception
// when it is missing or raises.
func call_method_noarg(ts *ThreadState, self Value, attr *StrObject) Value {
	var fn Value
	unbound := lookup_method(ts, self, attr, &fn)
	if unbound < 0 {
		return NULL
	}
	return call_unbound_noarg(ts, unbound, fn, self)
}

// vectorcall_method calls the method name of args[0] with args.
func vectorcall_method(ts *ThreadState, name *StrObject, args []Value) Value {
	self := args[0]
	var fn Value
	unbound := lookup_method(ts, self, name, &fn)
	if unbound < 0 {
		return NULL
	}
	return vectorcall_unbound(ts, unbound, fn, args)
}

// vectorcall_maybe is vectorcall_method that returns NotImplemented when
// the method is missing.
func vectorcall_maybe(ts *ThreadState, name *StrObject, args []Value) Value {
	self := args[0]
	var fn Value
	unbound := lookup_maybe_method(ts, self, name, &fn)
	if fn.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			return Py_NotImplemented
		}
		return NULL
	}
	return vectorcall_unbound(ts, unbound, fn, args)
}

// maybe_call_special_no_args calls the method attr of self: NULL without
// an exception when it is missing. attrIsNone, when not nil, is set when
// the attribute is None (which is then not called).
func maybe_call_special_no_args(ts *ThreadState, self Value, attr *StrObject, attrIsNone *bool) Value {
	var fn Value
	unbound := lookup_maybe_method(ts, self, attr, &fn)
	if attrIsNone != nil {
		*attrIsNone = Is(fn, Py_None)
	}
	if !fn.IsNULL() && (!Is(fn, Py_None) || attrIsNone == nil) {
		return call_unbound_noarg(ts, unbound, fn, self)
	}
	return NULL
}

func maybe_call_special_one_arg(ts *ThreadState, self Value, attr *StrObject, arg Value, attrIsNone *bool) Value {
	var fn Value
	unbound := lookup_maybe_method(ts, self, attr, &fn)
	if attrIsNone != nil {
		*attrIsNone = Is(fn, Py_None)
	}
	if !fn.IsNULL() && (!Is(fn, Py_None) || attrIsNone == nil) {
		return vectorcall_unbound(ts, unbound, fn, []Value{self, arg})
	}
	return NULL
}

func _PyObject_MaybeCallSpecialNoArgs(ts *ThreadState, self Value, attr *StrObject) Value {
	return maybe_call_special_no_args(ts, self, attr, nil)
}

func _PyObject_MaybeCallSpecialOneArg(ts *ThreadState, self Value, attr *StrObject, arg Value) Value {
	return maybe_call_special_one_arg(ts, self, attr, arg, nil)
}

// tail_contains reports whether o is in tuple after whence.
func tail_contains(tuple *TupleObject, whence int, o Value) bool {
	for j := whence + 1; j < len(tuple.ObItem); j++ {
		if Is(tuple.ObItem[j], o) {
			return true
		}
	}
	return false
}

// class_name returns cls.__name__, or repr(cls).
func class_name(ts *ThreadState, cls Value) Value {
	var name Value
	if PyObject_GetOptionalAttr(ts, cls, _Py_ID.__name__.value(), &name) == 0 {
		name = PyObject_Repr(ts, cls)
	}
	return name
}

// check_duplicates raises a TypeError when a class is twice in tuple.
func check_duplicates(ts *ThreadState, tuple *TupleObject) int {
	// Let's use a quadratic time algorithm, assuming that the bases tuples
	// is short.
	n := len(tuple.ObItem)
	for i := 0; i < n; i++ {
		if _Py_CheckVisit(ts) {
			return -1
		}
		o := tuple.ObItem[i]
		for j := i + 1; j < n; j++ {
			if Is(tuple.ObItem[j], o) {
				o = class_name(ts, o)
				if !o.IsNULL() {
					if PyUnicode_Check(o) {
						PyErr_Format(ts, PyExc_TypeError, "duplicate base class %U", o)
					} else {
						PyErr_SetString(ts, PyExc_TypeError, "duplicate base class")
					}
				}
				return -1
			}
		}
	}
	return 0
}

// set_mro_error raises the TypeError of an MRO order disagreement, naming
// the candidates to be put next into the MRO.
func set_mro_error(ts *ThreadState, toMerge []*TupleObject, remain []int) {
	set := newDict()
	for i, L := range toMerge {
		if remain[i] < len(L.ObItem) {
			c := L.ObItem[remain[i]]
			if PyDict_SetItem(ts, set.value(), c, Py_None) < 0 {
				return
			}
		}
	}
	n := set.maUsed
	const bufsize = 1000
	var buf strings.Builder
	buf.WriteString("Cannot create a consistent method resolution order (MRO) for bases")
	i := 0
	var k Value
	for buf.Len() < bufsize && PyDict_Next(set.value(), &i, &k, nil) {
		name := class_name(ts, k)
		var nameStr string
		if !name.IsNULL() {
			if PyUnicode_Check(name) {
				var ok bool
				if nameStr, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(name)); !ok {
					return
				}
			} else {
				nameStr = "?"
			}
		} else {
			return
		}
		buf.WriteString(" ")
		buf.WriteString(nameStr)
		n--
		if n != 0 && buf.Len()+1 < bufsize {
			buf.WriteString(",")
		}
	}
	s := buf.String()
	if len(s) > bufsize-1 {
		s = s[:bufsize-1]
	}
	PyErr_SetString(ts, PyExc_TypeError, s)
}

// pmerge appends to acc the C3 merge of toMerge.
func pmerge(ts *ThreadState, acc *ListObject, toMerge []*TupleObject) int {
	// remain stores an index into each sublist of to_merge. remain[i] is
	// the index of the next base in to_merge[i] that is not included in
	// acc.
	remain := make([]int, len(toMerge))
again:
	emptyCnt := 0
	for i := range toMerge {
		curTuple := toMerge[i]
		if remain[i] >= len(curTuple.ObItem) {
			emptyCnt++
			continue
		}
		// orochi: the merge of n classes without a relation takes n*n*n steps.
		if _Py_CheckVisit(ts) {
			return -1
		}
		// Choose next candidate for MRO.
		//
		// The input sequences alone can determine the choice. If not,
		// choose the class which appears in the MRO of the earliest direct
		// superclass of the new class.
		candidate := curTuple.ObItem[remain[i]]
		skip := false
		for j := range toMerge {
			if tail_contains(toMerge[j], remain[j], candidate) {
				skip = true // continue outer loop
				break
			}
		}
		if skip {
			continue
		}
		acc.ObItem = append(acc.ObItem, candidate)
		for j := range toMerge {
			jLst := toMerge[j]
			if remain[j] < len(jLst.ObItem) && Is(jLst.ObItem[remain[j]], candidate) {
				remain[j]++
			}
		}
		goto again
	}
	if emptyCnt != len(toMerge) {
		set_mro_error(ts, toMerge, remain)
		return -1
	}
	return 0
}

// mro_implementation computes the C3 MRO of type.
func mro_implementation(ts *ThreadState, t *TypeObject) Value {
	if !_PyType_IsReady(t) {
		if PyType_Ready(ts, t) < 0 {
			return NULL
		}
	}
	bases := t.TpBases
	n := len(bases.ObItem)
	for _, b := range bases.ObItem {
		base := asType(b)
		if base.TpMro == nil {
			return PyErr_Format(ts, PyExc_TypeError, "Cannot extend an incomplete type '%.100s'", base.TpName)
		}
	}
	if n == 1 {
		// Fast path: if there is a single base, constructing the MRO is
		// trivial.
		base := asType(bases.ObItem[0])
		baseMro := base.TpMro
		result := make([]Value, 0, len(baseMro.ObItem)+1)
		result = append(result, typeValue(t))
		result = append(result, baseMro.ObItem...)
		return tupleFromSlice(result).value()
	}
	// This is just a basic sanity check.
	if check_duplicates(ts, bases) < 0 {
		return NULL
	}
	// Find a superclass linearization that honors the constraints of the
	// explicit tuples of bases and the constraints implied by each base
	// class.
	//
	// to_merge is an array of tuples, where each tuple is a superclass
	// linearization implied by a base class. The last element of to_merge
	// is the declared tuple of bases.
	toMerge := make([]*TupleObject, n+1)
	for i, b := range bases.ObItem {
		toMerge[i] = asType(b).TpMro
	}
	toMerge[n] = bases
	result := listFromSlice([]Value{typeValue(t)})
	if pmerge(ts, result, toMerge) < 0 {
		return NULL
	}
	return result.value()
}

// type_mro is type.mro().
func type_mro(ts *ThreadState, self Value) Value {
	seq := mro_implementation(ts, asType(self))
	if !seq.IsNULL() && !PyList_Check(seq) {
		seq = PySequence_List(ts, seq)
	}
	return seq
}

// mro_check checks the result of a custom mro().
func mro_check(ts *ThreadState, t *TypeObject, mro *TupleObject) int {
	solid := solid_base(t)
	for _, obj := range mro.ObItem {
		if !PyType_Check(obj) {
			PyErr_Format(ts, PyExc_TypeError, "%N.mro() returned a non-class ('%T')", t, obj)
			return -1
		}
		base := asType(obj)
		if !is_subtype_with_mro(solid.TpMro, solid, solid_base(base)) {
			PyErr_Format(ts, PyExc_TypeError, "%N.mro() returned base with unsuitable layout ('%N')", t, base)
			return -1
		}
	}
	return 0
}

// mro_invoke computes the MRO of type: its metaclass's mro() when the
// metaclass is not type.
func mro_invoke(ts *ThreadState, t *TypeObject) *TupleObject {
	custom := !Py_IS_TYPE(typeValue(t), &PyType_Type)
	var mroResult Value
	if custom {
		mroResult = call_method_noarg(ts, typeValue(t), _Py_ID.mro)
	} else {
		mroResult = mro_implementation(ts, t)
	}
	if mroResult.IsNULL() {
		return nil
	}
	newMro := PySequence_Tuple(ts, mroResult)
	if newMro.IsNULL() {
		return nil
	}
	nm := asTuple(newMro)
	if len(nm.ObItem) == 0 {
		PyErr_Format(ts, PyExc_TypeError, "type MRO must not be empty")
		return nil
	}
	if custom && mro_check(ts, t, nm) < 0 {
		return nil
	}
	return nm
}

// mro_internal computes and sets the MRO of type: 1 when set, 0 when a
// reentrant call set it, -1 on error.
func mro_internal(ts *ThreadState, t *TypeObject, pOldMro **TupleObject) int {
	oldMro := t.TpMro
	newMro := mro_invoke(ts, t) // might cause reentrance
	reent := t.TpMro != oldMro
	if newMro == nil {
		return -1
	}
	if reent {
		return 0
	}
	// orochi: C asks for this in type_mro_modified, when t has its new MRO. It can run
	// the __eq__ of a key of the metaclass, and that would find attributes in the new
	// MRO while t still has the version of the old one.
	custom := !Py_IS_TYPE(typeValue(t), &PyType_Type) && has_custom_mro(ts, t)
	if t.TpMro != oldMro {
		return 0
	}
	t.TpMro = newMro
	type_mro_modified(ts, t, newMro, custom)
	// corner case: the super class might have been hidden from the custom
	// MRO
	type_mro_modified(ts, t, t.TpBases, custom)
	if t.TpFlags&_Py_TPFLAGS_STATIC_BUILTIN == 0 {
		type_modified_unlocked(ts, t)
	}
	if pOldMro != nil {
		*pOldMro = oldMro
	}
	return 1
}

// find_best_base returns the base of bases on the path to the solid
// base.
func find_best_base(ts *ThreadState, bases *TupleObject) *TypeObject {
	var base, winner *TypeObject
	for _, baseProto := range bases.ObItem {
		if !PyType_Check(baseProto) {
			PyErr_Format(ts, PyExc_TypeError, "bases must be types; got '%T'", baseProto)
			return nil
		}
		baseI := asType(baseProto)
		if !_PyType_IsReady(baseI) {
			if PyType_Ready(ts, baseI) < 0 {
				return nil
			}
		}
		if !_PyType_HasFeature(baseI, Py_TPFLAGS_BASETYPE) {
			PyErr_Format(ts, PyExc_TypeError, "type '%.100s' is not an acceptable base type", baseI.TpName)
			return nil
		}
		candidate := solid_base(baseI)
		if winner == nil {
			winner = candidate
			base = baseI
		} else if PyType_IsSubtype(winner, candidate) {
		} else if PyType_IsSubtype(candidate, winner) {
			winner = candidate
			base = baseI
		} else {
			PyErr_SetString(ts, PyExc_TypeError, "multiple bases have instance lay-out conflict")
			return nil
		}
	}
	return base
}

func shape_differs(t1, t2 *TypeObject) bool {
	return t1.TpBasicsize != t2.TpBasicsize || t1.TpItemsize != t2.TpItemsize
}

// solid_base returns the most derived base of type whose instances are
// laid out differently from its base's. orochi: C calls itself for the base
// and compares type with the result, which has the layout of the base.
func solid_base(t *TypeObject) *TypeObject {
	for ; t.TpBase != nil; t = t.TpBase {
		if shape_differs(t, t.TpBase) {
			return t
		}
	}
	if shape_differs(t, &PyBaseObject_Type) {
		return t
	}
	return &PyBaseObject_Type
}

// get_builtin_base_with_dict returns the built-in base of type that has a
// __dict__ of its own, or nil.
func get_builtin_base_with_dict(t *TypeObject) *TypeObject {
	for t.TpBase != nil {
		if t.TpDictoffset != 0 && t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
			return t
		}
		t = t.TpBase
	}
	return nil
}

func get_dict_descriptor(ts *ThreadState, t *TypeObject) Value {
	descr := _PyType_Lookup(ts, t, _Py_ID.__dict__)
	if descr.IsNULL() || !PyDescr_IsData(descr) {
		return NULL
	}
	return descr
}

func raise_dict_descr_error(ts *ThreadState, obj Value) {
	PyErr_Format(ts, PyExc_TypeError, "this __dict__ descriptor does not support '%.200s' objects", Py_TYPE(obj).TpName)
}

// subtype_dict is the getter of the __dict__ of instances of classes.
func subtype_dict(ts *ThreadState, obj Value, context any) Value {
	base := get_builtin_base_with_dict(Py_TYPE(obj))
	if base != nil {
		descr := get_dict_descriptor(ts, base)
		if descr.IsNULL() {
			raise_dict_descr_error(ts, obj)
			return NULL
		}
		fn := Py_TYPE(descr).TpDescrGet
		if fn == nil {
			raise_dict_descr_error(ts, obj)
			return NULL
		}
		return fn(ts, descr, obj, typeValue(Py_TYPE(obj)))
	}
	return PyObject_GenericGetDict(ts, obj, context)
}

// _PyObject_SetDict sets the __dict__ of obj.
func _PyObject_SetDict(ts *ThreadState, obj, value Value) int {
	if !value.IsNULL() && !PyDict_Check(value) {
		PyErr_Format(ts, PyExc_TypeError, "__dict__ must be set to a dictionary, not a '%.200s'", Py_TYPE(value).TpName)
		return -1
	}
	dictptr := _PyObject_ComputedDictPointer(obj)
	if dictptr == nil {
		PyErr_SetString(ts, PyExc_AttributeError, "This object has no __dict__")
		return -1
	}
	dropShapeStorage(obj)
	if value.IsNULL() {
		*dictptr = nil
	} else {
		*dictptr = asDict(value)
	}
	return 0
}

// subtype_setdict is the setter of the __dict__ of instances of classes.
func subtype_setdict(ts *ThreadState, obj, value Value, context any) int {
	base := get_builtin_base_with_dict(Py_TYPE(obj))
	if base != nil {
		descr := get_dict_descriptor(ts, base)
		if descr.IsNULL() {
			raise_dict_descr_error(ts, obj)
			return -1
		}
		fn := Py_TYPE(descr).TpDescrSet
		if fn == nil {
			raise_dict_descr_error(ts, obj)
			return -1
		}
		return fn(ts, descr, obj, value)
	}
	return _PyObject_SetDict(ts, obj, value)
}

// subtype_getweakref is the getter of __weakref__ of instances of
// classes.
func subtype_getweakref(ts *ThreadState, obj Value, context any) Value {
	t := Py_TYPE(obj)
	if t.TpWeaklistoffset == 0 {
		PyErr_SetString(ts, PyExc_AttributeError, "This object has no __weakref__")
		return NULL
	}
	// orochi: the head of the list at layout.weaklistOffset, its first
	// weak reference that Go has not collected (weakrefobject.go).
	result := weakrefListHead(ts, obj)
	if result.IsNULL() {
		return Py_None
	}
	return result
}

// The getset definitions of the common descriptors (CPython's
// subtype_getset_dict and subtype_getset_weakref).
var (
	subtype_getset_dict = PyGetSetDef{
		Name: "__dict__", Get: subtype_dict, Set: subtype_setdict, Doc: "dictionary for instance variables",
	}
	subtype_getset_weakref = PyGetSetDef{
		Name: "__weakref__", Get: subtype_getweakref, Doc: "list of weak references to the object",
	}
)

// valid_identifier checks an item of __slots__.
func valid_identifier(ts *ThreadState, s Value) bool {
	if !PyUnicode_Check(s) {
		PyErr_Format(ts, PyExc_TypeError, "__slots__ items must be strings, not '%.200s'", Py_TYPE(s).TpName)
		return false
	}
	if !PyUnicode_IsIdentifier(asStr(s)) {
		PyErr_SetString(ts, PyExc_TypeError, "__slots__ must be identifiers")
		return false
	}
	return true
}

// type_init is type.__init__.
func type_init(ts *ThreadState, cls Value, args *TupleObject, kwds *DictObject) int {
	if kwds != nil && len(args.ObItem) == 1 && kwds.maUsed != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "type.__init__() takes no keyword arguments")
		return -1
	}
	if len(args.ObItem) != 1 && len(args.ObItem) != 3 {
		PyErr_SetString(ts, PyExc_TypeError, "type.__init__() takes 1 or 3 arguments")
		return -1
	}
	return 0
}

// _PyType_CalculateMetaclass determines the most derived metatype.
func _PyType_CalculateMetaclass(ts *ThreadState, metatype *TypeObject, bases *TupleObject) *TypeObject {
	// Determine the proper metatype to deal with this, and check for
	// metatype conflicts while we're at it. Note that if some other
	// metatype wins to contract, it's possible that its instances are not
	// types.
	winner := metatype
	for _, tmp := range bases.ObItem {
		tmptype := Py_TYPE(tmp)
		if PyType_IsSubtype(winner, tmptype) {
			continue
		}
		if PyType_IsSubtype(tmptype, winner) {
			winner = tmptype
			continue
		}
		// else:
		PyErr_SetString(ts, PyExc_TypeError,
			"metaclass conflict: the metaclass of a derived class must be a (non-strict) subclass of the metaclasses of all its bases")
		return nil
	}
	return winner
}

// type_new_ctx is the state of type.__new__.
type type_new_ctx struct {
	metatype   *TypeObject
	args       *TupleObject
	kwds       *DictObject
	origDict   *DictObject
	name       *StrObject
	bases      *TupleObject
	base       *TypeObject
	slots      *TupleObject
	nslot      int
	addDict    int
	addWeak    int
	mayAddDict bool
	mayAddWeak bool
}

// type_new_visit_slots checks for valid slot names and two special cases.
func type_new_visit_slots(ts *ThreadState, ctx *type_new_ctx) int {
	for _, name := range ctx.slots.ObItem {
		if !valid_identifier(ts, name) {
			return -1
		}
		if _PyUnicode_EqualToASCIIString(asStr(name), "__dict__") {
			if !ctx.mayAddDict || ctx.addDict != 0 {
				PyErr_SetString(ts, PyExc_TypeError, "__dict__ slot disallowed: we already got one")
				return -1
			}
			ctx.addDict++
		}
		if _PyUnicode_EqualToASCIIString(asStr(name), "__weakref__") {
			if !ctx.mayAddWeak || ctx.addWeak != 0 {
				PyErr_SetString(ts, PyExc_TypeError, "__weakref__ slot disallowed: we already got one")
				return -1
			}
			ctx.addWeak++
		}
	}
	return 0
}

// type_new_copy_slots copies slots into a list, mangles names and sorts
// them. Sorted names are needed for __class__ assignment.
func type_new_copy_slots(ts *ThreadState, ctx *type_new_ctx, dict *DictObject) *TupleObject {
	newSlots := make([]Value, 0, ctx.nslot-ctx.addDict-ctx.addWeak)
	for _, slot := range ctx.slots.ObItem {
		if (ctx.addDict != 0 && _PyUnicode_EqualToASCIIString(asStr(slot), "__dict__")) ||
			(ctx.addWeak != 0 && _PyUnicode_EqualToASCIIString(asStr(slot), "__weakref__")) {
			continue
		}
		slot = _Py_Mangle(ts, ctx.name.value(), slot)
		if slot.IsNULL() {
			return nil
		}
		newSlots = append(newSlots, slot)
		r := PyDict_Contains(ts, dict.value(), slot)
		if r < 0 {
			return nil
		}
		if r > 0 {
			// CPython inserts these names (when needed) into the namespace
			// when creating a class. They will be deleted below so won't
			// act as class variables.
			s := asStr(slot)
			if !_PyUnicode_EqualToASCIIString(s, "__qualname__") &&
				!_PyUnicode_EqualToASCIIString(s, "__classcell__") &&
				!_PyUnicode_EqualToASCIIString(s, "__classdictcell__") {
				PyErr_Format(ts, PyExc_ValueError, "%R in __slots__ conflicts with class variable", slot)
				return nil
			}
		}
	}
	l := listFromSlice(newSlots)
	if PyList_Sort(ts, l.value()) == -1 {
		return nil
	}
	return tupleFromSlice(l.ObItem)
}

// type_new_slots_bases lets secondary bases provide weakrefs or dict.
func type_new_slots_bases(ctx *type_new_ctx) {
	nbases := len(ctx.bases.ObItem)
	if nbases > 1 && ((ctx.mayAddDict && ctx.addDict == 0) || (ctx.mayAddWeak && ctx.addWeak == 0)) {
		for _, obj := range ctx.bases.ObItem {
			if obj.O == &ctx.base.Object {
				// Skip primary base
				continue
			}
			base := asType(obj)
			if ctx.mayAddDict && ctx.addDict == 0 && base.TpDictoffset != 0 {
				ctx.addDict++
			}
			if ctx.mayAddWeak && ctx.addWeak == 0 && base.TpWeaklistoffset != 0 {
				ctx.addWeak++
			}
			if ctx.mayAddDict && ctx.addDict == 0 {
				continue
			}
			if ctx.mayAddWeak && ctx.addWeak == 0 {
				continue
			}
			// Nothing more to check
			break
		}
	}
}

func type_new_slots_impl(ts *ThreadState, ctx *type_new_ctx, dict *DictObject) int {
	if type_new_visit_slots(ts, ctx) < 0 {
		return -1
	}
	newSlots := type_new_copy_slots(ts, ctx, dict)
	if newSlots == nil {
		return -1
	}
	ctx.slots = newSlots
	ctx.nslot = len(newSlots.ObItem)
	// Secondary bases may provide weakrefs or dict
	type_new_slots_bases(ctx)
	return 0
}

func type_new_slots(ts *ThreadState, ctx *type_new_ctx, dict *DictObject) int {
	// Check for a __slots__ sequence variable in dict, and count it
	ctx.addDict = 0
	ctx.addWeak = 0
	ctx.mayAddDict = ctx.base.TpDictoffset == 0
	ctx.mayAddWeak = ctx.base.TpWeaklistoffset == 0
	if ctx.slots == nil {
		if ctx.mayAddDict {
			ctx.addDict++
		}
		if ctx.mayAddWeak && ctx.base.TpItemsize == 0 {
			ctx.addWeak++
		}
	} else {
		// Have slots
		if type_new_slots_impl(ts, ctx, dict) < 0 {
			return -1
		}
	}
	return 0
}

// type_new_alloc allocates the type object.
func type_new_alloc(ts *ThreadState, ctx *type_new_ctx) *TypeObject {
	metatype := ctx.metatype
	tv := PyType_GenericAlloc(ts, metatype, ctx.nslot)
	if tv.IsNULL() {
		return nil
	}
	t := asType(tv)
	// Initialize tp_flags. All heap types need GC, since we can create a
	// reference cycle by storing an instance on one of its parents.
	t.TpFlags = Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HEAPTYPE | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC
	// A program can have the class before it is ready: from its __class__ cell,
	// when what follows in type_new_set_attrs raises.
	t.TypeSlots = &emptyTypeSlots
	t.TpBases = ctx.bases
	t.TpBase = ctx.base
	t.HtName = ctx.name
	t.HtModule = valueRef{}
	return t
}

func type_new_set_name(ts *ThreadState, ctx *type_new_ctx, t *TypeObject) int {
	var ok bool
	if t.TpName, ok = PyUnicode_AsUTF8AndCheck(ts, ctx.name); !ok {
		return -1
	}
	if strings.IndexByte(t.TpName, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "type name must not contain null characters")
		return -1
	}
	return 0
}

// type_new_set_module sets __module__ in the dict.
func type_new_set_module(ts *ThreadState, dict *DictObject) int {
	r := PyDict_Contains(ts, dict.value(), _Py_ID.__module__.value())
	if r < 0 {
		return -1
	}
	if r > 0 {
		return 0
	}
	globals := PyEval_GetGlobals(ts)
	if globals == nil {
		return 0
	}
	var module Value
	r = PyDict_GetItemRef(ts, globals.value(), _Py_ID.__name__.value(), &module)
	if !module.IsNULL() {
		r = PyDict_SetItem(ts, dict.value(), _Py_ID.__module__.value(), module)
	}
	return r
}

// type_new_set_ht_name sets ht_qualname to dict['__qualname__'] if
// available, else to __name__.
func type_new_set_ht_name(ts *ThreadState, t *TypeObject, dict *DictObject) int {
	var qualname Value
	if PyDict_GetItemRef(ts, dict.value(), _Py_ID.__qualname__.value(), &qualname) < 0 {
		return -1
	}
	if !qualname.IsNULL() {
		if !PyUnicode_Check(qualname) {
			PyErr_Format(ts, PyExc_TypeError, "type __qualname__ must be a str, not %s", Py_TYPE(qualname).TpName)
			return -1
		}
		t.HtQualname = asStr(qualname)
		if PyDict_DelItem(ts, dict.value(), _Py_ID.__qualname__.value()) < 0 {
			return -1
		}
	} else {
		t.HtQualname = t.HtName
	}
	return 0
}

// type_new_set_doc sets tp_doc to dict['__doc__'] when it is a str.
func type_new_set_doc(ts *ThreadState, t *TypeObject, dict *DictObject) int {
	doc := PyDict_GetItemWithError(ts, dict.value(), _Py_ID.__doc__.value())
	if doc.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		// no __doc__ key
		return 0
	}
	if !PyUnicode_Check(doc) {
		// ignore non-string __doc__
		return 0
	}
	docStr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(doc))
	if !ok {
		return -1
	}
	// Silently truncate the docstring if it contains a null byte
	if i := strings.IndexByte(docStr, 0); i >= 0 {
		docStr = docStr[:i]
	}
	t.TpDoc = docStr
	return 0
}

func type_new_staticmethod(ts *ThreadState, dict *DictObject, attr Value) int {
	fn := PyDict_GetItemWithError(ts, dict.value(), attr)
	if fn.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		return 0
	}
	if !PyFunction_Check(fn) {
		return 0
	}
	staticFunc := PyStaticMethod_New(ts, fn)
	if staticFunc.IsNULL() {
		return -1
	}
	return PyDict_SetItem(ts, dict.value(), attr, staticFunc)
}

func type_new_classmethod(ts *ThreadState, dict *DictObject, attr Value) int {
	fn := PyDict_GetItemWithError(ts, dict.value(), attr)
	if fn.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		return 0
	}
	if !PyFunction_Check(fn) {
		return 0
	}
	method := PyClassMethod_New(ts, fn)
	if method.IsNULL() {
		return -1
	}
	return PyDict_SetItem(ts, dict.value(), attr, method)
}

// type_add_common_descriptor adds the shared __dict__ or __weakref__
// descriptor to the dict of a new class, creating it for the interpreter
// the first time (CPython's type_add_common_descriptor).
func type_add_common_descriptor(ts *ThreadState, cache *Value, getsetDef *PyGetSetDef, dict *DictObject) int {
	descr := *cache
	if descr.IsNULL() {
		descr = PyDescr_NewGetSet(ts, &PyBaseObject_Type, getsetDef)
		if descr.IsNULL() {
			return -1
		}
		*cache = descr
	}
	if PyDict_SetDefaultRef(ts, dict.value(), asDescr(descr).dName.value(), descr, nil) < 0 {
		return -1
	}
	return 0
}

// type_new_descriptors adds descriptors for custom slots from __slots__,
// or for __dict__.
func type_new_descriptors(ts *ThreadState, ctx *type_new_ctx, t *TypeObject) int {
	slotoffset := ctx.base.TpBasicsize
	baseSlots := 0
	if ctx.base.layout.extOffset != 0 {
		baseSlots = ctx.base.layout.nslots
	}
	var members []PyMemberDef
	if t.HtSlots != nil {
		if ctx.base.TpItemsize != 0 && ctx.base.TpFlags&Py_TPFLAGS_TUPLE_SUBCLASS == 0 {
			PyErr_Format(ts, PyExc_TypeError, "arbitrary __slots__ not supported for subtype of '%s'", ctx.base.TpName)
			return -1
		}
		for i, name := range t.HtSlots.ObItem {
			index := baseSlots + i
			n := PyUnicode_AsUTF8(asStr(name))
			members = append(members, PyMemberDef{
				Name:       n,
				Get:        slotMemberGet(n, index),
				Set:        slotMemberSet(n, index),
				ObjectSlot: true,
				SlotIndex:  index,
			})
			// __dict__ and __weakref__ are already filtered out
			slotoffset += 8
		}
	}
	if ctx.addWeak != 0 {
		t.TpFlags |= Py_TPFLAGS_MANAGED_WEAKREF
		t.TpWeaklistoffset = MANAGED_WEAKREF_OFFSET
	}
	if ctx.addDict != 0 {
		t.TpFlags |= Py_TPFLAGS_MANAGED_DICT
		t.TpDictoffset = -1
	}
	t.TpBasicsize = slotoffset
	t.TpItemsize = ctx.base.TpItemsize
	t.TpMembers = members

	// orochi: the Go layout of the instances. A class's instances are
	// extended[T] of the struct T of its solid built-in base, or a T when the
	// class adds nothing to it, as a named tuple does.
	baseLayout := ctx.base.layout
	var l layout
	bare := baseLayout.extOffset == 0 && len(members) == 0 && ctx.addDict == 0 && ctx.addWeak == 0 && baseLayout.host == nil
	if baseLayout.extOffset != 0 || bare {
		l = *baseLayout // a class: the same struct
	} else {
		l = *baseLayout.extended
	}
	l.bare = bare
	if !bare {
		l.extended = nil
	}
	l.nslots = baseSlots + len(members)
	switch {
	case ctx.base.TpDictoffset != 0:
		// the instances of the base have a dict already, where its layout
		// says
	case ctx.addDict != 0:
		l.dictOffset = l.extOffset + unsafe.Offsetof(instExt{}.dict)
	default:
		l.dictOffset = 0
	}
	switch {
	case ctx.base.TpWeaklistoffset != 0:
		// the instances of the base have a weak reference list already,
		// where its layout says
	case ctx.addWeak != 0:
		l.weaklistOffset = l.extOffset + unsafe.Offsetof(instExt{}.weaklist)
	default:
		l.weaklistOffset = 0
	}
	t.layout = classLayout(ts, ctx.base, &l)

	dict := t.TpDict
	if t.TpDictoffset != 0 {
		if type_add_common_descriptor(ts, &ts.interp.cachedObjects.dictDescriptor, &subtype_getset_dict, dict) < 0 {
			return -1
		}
	}
	if t.TpWeaklistoffset != 0 {
		if type_add_common_descriptor(ts, &ts.interp.cachedObjects.weakrefDescriptor, &subtype_getset_weakref, dict) < 0 {
			return -1
		}
	}
	return 0
}

// classLayoutKey is what the layouts of the classes that derive from one static type
// and have no named __slots__ differ in.
type classLayoutKey struct {
	base                       *layout
	dictOffset, weaklistOffset uintptr
	bare                       bool
}

// classLayout returns l, the layout of the instances of a new class with the base
// base, or an equal one that other classes have: that of the base, or the one of
// another class of the interpreter that derives from the same static type. Nothing
// writes to a layout once a type has it.
func classLayout(ts *ThreadState, base *TypeObject, l *layout) *layout {
	b := base.layout
	if l.dictOffset == b.dictOffset && l.weaklistOffset == b.weaklistOffset && l.extOffset == b.extOffset &&
		l.nslots == b.nslots && l.extended == b.extended && l.bare == b.bare {
		return b
	}
	var key classLayoutKey
	if base.staticIndex != 0 && l.nslots == 0 {
		key = classLayoutKey{b, l.dictOffset, l.weaklistOffset, l.bare}
		if other := ts.interp.classLayouts[key]; other != nil {
			return other
		}
	}
	own := *l
	if key.base != nil {
		if ts.interp.classLayouts == nil {
			ts.interp.classLayouts = make(map[classLayoutKey]*layout)
		}
		ts.interp.classLayouts[key] = &own
	}
	return &own
}

// MANAGED_WEAKREF_OFFSET is the tp_weaklistoffset of managed weak
// references.
const MANAGED_WEAKREF_OFFSET = -32

// slotMemberGet returns the getter of the __slots__ entry index, named
// name (PyMember_GetOne for Py_T_OBJECT_EX, with member_get_object of
// Python/structmember.c).
func slotMemberGet(name string, index int) func(ts *ThreadState, obj Value) Value {
	return func(ts *ThreadState, obj Value) Value {
		v := instExtOf(obj, Py_TYPE(obj).layout).slots[index]
		if v.IsNULL() {
			return PyErr_Format(ts, PyExc_AttributeError,
				"'%T' object has no attribute '%s'",
				obj, name)
		}
		return v
	}
}

// slotMemberSet returns the setter of the __slots__ entry index, named
// name (PyMember_SetOne for Py_T_OBJECT_EX).
func slotMemberSet(name string, index int) func(ts *ThreadState, obj, value Value) int {
	return func(ts *ThreadState, obj, value Value) int {
		slots := instExtOf(obj, Py_TYPE(obj).layout).slots
		oldv := slots[index]
		slots[index] = value
		if value.IsNULL() && oldv.IsNULL() {
			// Raise an exception when attempting to delete an already deleted
			// attribute.
			// Differently from Py_T_OBJECT_EX, _Py_T_OBJECT does not raise an
			// exception here (PyMember_GetOne will return Py_None instead of
			// NULL).
			PyErr_SetString(ts, PyExc_AttributeError, name)
			return -1
		}
		return 0
	}
}

func type_new_set_slots(ctx *type_new_ctx, t *TypeObject) {
	t.TpGetset = nil
	// Special case some slots
	if t.TpDictoffset != 0 || ctx.nslot > 0 {
		base := ctx.base
		if base.TpGetattro == nil {
			t.TpGetattro = PyObject_GenericGetAttr
		}
		if base.TpSetattro == nil {
			t.TpSetattro = PyObject_GenericSetAttr
		}
	}
}

// type_new_set_classcell stores type in the class' cell if one is
// supplied.
func type_new_set_classcell(ts *ThreadState, t *TypeObject, dict *DictObject) int {
	cell := PyDict_GetItemWithError(ts, dict.value(), _Py_ID.__classcell__.value())
	if cell.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		return 0
	}
	// At least one method requires a reference to its defining class
	if !PyCell_Check(cell) {
		PyErr_Format(ts, PyExc_TypeError, "__classcell__ must be a nonlocal cell, not %.200R", typeValue(Py_TYPE(cell)))
		return -1
	}
	PyCell_Set(ts, cell, typeValue(t))
	return PyDict_DelItem(ts, dict.value(), _Py_ID.__classcell__.value())
}

func type_new_set_classdictcell(ts *ThreadState, dict *DictObject) int {
	cell := PyDict_GetItemWithError(ts, dict.value(), _Py_ID.__classdictcell__.value())
	if cell.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		return 0
	}
	// At least one method requires a reference to the dict of its
	// defining class
	if !PyCell_Check(cell) {
		PyErr_Format(ts, PyExc_TypeError, "__classdictcell__ must be a nonlocal cell, not %.200R", typeValue(Py_TYPE(cell)))
		return -1
	}
	PyCell_Set(ts, cell, dict.value())
	return PyDict_DelItem(ts, dict.value(), _Py_ID.__classdictcell__.value())
}

func type_new_set_attrs(ts *ThreadState, ctx *type_new_ctx, t *TypeObject) int {
	if type_new_set_name(ts, ctx, t) < 0 {
		return -1
	}
	dict := t.TpDict
	if type_new_set_module(ts, dict) < 0 {
		return -1
	}
	if type_new_set_ht_name(ts, t, dict) < 0 {
		return -1
	}
	if type_new_set_doc(ts, t, dict) < 0 {
		return -1
	}
	// Special-case __new__: if it's a plain function, make it a static
	// function
	if type_new_staticmethod(ts, dict, _Py_ID.__new__.value()) < 0 {
		return -1
	}
	// Special-case __init_subclass__ and __class_getitem__: if they are
	// plain functions, make them classmethods
	if type_new_classmethod(ts, dict, _Py_ID.__init_subclass__.value()) < 0 {
		return -1
	}
	if type_new_classmethod(ts, dict, _Py_ID.__class_getitem__.value()) < 0 {
		return -1
	}
	if type_new_descriptors(ts, ctx, t) < 0 {
		return -1
	}
	type_new_set_slots(ctx, t)
	if type_new_set_classcell(ts, t, dict) < 0 {
		return -1
	}
	if type_new_set_classdictcell(ts, dict) < 0 {
		return -1
	}
	return 0
}

func type_new_get_slots(ts *ThreadState, ctx *type_new_ctx, dict *DictObject) int {
	slots := PyDict_GetItemWithError(ts, dict.value(), _Py_ID.__slots__.value())
	if slots.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		ctx.slots = nil
		ctx.nslot = 0
		return 0
	}
	// Make it into a tuple
	var newSlots Value
	if PyUnicode_Check(slots) {
		newSlots = PyTuple_Pack(slots)
	} else {
		newSlots = PySequence_Tuple(ts, slots)
	}
	if newSlots.IsNULL() {
		return -1
	}
	ctx.slots = asTuple(newSlots)
	ctx.nslot = len(ctx.slots.ObItem)
	return 0
}

func type_new_init(ts *ThreadState, ctx *type_new_ctx) *TypeObject {
	d := _PyDict_CopyAsDict(ts, ctx.origDict.value())
	if d.IsNULL() {
		return nil
	}
	dict := asDict(d)
	if type_new_get_slots(ts, ctx, dict) < 0 {
		return nil
	}
	if type_new_slots(ts, ctx, dict) < 0 {
		return nil
	}
	t := type_new_alloc(ts, ctx)
	if t == nil {
		return nil
	}
	t.TpDict = dict
	setHeapTypeDict(t, dict)
	if ctx.slots != nil && len(ctx.slots.ObItem) != 0 {
		t.HtSlots = ctx.slots
		ctx.slots = nil
	} else {
		t.HtSlots = nil
		ctx.slots = nil
	}
	return t
}

func type_new_impl(ts *ThreadState, ctx *type_new_ctx) Value {
	t := type_new_init(ts, ctx)
	if t == nil {
		return NULL
	}
	if type_new_set_attrs(ts, ctx, t) < 0 {
		return NULL
	}
	// Initialize the rest
	if PyType_Ready(ts, t) < 0 {
		return NULL
	}
	// Put the proper slots in place
	fixup_slot_dispatchers(ts, t)
	if !_PyDict_HasOnlyStringKeys(t.TpDict) {
		if PyErr_WarnFormat(ts, PyExc_RuntimeWarning, 1, "non-string key in the __dict__ of class %.200s", t.TpName) == -1 {
			return NULL
		}
	}
	if type_new_set_names(ts, t) < 0 {
		return NULL
	}
	if type_new_init_subclass(ts, t, ctx.kwds) < 0 {
		return NULL
	}
	return typeValue(t)
}

func type_new_get_bases(ts *ThreadState, ctx *type_new_ctx, typ *Value) int {
	nbases := len(ctx.bases.ObItem)
	if nbases == 0 {
		// Adjust for empty tuple bases
		ctx.base = &PyBaseObject_Type
		ctx.bases = asTuple(PyTuple_Pack(typeValue(ctx.base)))
		return 0
	}
	for _, base := range ctx.bases.ObItem {
		if PyType_Check(base) {
			continue
		}
		rc := PyObject_HasAttrWithError(ts, base, _Py_ID.__mro_entries__.value())
		if rc < 0 {
			return -1
		}
		if rc != 0 {
			PyErr_SetString(ts, PyExc_TypeError, "type() doesn't support MRO entry resolution; use types.new_class()")
			return -1
		}
	}
	// Search the bases for the proper metatype to deal with this
	winner := _PyType_CalculateMetaclass(ts, ctx.metatype, ctx.bases)
	if winner == nil {
		return -1
	}
	if winner != ctx.metatype {
		if !isFunc(winner.TpNew, type_new) {
			// Check if tp_new is NULL (cannot instantiate this type)
			if winner.TpNew == nil {
				PyErr_Format(ts, PyExc_TypeError, "cannot create '%.400s' instances", winner.TpName)
				return -1
			}
			// Pass it to the winner
			*typ = winner.TpNew(ts, winner, ctx.args, ctx.kwds)
			if typ.IsNULL() {
				return -1
			}
			return 1
		}
		ctx.metatype = winner
	}
	// Calculate best base, and check that all bases are type objects
	base := find_best_base(ts, ctx.bases)
	if base == nil {
		return -1
	}
	ctx.base = base
	return 0
}

// type_new is type.__new__(name, bases, dict): a new class.
func type_new(ts *ThreadState, metatype *TypeObject, args *TupleObject, kwds *DictObject) Value {
	// Parse arguments: (name, bases, dict)
	if len(args.ObItem) != 3 {
		return PyErr_Format(ts, PyExc_TypeError, "type.__new__() takes exactly 3 arguments (%zd given)", len(args.ObItem))
	}
	name, bases, origDict := args.ObItem[0], args.ObItem[1], args.ObItem[2]
	if !PyUnicode_Check(name) {
		return PyErr_Format(ts, PyExc_TypeError, "type.__new__() argument 1 must be str, not %.50s", typeNameOrNone(name))
	}
	if !PyTuple_Check(bases) {
		return PyErr_Format(ts, PyExc_TypeError, "type.__new__() argument 2 must be tuple, not %.50s", typeNameOrNone(bases))
	}
	if !PyAnyDict_Check(origDict) {
		return PyErr_Format(ts, PyExc_TypeError, "type.__new__() argument 3 must be dict or frozendict, not %T", origDict)
	}
	ctx := type_new_ctx{
		metatype: metatype,
		args:     args,
		kwds:     kwds,
		origDict: asDict(origDict),
		name:     asStr(name),
		bases:    asTuple(bases),
	}
	var typ Value
	res := type_new_get_bases(ts, &ctx, &typ)
	if res < 0 {
		return NULL
	}
	if res == 1 {
		return typ
	}
	return type_new_impl(ts, &ctx)
}

// type_new_set_names calls __set_name__ on all attributes (including
// descriptors) in a newly generated type.
func type_new_set_names(ts *ThreadState, t *TypeObject) int {
	namesToSet := PyDict_Copy(ts, t.TpDict.value())
	if namesToSet.IsNULL() {
		return -1
	}
	i := 0
	var key, value Value
	for PyDict_Next(namesToSet, &i, &key, &value) {
		setName := _PyObject_LookupSpecial(ts, value, _Py_ID.__set_name__)
		if setName.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return -1
			}
			continue
		}
		res := PyObject_Vectorcall(ts, setName, []Value{typeValue(t), key}, nil)
		if res.IsNULL() {
			_PyErr_FormatNote(ts, "Error calling __set_name__ on '%.100s' instance %R in '%.100s'",
				Py_TYPE(value).TpName, key, t.TpName)
			return -1
		}
	}
	return 0
}

// type_new_init_subclass calls __init_subclass__ on the parent of a newly
// generated type.
func type_new_init_subclass(ts *ThreadState, t *TypeObject, kwds *DictObject) int {
	super := PyObject_Vectorcall(ts, typeValue(&PySuper_Type), []Value{typeValue(t), typeValue(t)}, nil)
	if super.IsNULL() {
		return -1
	}
	fn := PyObject_GetAttr(ts, super, _Py_ID.__init_subclass__.value())
	if fn.IsNULL() {
		return -1
	}
	result := PyObject_VectorcallDict(ts, fn, nil, kwds)
	if result.IsNULL() {
		return -1
	}
	return 0
}

// find_name_in_mro looks up name in the dicts of the MRO of type: 1 with
// *out set, 0 when missing, -1 on error (cleared).
func find_name_in_mro(ts *ThreadState, t *TypeObject, name *StrObject, out *Value) int {
	*out = NULL
	// Look in tp_dict of types in MRO
	mro := t.TpMro
	if mro == nil {
		if !is_readying(t) {
			if PyType_Ready(ts, t) < 0 {
				PyErr_Clear(ts)
				return -1
			}
			mro = t.TpMro
		}
		if mro == nil {
			return -1
		}
	}
	exact := PyUnicode_CheckExact(name.value())
	for _, base := range mro.ObItem {
		dict := lookup_tp_dict(ts, asType(base))
		if exact {
			*out = dictGetStr(ts, dict, name)
			if out.IsNULL() && PyErr_Occurred(ts) != nil {
				PyErr_Clear(ts)
				return -1
			}
		} else {
			if PyDict_GetItemRef(ts, dict.value(), name.value(), out) < 0 {
				PyErr_Clear(ts)
				return -1
			}
		}
		if !out.IsNULL() {
			return 1
		}
	}
	return 0
}

/* ----- the type attribute lookup cache (_PyType_Lookup) */

// The cache can keep references to the names alive for longer than they
// normally would. This is why the maximum size is limited to
// MCACHE_MAX_ATTR_SIZE, since it might be a problem if very large strings
// are used as attribute names.
const (
	MCACHE_MAX_ATTR_SIZE = 100
	MCACHE_SIZE_EXP      = 12

	// typeCacheFirst is the number of entries of a new cache, and
	// typeCacheDisplaced how many of them lookups displace before it gets
	// 1<<MCACHE_SIZE_EXP.
	typeCacheFirst     = 1 << 9
	typeCacheDisplaced = 1 << 10
)

// typeCacheEntry is struct type_cache_entry. orochi: value is a reference,
// where C borrows it. The sweep before each collection clears the cache
// (python_sweep_thread_frames), as it drops the call caches' functions, so
// the cache never keeps a value alive through a collection after the type
// has let go of it.
type typeCacheEntry struct {
	version uint32     // initialized from type->tp_version_tag
	name    *StrObject // reference to exactly a str, or nil (C's None)
	value   Value      // or NULL
}

// typeCache is struct type_cache, the interpreter's (interp->types.type_cache).
// orochi: the table is first, which is small, as an interpreter that does little
// looks up few names and each has its own, until lookups have displaced
// typeCacheDisplaced entries between two sweeps. Then it is full, of C's size.
// displaced counts them. used is whether an entry was filled since the cache was
// last cleared, so a sweep that finds nothing to clear costs nothing.
type typeCache struct {
	full      *[1 << MCACHE_SIZE_EXP]typeCacheEntry // or nil
	first     *[typeCacheFirst]typeCacheEntry       // nil when full is not
	displaced int
	used      bool
}

func new_type_cache() typeCache {
	return typeCache{first: new([typeCacheFirst]typeCacheEntry)}
}

// start_type_cache is the cache of an interpreter that starts, which looks up
// more names than the small table holds: it has its full size until
// PyInterpreterState_DropStartCaches.
func start_type_cache() typeCache {
	return typeCache{full: new([1 << MCACHE_SIZE_EXP]typeCacheEntry)}
}

// entry returns the entry for the attribute name of a type with the version tag
// version: that of MCACHE_HASH(version, name >> 3). orochi: the name's address
// is stable, as the entry holds the name.
func (cache *typeCache) entry(version uint32, name *StrObject) *typeCacheEntry {
	hash := version ^ uint32(uintptr(unsafe.Pointer(name))>>3)
	if full := cache.full; full != nil {
		return &full[hash&(1<<MCACHE_SIZE_EXP-1)]
	}
	return &cache.first[hash&(typeCacheFirst-1)]
}

// grow gives the cache its full size, with the entries that it has.
func (cache *typeCache) grow() {
	first := cache.first
	cache.first, cache.full = nil, new([1 << MCACHE_SIZE_EXP]typeCacheEntry)
	for i := range first {
		if e := &first[i]; e.name != nil {
			*cache.entry(e.version, e.name) = *e
		}
	}
}

// MCACHE_CACHEABLE_NAME reports whether lookups of name may be cached.
func MCACHE_CACHEABLE_NAME(name *StrObject) bool {
	return PyUnicode_CheckExact(name.value()) && PyUnicode_GET_LENGTH(name) <= MCACHE_MAX_ATTR_SIZE
}

// type_cache_clear empties every entry of cache.
func type_cache_clear(cache *typeCache) {
	if cache.full != nil {
		*cache.full = [1 << MCACHE_SIZE_EXP]typeCacheEntry{}
	} else {
		*cache.first = [typeCacheFirst]typeCacheEntry{}
	}
	cache.displaced = 0
	cache.used = false
}

// _PyType_ClearCache clears interp's type cache and returns the last
// version tag assigned.
func _PyType_ClearCache(interp *Interpreter) uint32 {
	type_cache_clear(&interp.typeCache)
	return interp.nextVersionTag - 1
}

// PyType_ClearCache clears the type cache of the current interpreter.
func PyType_ClearCache(ts *ThreadState) uint32 {
	return _PyType_ClearCache(ts.interp)
}

// update_cache fills entry. (C returns the entry's old name for its caller
// to release.) orochi: when the lookup has run Python code that made the cache
// grow, entry is one of the small table, which nothing reads any more.
func update_cache(cache *typeCache, entry *typeCacheEntry, name *StrObject, versionTag uint32, value Value) {
	if cache.full == nil && entry.name != nil {
		if cache.displaced++; cache.displaced == typeCacheDisplaced {
			cache.grow()
			entry = cache.entry(versionTag, name)
		}
	}
	entry.value = value
	entry.name = name
	entry.version = versionTag
	cache.used = true
}

// should_assign_version_tag reports whether a lookup of name on t should
// first give t a version tag, so that the lookup can be cached.
func should_assign_version_tag(t *TypeObject, name *StrObject, versionTag uint32) bool {
	return versionTag == 0 &&
		t.tpVersionsUsed < MAX_VERSIONS_PER_CLASS &&
		MCACHE_CACHEABLE_NAME(name)
}

// _PyType_LookupAndVersion is _PyType_LookupStackRefAndVersion: the
// attribute name of the MRO of t, or NULL (never with an exception), and
// the version tag of t that the result is valid for (0 when it is not
// cached).
func _PyType_LookupAndVersion(ts *ThreadState, t *TypeObject, name *StrObject) (Value, uint32) {
	cache := &ts.interp.typeCache
	entry := cache.entry(t.TpVersionTag, name)
	if entry.version == t.TpVersionTag && entry.name == name {
		return entry.value, entry.version
	}

	var res Value
	var r int
	versionTag := t.TpVersionTag
	if should_assign_version_tag(t, name, versionTag) {
		assign_version_tag(ts, t)
		versionTag = t.TpVersionTag
		r = find_name_in_mro(ts, t, name, &res)
	} else {
		r = find_name_in_mro(ts, t, name, &res)
	}

	// Only put NULL results into cache if there was no error.
	if r < 0 {
		return NULL, 0
	}

	if versionTag == 0 || !MCACHE_CACHEABLE_NAME(name) {
		return res, 0
	}

	update_cache(cache, entry, name, versionTag, res)
	return res, versionTag
}

// _PyType_Lookup returns the attribute name of the MRO of type, or NULL
// (never with an exception).
func _PyType_Lookup(ts *ThreadState, t *TypeObject, name *StrObject) Value {
	res, _ := _PyType_LookupAndVersion(ts, t, name)
	return res
}

// is_dunder_name reports whether name is a double-underscore special name.
func is_dunder_name(name *StrObject) bool {
	n := PyUnicode_GET_LENGTH(name)
	// Special names contain at least "__x__" and are always ASCII.
	if n > 4 && name.ascii {
		s := name.data
		return s[0] == '_' && s[1] == '_' && s[n-2] == '_' && s[n-1] == '_'
	}
	return false
}

// _Py_type_getattro_impl looks up name on type: a data descriptor of the
// metatype, else the MRO of type, else the metatype's attribute. With
// suppressMissingAttribute, a missing attribute sets it instead of raising.
func _Py_type_getattro_impl(ts *ThreadState, t *TypeObject, name *StrObject, suppressMissingAttribute *bool) Value {
	metatype := Py_TYPE(typeValue(t))
	// Initialize this type (we'll assume the metatype is initialized)
	if !_PyType_IsReady(t) {
		if PyType_Ready(ts, t) < 0 {
			return NULL
		}
	}
	// No readable descriptor found yet
	var metaGet descrgetfunc
	// Look for the attribute in the metatype
	metaAttribute := _PyType_Lookup(ts, metatype, name)
	if !metaAttribute.IsNULL() {
		metaGet = Py_TYPE(metaAttribute).TpDescrGet
		if metaGet != nil && PyDescr_IsData(metaAttribute) {
			// Data descriptors implement tp_descr_set to intercept writes.
			// Assume the attribute is not overridden in type's tp_dict (and
			// bases): call the descriptor now.
			return metaGet(ts, metaAttribute, typeValue(t), typeValue(metatype))
		}
	}
	// No data descriptor found on metatype. Look in tp_dict of this type
	// and its bases
	attribute := _PyType_Lookup(ts, t, name)
	if !attribute.IsNULL() {
		// Implement descriptor functionality, if any
		if localGet := Py_TYPE(attribute).TpDescrGet; localGet != nil {
			// NULL 2nd argument indicates the descriptor was found on the
			// target object itself (or a base)
			return localGet(ts, attribute, NULL, typeValue(t))
		}
		return attribute
	}
	// No attribute found in local __dict__ (or bases): use the descriptor
	// from the metatype, if any
	if metaGet != nil {
		return metaGet(ts, metaAttribute, typeValue(t), typeValue(metatype))
	}
	// If an ordinary attribute was found on the metatype, return it now
	if !metaAttribute.IsNULL() {
		return metaAttribute
	}
	// Give up
	if suppressMissingAttribute == nil {
		PyErr_Format(ts, PyExc_AttributeError, "type object '%.100s' has no attribute '%U'", t.TpName, name.value())
	} else {
		// signal the caller we have not set an PyExc_AttributeError and
		// gave up
		*suppressMissingAttribute = true
	}
	return NULL
}

// type_getattro is the tp_getattro of type.
func type_getattro(ts *ThreadState, tp Value, name *StrObject) Value {
	return _Py_type_getattro_impl(ts, asType(tp), name, nil)
}

// type_update_dict stores value under name in the dict of type and
// updates the slots of type when name is a special method.
func type_update_dict(ts *ThreadState, t *TypeObject, dict *DictObject, name *StrObject, value Value) int {
	// Clear the VALID_VERSION flag of 'type' and all its subclasses.
	type_modified_unlocked(ts, t)
	var res int
	if value.IsNULL() {
		res = PyDict_DelItem(ts, dict.value(), name.value())
	} else {
		res = PyDict_SetItem(ts, dict.value(), name.value(), value)
	}
	if res < 0 {
		PyErr_Format(ts, PyExc_AttributeError, "type object '%.50s' has no attribute '%U'", t.TpName, name.value())
		_PyObject_SetAttributeErrorContext(ts, typeValue(t), name)
		return -1
	}
	if is_dunder_name(name) {
		return update_slot(ts, t, name)
	}
	return 0
}

// type_setattro is the tp_setattro of type.
func type_setattro(ts *ThreadState, self Value, name *StrObject, value Value) int {
	t := asType(self)
	if t.TpFlags&Py_TPFLAGS_IMMUTABLETYPE != 0 {
		PyErr_Format(ts, PyExc_TypeError, "cannot set %R attribute of immutable type '%s'", name.value(), t.TpName)
		return -1
	}
	if !PyUnicode_CheckExact(name.value()) {
		name = _PyUnicode_Copy(name)
	}
	name = PyUnicode_InternMortal(ts, name)
	metatype := Py_TYPE(self)
	descr := _PyType_Lookup(ts, metatype, name)
	if !descr.IsNULL() {
		if f := Py_TYPE(descr).TpDescrSet; f != nil {
			return f(ts, descr, self, value)
		}
	}
	dict := t.TpDict
	if dict == nil {
		// We don't just do PyType_Ready because we could already be
		// readying
		dict = newDict()
		t.TpDict = dict
		setHeapTypeDict(t, dict)
	}
	return type_update_dict(ts, t, dict, name, value)
}

// type___subclasses__ is type.__subclasses__().
func type___subclasses__(ts *ThreadState, self Value) Value {
	subs := subclassesOf(ts, asType(self))
	items := make([]Value, len(subs))
	for i, s := range subs {
		items[i] = typeValue(s)
	}
	return listFromSlice(items).value()
}

// type_prepare is type.__prepare__: a new dict.
func type_prepare(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return PyDict_New()
}

// merge_class_dict merges the __dict__ of aclass and of its bases
// (recursively) into dict.
//
// orochi: C does not count the recursion, and overflows its stack for an
// object whose __bases__ holds the object itself. dir() raises RecursionError
// here. A class is visited as often as there are ways to it.
func merge_class_dict(ts *ThreadState, dict, aclass Value) int {
	if _Py_EnterRecursiveVisit(ts, " while calling a Python object") != 0 {
		return -1
	}
	res := merge_class_dict_counted(ts, dict, aclass)
	_Py_LeaveRecursiveCallTstate(ts)
	return res
}

func merge_class_dict_counted(ts *ThreadState, dict, aclass Value) int {
	// Merge in the type's dict (if any).
	var classdict Value
	if PyObject_GetOptionalAttr(ts, aclass, _Py_ID.__dict__.value(), &classdict) < 0 {
		return -1
	}
	if !classdict.IsNULL() {
		if PyDict_Update(ts, dict, classdict) < 0 {
			return -1
		}
	}
	// Recursively merge in the base types' (if any) dicts.
	var bases Value
	if PyObject_GetOptionalAttr(ts, aclass, _Py_ID.__bases__.value(), &bases) < 0 {
		return -1
	}
	if !bases.IsNULL() {
		// We have no guarantee that bases is a real tuple
		n := PySequence_Size(ts, bases) // This better be right
		if n < 0 {
			return -1
		}
		for i := 0; i < n; i++ {
			base := PySequence_GetItem(ts, bases, i)
			if base.IsNULL() {
				return -1
			}
			if merge_class_dict(ts, dict, base) < 0 {
				return -1
			}
		}
	}
	return 0
}

// type___dir__ is type.__dir__().
func type___dir__(ts *ThreadState, self Value) Value {
	dict := PyDict_New()
	if merge_class_dict(ts, dict, self) == 0 {
		return PyDict_Keys(ts, dict)
	}
	return NULL
}

// type___sizeof__ is type.__sizeof__().
func type___sizeof__(ts *ThreadState, self Value) Value {
	t := asType(self)
	size := 0
	if _PyType_IsHeapType(t) {
		size = 944 // sizeof(PyHeapTypeObject)
		if t.TpFlags&Py_TPFLAGS_MANAGED_DICT != 0 {
			// orochi: the _PyDict_KeysSize of ht_cached_keys, which has no
			// counterpart here: the dicts of the instances do not share their
			// keys through the type. _PyDict_NewKeysForClass makes them, of
			// one size for all classes.
			const slots = 1 << 6 // NEXT_LOG2_SHARED_KEYS_MAX_SIZE
			size += sizeofPyDictKeysObject + slots + USABLE_FRACTION(slots)*sizeofPyDictUnicodeEntry
		}
	} else {
		size = 424 // sizeof(PyTypeObject)
	}
	return MakeInt(int64(size))
}

// excess_args reports whether args or kwds hold arguments.
func excess_args(args *TupleObject, kwds *DictObject) bool {
	return len(args.ObItem) != 0 || (kwds != nil && kwds.maUsed != 0)
}

// object_init is object.__init__.
func object_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	t := Py_TYPE(self)
	if excess_args(args, kwds) {
		if !isFunc(t.TpInit, object_init) {
			PyErr_SetString(ts, PyExc_TypeError, "object.__init__() takes exactly one argument (the instance to initialize)")
			return -1
		}
		if isFunc(t.TpNew, object_new) {
			PyErr_Format(ts, PyExc_TypeError, "%.200s.__init__() takes exactly one argument (the instance to initialize)", t.TpName)
			return -1
		}
	}
	return 0
}

// object_new is object.__new__.
func object_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	if excess_args(args, kwds) {
		if !isFunc(t.TpNew, object_new) {
			PyErr_SetString(ts, PyExc_TypeError, "object.__new__() takes exactly one argument (the type to instantiate)")
			return NULL
		}
		if isFunc(t.TpInit, object_init) {
			return PyErr_Format(ts, PyExc_TypeError, "%.200s() takes no arguments", t.TpName)
		}
	}
	if t.TpFlags&Py_TPFLAGS_IS_ABSTRACT != 0 {
		// Compute "', '".join(sorted(type.__abstractmethods__)) into
		// joined.
		abstractMethods := type_abstractmethods(ts, typeValue(t), nil)
		if abstractMethods.IsNULL() {
			return NULL
		}
		sortedMethods := PySequence_List(ts, abstractMethods)
		if sortedMethods.IsNULL() {
			return NULL
		}
		if PyList_Sort(ts, sortedMethods) != 0 {
			return NULL
		}
		joined := PyUnicode_Join(ts, PyUnicode_FromString("', '"), sortedMethods)
		if joined.IsNULL() {
			return NULL
		}
		methodCount := PyObject_Size(ts, sortedMethods)
		if methodCount == -1 {
			return NULL
		}
		s := ""
		if methodCount > 1 {
			s = "s"
		}
		return PyErr_Format(ts, PyExc_TypeError,
			"Can't instantiate abstract class %s without an implementation for abstract method%s '%U'",
			t.TpName, s, joined)
	}
	return PyType_GenericAlloc(ts, t, 0)
}

// object_repr is object.__repr__.
func object_repr(ts *ThreadState, self Value) Value {
	t := Py_TYPE(self)
	mod := type_module(ts, t)
	if mod.IsNULL() {
		PyErr_Clear(ts)
	} else if !PyUnicode_Check(mod) {
		mod = NULL
	}
	name := type_qualname(ts, typeValue(t), nil)
	if name.IsNULL() {
		return NULL
	}
	if !mod.IsNULL() && !_PyUnicode_EqualToASCIIString(asStr(mod), "builtins") {
		return PyUnicode_FromFormat(ts, "<%U.%U object at %p>", mod, name, self)
	}
	return PyUnicode_FromFormat(ts, "<%s object at %p>", t.TpName, self)
}

// object_str is object.__str__.
func object_str(ts *ThreadState, self Value) Value {
	f := Py_TYPE(self).TpRepr
	if f == nil {
		f = object_repr
	}
	return f(ts, self)
}

// object_richcompare is the comparison of object: identity for ==, the
// inverse of == for !=.
func object_richcompare(ts *ThreadState, self, other Value, op int) Value {
	switch op {
	case Py_EQ:
		// Return NotImplemented instead of False, so if two objects are
		// compared, both get a chance at the comparison. See issue #1393.
		if Is(self, other) {
			return Py_True
		}
		return Py_NotImplemented
	case Py_NE:
		// By default, __ne__() delegates to __eq__() and inverts the
		// result, unless the latter returns NotImplemented.
		rc := Py_TYPE(self).TpRichcompare
		if Is(self, Py_None) {
			// orochi: initStaticTypes took the slot out of the type.
			rc = _Py_BaseObject_RichCompare
		}
		if rc == nil {
			return Py_NotImplemented
		}
		res := rc(ts, self, other, Py_EQ)
		if !res.IsNULL() && !Is(res, Py_NotImplemented) {
			ok := PyObject_IsTrue(ts, res)
			if ok < 0 {
				return NULL
			}
			if ok != 0 {
				return Py_False
			}
			return Py_True
		}
		return res
	}
	return Py_NotImplemented
}

// _Py_BaseObject_RichCompare is object_richcompare as the tp_richcompare of
// a type whose comparison is object's: the slot is not the one of object, so
// the comparison methods get their wrappers in the type's dict.
// orochi: the types that have it take no subclasses, so the == that
// object_richcompare inverts for != is this function's, and the two are
// answered here without the calls.
func _Py_BaseObject_RichCompare(ts *ThreadState, self, other Value, op int) Value {
	if Is(self, other) {
		switch op {
		case Py_EQ:
			return Py_True
		case Py_NE:
			return Py_False
		}
	}
	return Py_NotImplemented
}

// object_get_class is object.__class__.
func object_get_class(ts *ThreadState, self Value, closure any) Value {
	return typeValue(Py_TYPE(self))
}

// object_set_class is the setter of object.__class__.
func object_set_class(ts *ThreadState, self, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "can't delete __class__ attribute")
		return -1
	}
	if !PyType_Check(value) {
		PyErr_Format(ts, PyExc_TypeError, "__class__ must be set to a class, not '%s' object", Py_TYPE(value).TpName)
		return -1
	}
	newto := asType(value)
	if PySys_Audit(ts, "object.__setattr__", self, "__class__", value) < 0 {
		return -1
	}
	oldto := Py_TYPE(self)
	// Only between mutable types, or between ModuleType subtypes: the
	// interpreter assumes that an instance of an immutable type, which
	// every static type is (PyType_Ready), keeps its class, and it interns
	// some of them, such as small ints (bpo-24912). A heap type that is
	// immutable, such as _asyncio.Future, is refused as well.
	if !(PyType_IsSubtype(newto, &PyModule_Type) && PyType_IsSubtype(oldto, &PyModule_Type)) &&
		(_PyType_HasFeature(newto, Py_TPFLAGS_IMMUTABLETYPE) || _PyType_HasFeature(oldto, Py_TPFLAGS_IMMUTABLETYPE)) {
		PyErr_Format(ts, PyExc_TypeError, "__class__ assignment only supported for mutable types or ModuleType subclasses")
		return -1
	}
	if !compatible_for_assignment(ts, oldto, newto, "__class__", true) {
		return -1
	}
	// orochi: the instance keeps its Go struct; compatible_for_assignment
	// has checked that the two types lay out their instances alike.
	self.O.ObType = newto
	if oldto.assumedPlain && (newto.TpDescrGet != nil && oldto.TpDescrGet == nil || newto.TpDescrSet != nil && oldto.TpDescrSet == nil || newto.TpFlags&Py_TPFLAGS_IMMUTABLETYPE != 0) {
		plainValuesChanged(ts)
	} else if oldto.assumedPlain {
		newto.assumedPlain = true
	}
	if PyType_IsSubtype(oldto, &PyModule_Type) || PyType_IsSubtype(oldto, &PyType_Type) {
		aotChanged(ts)
	}
	return 0
}

// compatible_with_tp_base reports whether child adds nothing to the layout
// of its base.
func compatible_with_tp_base(child *TypeObject) bool {
	parent := child.TpBase
	return parent != nil && child.TpBasicsize == parent.TpBasicsize && child.TpItemsize == parent.TpItemsize &&
		has_struct_of_base(child)
}

// has_struct_of_base reports whether the instances of t have no fields that
// those of its base lack, other than what classes add to theirs.
//
// orochi: C compares sizes only. A struct sequence type without hidden fields
// has the size of tuple, but its instances are another struct here, and in C
// too an instance of another subclass of tuple may have fewer items than the
// members of the type read.
func has_struct_of_base(t *TypeObject) bool {
	l, base := t.layout, t.TpBase.layout
	if l == base || l == nil || base == nil {
		return l == base
	}
	if l.extOffset != 0 && base.extended != nil {
		base = base.extended
	}
	return l.goType.Size() == base.goType.Size()
}

// same_slots_added reports whether a and b add the same __slots__ to the
// same base.
func same_slots_added(a, b *TypeObject) bool {
	base := a.TpBase
	if base != b.TpBase {
		return false
	}
	if !has_struct_of_base(a) || !has_struct_of_base(b) {
		return false
	}
	size := base.TpBasicsize
	if a.TpDictoffset == size && b.TpDictoffset == size {
		size += 8
	}
	if a.TpWeaklistoffset == size && b.TpWeaklistoffset == size {
		size += 8
	}
	// Check slots compliance
	if !_PyType_IsHeapType(a) || !_PyType_IsHeapType(b) {
		return false
	}
	slotsA, slotsB := a.HtSlots, b.HtSlots
	if slotsA != nil && slotsB != nil {
		if len(slotsA.ObItem) != len(slotsB.ObItem) {
			return false
		}
		for i := range slotsA.ObItem {
			if !_PyUnicode_Equal(asStr(slotsA.ObItem[i]), asStr(slotsB.ObItem[i])) {
				return false
			}
		}
		size += 8 * len(slotsA.ObItem)
	}
	return size == a.TpBasicsize && size == b.TpBasicsize
}

// compatible_flags checks the layout flags of origto and newto
// (CPython's compatible_flags). For __class__ assignment the flags should
// be the same; for __bases__ assignment the new base flags can only be
// set if the original class flags are set.
func compatible_flags(setclass bool, origto, newto *TypeObject, flags uint64) bool {
	if setclass {
		return (origto.TpFlags & flags) == (newto.TpFlags & flags)
	}
	return (^(origto.TpFlags & flags) & (newto.TpFlags & flags)) == 0
}

// compatible_layout reports whether the object layout of newto is
// compatible with origto (for __class__ assignment) or with the base of
// origto (for __bases__ assignment). It does not raise (CPython's
// compatible_layout).
func compatible_layout(origto, newto *TypeObject, setclass bool) bool {
	oldto := origto
	if !setclass {
		oldto = origto.TpBase
	}
	if !compatible_flags(setclass, origto, newto,
		Py_TPFLAGS_HAVE_GC|Py_TPFLAGS_INLINE_VALUES|Py_TPFLAGS_PREHEADER) {
		return false
	}
	// For __class__ assignment, tp_dictoffset and tp_weaklistoffset should
	// be the same for old and new types. For __bases__ assignment, they
	// can only be set in the new base if they are set in the original
	// class with the same value.
	if (setclass || newto.TpDictoffset != 0) && origto.TpDictoffset != newto.TpDictoffset {
		return false
	}
	if (setclass || newto.TpWeaklistoffset != 0) && origto.TpWeaklistoffset != newto.TpWeaklistoffset {
		return false
	}
	// It's tricky to tell if two arbitrary types are sufficiently
	// compatible as to be interchangeable; e.g., even if they have the
	// same tp_basicsize, they might have totally different struct fields.
	// It's much easier to tell if a type and its supertype are compatible;
	// e.g., if they have the same tp_basicsize, then that means they have
	// identical fields. So to check whether two arbitrary types are
	// compatible, we first find the highest supertype that each is
	// compatible with, and then if those supertypes are compatible then
	// the original types must also be compatible.
	newbase := newto
	oldbase := oldto
	for compatible_with_tp_base(newbase) {
		newbase = newbase.TpBase
	}
	for compatible_with_tp_base(oldbase) {
		oldbase = oldbase.TpBase
	}
	if newbase != oldbase && (newbase.TpBase != oldbase.TpBase || !same_slots_added(newbase, oldbase)) {
		return false
	}
	return true
}

// raise_layout_differs raises the layout incompatibility error of
// __class__ or __bases__ assignment (CPython's raise_layout_differs).
func raise_layout_differs(ts *ThreadState, attr string, newto, oldto *TypeObject) {
	PyErr_Format(ts, PyExc_TypeError, "%s assignment: '%s' object layout differs from '%s'", attr, newto.TpName, oldto.TpName)
}

// compatible_for_assignment checks that instances of origto can become
// instances of newto (assignment to __class__ or __bases__).
func compatible_for_assignment(ts *ThreadState, origto, newto *TypeObject, attr string, setclass bool) bool {
	// orochi: no deallocators to compare.
	oldto := origto
	if !setclass {
		oldto = origto.TpBase
	}
	if !compatible_layout(origto, newto, setclass) {
		raise_layout_differs(ts, attr, newto, oldto)
		return false
	}
	return true
}

// object_subclasshook is object.__subclasshook__: NotImplemented.
func object_subclasshook(ts *ThreadState, cls, arg Value) Value {
	return Py_NotImplemented
}

// object_init_subclass is object.__init_subclass__: nothing.
func object_init_subclass(ts *ThreadState, cls Value) Value {
	return Py_None
}

// object___format__ is object.__format__: str(self) for an empty format
// spec.
func object___format__(ts *ThreadState, self, formatSpec Value) Value {
	if !PyUnicode_Check(formatSpec) {
		_PyArg_BadArgument(ts, "__format__", "argument", "str", formatSpec)
		return NULL
	}
	// Issue 7994: If we're converting to a string, we should reject format
	// specifications
	if PyUnicode_GET_LENGTH(asStr(formatSpec)) > 0 {
		return PyErr_Format(ts, PyExc_TypeError, "unsupported format string passed to %.200s.__format__", Py_TYPE(self).TpName)
	}
	return PyObject_Str(ts, self)
}

// Py_SIZE returns the ob_size of the object ob, whose type is a
// variable-size type (tp_itemsize is not 0): the number of its items.
//
// orochi: C reads ob_size from the PyVarObject header of the object
// (Include/object.h). orochi's objects have no such header: each layout
// holds its items in a field of its own, whose length is the ob_size that
// C allocates the object with. The objects of the other variable-size
// types have no items in such a field:
//   - an int (and a bool), for which C's Py_SIZE asserts it is not called,
//     holds the tag of its value where a PyVarObject holds ob_size, and
//     object___sizeof__ reads that tag as ob_size all the same
//     (_PyVarObject_CAST(self)->ob_size): Py_SIZE returns it (lv_tag);
//   - a frame, a generator, a coroutine and an asynchronous generator have
//     a PyObject header, after which C reads a pointer as ob_size: the
//     frame's f_back, NULL until the frame outlives its execution, and the
//     list of weak references of the others, NULL until they are weakly
//     referenced. Py_SIZE returns 0, what C reads while it is NULL;
//   - a type holds room for its members: a heap type for its tp_members
//     (type_new_alloc allocates nslot items, PyType_FromMetaclass
//     nmembers), a static type for none.
func Py_SIZE(ob Value) int {
	switch {
	case PyLong_Check(ob):
		return int(lv_tag(ob))
	case PyTuple_Check(ob):
		return PyTuple_GET_SIZE(asTuple(ob))
	case PyBytes_Check(ob):
		return PyBytes_GET_SIZE(ob)
	case PyType_Check(ob):
		t := asType(ob)
		if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
			return 0
		}
		return len(t.TpMembers)
	case PyMemoryView_Check(ob):
		return len(_PyMemoryView_CAST(ob).obArray)
	case PyCode_Check(ob):
		return asCode(ob).ninstrs()
	case Py_IS_TYPE(ob, &Pattern_Type):
		return len(_PatternObject_CAST(ob).code)
	case Py_IS_TYPE(ob, &Match_Type):
		return len(_MatchObject_CAST(ob).mark)
	case Py_IS_TYPE(ob, &Template_Type):
		return len(_TemplateObject_CAST(ob).items)
	case Py_IS_TYPE(ob, &_PyHamt_BitmapNode_Type):
		return len(cast[PyHamtNode_Bitmap](ob.O).bArray)
	case Py_IS_TYPE(ob, &_PyHamt_CollisionNode_Type):
		return len(cast[PyHamtNode_Collision](ob.O).cArray)
	}
	// A frame, a generator, a coroutine or an asynchronous generator (see
	// above).
	return 0
}

// object___sizeof__ is object.__sizeof__.
func object___sizeof__(ts *ThreadState, self Value) Value {
	var res, isize int

	res = 0
	isize = Py_TYPE(self).TpItemsize
	if isize > 0 {
		/* This assumes that ob_size is valid if tp_itemsize is not 0,
		which isn't true for PyLongObject. */
		// orochi: _PyVarObject_CAST(self)->ob_size is Py_SIZE(self),
		// which is what C reads for an int too.
		res = Py_SIZE(self) * isize
	}
	res += Py_TYPE(self).TpBasicsize

	return PyLong_FromSsize_t(res)
}

// object___dir__ is object.__dir__: the attributes of the instance dict,
// of its class and of the bases of the class.
func object___dir__(ts *ThreadState, self Value) Value {
	var dict, itsclass Value
	// Get __dict__ (which may or may not be a real dict...)
	if PyObject_GetOptionalAttr(ts, self, _Py_ID.__dict__.value(), &dict) < 0 {
		return NULL
	}
	if dict.IsNULL() {
		dict = PyDict_New()
	} else if !PyDict_Check(dict) {
		dict = PyDict_New()
	} else {
		// Copy __dict__ to avoid mutating it.
		dict = PyDict_Copy(ts, dict)
	}
	if dict.IsNULL() {
		return NULL
	}
	// Merge in attrs reachable from its class.
	if PyObject_GetOptionalAttr(ts, self, _Py_ID.__class__.value(), &itsclass) < 0 {
		return NULL
	}
	// XXX(tomer): Perhaps fall back to Py_TYPE(obj) if no __class__ exists?
	if !itsclass.IsNULL() && merge_class_dict(ts, dict, itsclass) != 0 {
		return NULL
	}
	return PyDict_Keys(ts, dict)
}

// PyType_Type is type.
var PyType_Type TypeObject

// PyBaseObject_Type is object.
var PyBaseObject_Type TypeObject

const type_doc = "type(object) -> the object's type\n" +
	"type(name, bases, dict, **kwds) -> a new type"

const object_doc = "object()\n--\n\n" +
	"The base class of the class hierarchy.\n\n" +
	"When called, it accepts no arguments and returns a new featureless\n" +
	"instance that has no instance attributes and cannot be given any.\n"

var type_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{NbOr: _Py_union_type_or}, // type_as_number
}

func init() {
	PyType_Type = TypeObject{
		TpName:           "type",
		TpBasicsize:      944, // sizeof(PyHeapTypeObject)
		TpItemsize:       40,
		TpRepr:           type_repr,
		TpCall:           type_tp_call,
		TypeSlots:        &type_slots,
		TpGetattro:       type_getattro,
		TpSetattro:       type_setattro,
		TpFlags:          Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_TYPE_SUBCLASS | Py_TPFLAGS_HAVE_VECTORCALL | Py_TPFLAGS_ITEMS_AT_END,
		TpDoc:            type_doc,
		TpWeaklistoffset: 368,
		TpDictoffset:     264,
		TpInit:           type_init,
		TpNew:            type_new,
		TpVectorcall:     type_vectorcall,
		TpMethods: []PyMethodDef{
			{MlName: "mro", MlMeth: methNoargs(type_mro), MlFlags: METH_NOARGS, MlDoc: "mro($self, /)\n--\n\nReturn a type's method resolution order."},
			{MlName: "__subclasses__", MlMeth: methNoargs(type___subclasses__), MlFlags: METH_NOARGS, MlDoc: "__subclasses__($self, /)\n--\n\nReturn a list of immediate subclasses."},
			{MlName: "__prepare__", MlMeth: methFastcallKw(type_prepare), MlFlags: METH_FASTCALL | METH_KEYWORDS | METH_CLASS, MlDoc: "__prepare__($cls, name, bases, /, **kwds)\n--\n\nCreate the namespace for the class statement"},
			{MlName: "__instancecheck__", MlMeth: methO(type___instancecheck__), MlFlags: METH_O, MlDoc: "__instancecheck__($self, instance, /)\n--\n\nCheck if an object is an instance."},
			{MlName: "__subclasscheck__", MlMeth: methO(type___subclasscheck__), MlFlags: METH_O, MlDoc: "__subclasscheck__($self, subclass, /)\n--\n\nCheck if a class is a subclass."},
			{MlName: "__dir__", MlMeth: methNoargs(type___dir__), MlFlags: METH_NOARGS, MlDoc: "__dir__($self, /)\n--\n\nSpecialized __dir__ implementation for types."},
			{MlName: "__sizeof__", MlMeth: methNoargs(type___sizeof__), MlFlags: METH_NOARGS, MlDoc: "__sizeof__($self, /)\n--\n\nReturn memory consumption of the type object."},
		},
		TpMembers: []PyMemberDef{
			{Name: "__basicsize__", Get: func(ts *ThreadState, o Value) Value { return MakeInt(int64(asType(o).TpBasicsize)) }, ReadOnly: true},
			{Name: "__itemsize__", Get: func(ts *ThreadState, o Value) Value { return MakeInt(int64(asType(o).TpItemsize)) }, ReadOnly: true},
			{Name: "__flags__", Get: type_get_flags, ReadOnly: true},
			// Note that this value is misleading for static builtin
			// types, since the memory at this offset will always be NULL.
			{Name: "__weakrefoffset__", Get: func(ts *ThreadState, o Value) Value { return MakeInt(int64(asType(o).TpWeaklistoffset)) }, ReadOnly: true},
			{Name: "__base__", Get: func(ts *ThreadState, o Value) Value {
				if b := asType(o).TpBase; b != nil {
					return typeValue(b)
				}
				return Py_None
			}, ReadOnly: true},
			{Name: "__dictoffset__", Get: func(ts *ThreadState, o Value) Value { return MakeInt(int64(asType(o).TpDictoffset)) }, ReadOnly: true},
		},
		TpGetset: []PyGetSetDef{
			{Name: "__name__", Get: type_name, Set: type_set_name},
			{Name: "__qualname__", Get: type_qualname, Set: type_set_qualname},
			{Name: "__bases__", Get: type_get_bases, Set: type_set_bases},
			{Name: "__mro__", Get: type_get_mro},
			{Name: "__module__", Get: type_get_module, Set: type_set_module},
			{Name: "__abstractmethods__", Get: type_abstractmethods, Set: type_set_abstractmethods},
			{Name: "__dict__", Get: type_dict},
			{Name: "__doc__", Get: type_get_doc, Set: type_set_doc},
			{Name: "__text_signature__", Get: type_get_text_signature},
			{Name: "__annotations__", Get: type_get_annotations, Set: type_set_annotations},
			{Name: "__annotate__", Get: type_get_annotate, Set: type_set_annotate},
			{Name: "__type_params__", Get: type_get_type_params, Set: type_set_type_params},
		},
	}
	PyType_Type.ObType = &PyType_Type
	PyType_Type.layout = layoutOfWeak(unsafe.Offsetof(PyType_Type.TpDict), func(t *TypeObject) **weakrefList { return &t.tpWeaklist })

	PyBaseObject_Type = TypeObject{
		Object:        Object{ObType: &PyType_Type},
		TpName:        "object",
		TpBasicsize:   16,
		TpRepr:        object_repr,
		TpHash:        PyObject_GenericHash,
		TpStr:         object_str,
		TpGetattro:    PyObject_GenericGetAttr,
		TpSetattro:    PyObject_GenericSetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpDoc:         object_doc,
		TpRichcompare: object_richcompare,
		TpInit:        object_init,
		TpNew:         object_new,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce_ex__", MlMeth: methO(object___reduce_ex__), MlFlags: METH_O, MlDoc: "__reduce_ex__($self, protocol, /)\n--\n\nHelper for pickle."},
			{MlName: "__reduce__", MlMeth: methNoargs(object___reduce__), MlFlags: METH_NOARGS, MlDoc: "__reduce__($self, /)\n--\n\nHelper for pickle."},
			{MlName: "__getstate__", MlMeth: methNoargs(object___getstate__), MlFlags: METH_NOARGS, MlDoc: "__getstate__($self, /)\n--\n\nHelper for pickle."},
			{MlName: "__subclasshook__", MlMeth: methO(object_subclasshook), MlFlags: METH_CLASS | METH_O, MlDoc: object_subclasshook_doc},
			{MlName: "__init_subclass__", MlMeth: methNoargs(object_init_subclass), MlFlags: METH_CLASS | METH_NOARGS, MlDoc: object_init_subclass_doc},
			{MlName: "__format__", MlMeth: methO(object___format__), MlFlags: METH_O, MlDoc: "__format__($self, format_spec, /)\n--\n\nDefault object formatter.\n\nReturn str(self) if format_spec is empty. Raise TypeError otherwise."},
			{MlName: "__sizeof__", MlMeth: methNoargs(object___sizeof__), MlFlags: METH_NOARGS, MlDoc: "__sizeof__($self, /)\n--\n\nSize of object in memory, in bytes."},
			{MlName: "__dir__", MlMeth: methNoargs(object___dir__), MlFlags: METH_NOARGS, MlDoc: "__dir__($self, /)\n--\n\nDefault dir() implementation."},
		},
		TpGetset: []PyGetSetDef{
			{Name: "__class__", Get: object_get_class, Set: object_set_class, Doc: "the object's class"},
		},
	}
	PyBaseObject_Type.layout = layoutOf[Object](0)
	registerStaticType(&PyBaseObject_Type)
	registerStaticType(&PyType_Type)
}

const object_subclasshook_doc = "Abstract classes can override this to customize issubclass().\n\n" +
	"This is invoked early on by abc.ABCMeta.__subclasscheck__().\n" +
	"It should return True, False or NotImplemented.  If it returns\n" +
	"NotImplemented, the normal algorithm is used.  Otherwise, it\n" +
	"overrides the normal algorithm (and the outcome is cached).\n"

const object_init_subclass_doc = "This method is called when a class is subclassed.\n\n" +
	"The default implementation does nothing. It may be\n" +
	"overridden to extend subclasses.\n"

// _PyObject_LookupSpecialMethod looks the method attr up on the type of
// self. On success (1) *method is the method and *selfOrNull is self when
// the method is not bound, else NULL; 0 when there is no such method, -1
// on error. orochi: CPython passes the pair as method_and_self[2].
func _PyObject_LookupSpecialMethod(ts *ThreadState, attr *StrObject, self Value, method, selfOrNull *Value) int {
	*selfOrNull = self
	methodO := _PyType_Lookup(ts, Py_TYPE(self), attr)
	*method = methodO
	if methodO.IsNULL() {
		return 0
	}
	if _PyType_HasFeature(Py_TYPE(methodO), Py_TPFLAGS_METHOD_DESCRIPTOR) {
		// Avoid temporary PyMethodObject
		return 1
	}
	if f := Py_TYPE(methodO).TpDescrGet; f != nil {
		fn := f(ts, methodO, self, typeValue(Py_TYPE(self)))
		if fn.IsNULL() {
			return -1
		}
		*method = fn
	}
	*selfOrNull = NULL // clear self
	return 1
}

// lookupSpecialUnbound is _PyObject_LookupSpecialMethod for the places where C
// binds the method (_PyObject_LookupSpecial). Only what binding could not refuse
// is left unbound: the method of another builtin type raises there, in other
// words than its call.
func lookupSpecialUnbound(ts *ThreadState, attr *StrObject, self Value, method, selfOrNull *Value) int {
	found := _PyObject_LookupSpecialMethod(ts, attr, self, method, selfOrNull)
	if found <= 0 || selfOrNull.IsNULL() {
		return found
	}
	switch Py_TYPE(*method) {
	case &PyFunction_Type:
		return found
	case &PyMethodDescr_Type, &PyWrapperDescr_Type:
		if PyObject_TypeCheck(self, cast[PyDescrObject](method.O).dType) {
			return found
		}
	}
	if get := Py_TYPE(*method).TpDescrGet; get != nil {
		bound := get(ts, *method, self, typeValue(Py_TYPE(self)))
		if bound.IsNULL() {
			return -1
		}
		*method = bound
	}
	*selfOrNull = NULL
	return found
}

// callSpecialMethod calls what lookupSpecialUnbound found, with at most one
// argument.
func callSpecialMethod(ts *ThreadState, method, selfOrNull, arg Value) Value {
	args := []Value{selfOrNull, arg}
	if arg.IsNULL() {
		args = args[:1]
	}
	if selfOrNull.IsNULL() {
		args = args[1:]
	}
	return vectorcallStack(ts, method, args, nil)
}

// Stuff to implement __reduce_ex__ for pickle protocols >= 2.
// We fall back to helpers in copyreg for:
//   - pickle protocols < 2
//   - calculating the list of slot names (done only once per class)
//   - the __newobj__ function (which is used as a token but never called)

// import_copyreg returns the copyreg module.
func import_copyreg(ts *ThreadState) Value {
	// Try to fetch cached copy of copyreg from sys.modules first in an
	// attempt to avoid the import overhead.
	copyregModule := PyImport_GetModule(ts, _Py_ID.copyreg.value())
	if !copyregModule.IsNULL() {
		return copyregModule
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyImport_Import(ts, _Py_ID.copyreg.value())
}

// _PyType_GetSlotNames returns the names of the slots of cls and its
// bases (a list), or None.
func _PyType_GetSlotNames(ts *ThreadState, cls *TypeObject) Value {
	// Get the slot names from the cache in the class if possible.
	dict := lookup_tp_dict(ts, cls)
	var slotnames Value
	if PyDict_GetItemRef(ts, dict.value(), _Py_ID.__slotnames__.value(), &slotnames) < 0 {
		return NULL
	}
	if !slotnames.IsNULL() {
		if !Is(slotnames, Py_None) && !PyList_Check(slotnames) {
			PyErr_Format(ts, PyExc_TypeError, "%.200s.__slotnames__ should be a list or None, not %.200s",
				cls.TpName, Py_TYPE(slotnames).TpName)
			return NULL
		}
		return slotnames
	}

	// The class does not have the slot names cached yet.
	copyreg := import_copyreg(ts)
	if copyreg.IsNULL() {
		return NULL
	}

	// Use _slotnames function from the copyreg module to find the slots
	// by this class and its bases. This function will cache the result
	// in __slotnames__.
	slotnames = PyObject_CallMethodOneArg(ts, copyreg, _Py_ID._slotnames.value(), typeValue(cls))
	if slotnames.IsNULL() {
		return NULL
	}

	if !Is(slotnames, Py_None) && !PyList_Check(slotnames) {
		PyErr_SetString(ts, PyExc_TypeError, "copyreg._slotnames didn't return a list or None")
		return NULL
	}

	return slotnames
}

// pointerSize is sizeof(PyObject *).
const pointerSize = 8

// object_getstate_default is object.__getstate__(): the instance dict (or
// None) and the values of the slots. When required, an object whose state
// the dict and the slots cannot hold raises TypeError.
func object_getstate_default(ts *ThreadState, obj Value, required bool) Value {
	var state Value

	if required && Py_TYPE(obj).TpItemsize != 0 {
		PyErr_Format(ts, PyExc_TypeError, "cannot pickle %.200s objects", Py_TYPE(obj).TpName)
		return NULL
	}

	if _PyObject_IsInstanceDictEmpty(obj) {
		state = Py_None
	} else {
		state = PyObject_GenericGetDict(ts, obj, nil)
		if state.IsNULL() {
			return NULL
		}
	}

	slotnames := _PyType_GetSlotNames(ts, Py_TYPE(obj))
	if slotnames.IsNULL() {
		return NULL
	}

	if required {
		basicsize := PyBaseObject_Type.TpBasicsize
		if Py_TYPE(obj).TpDictoffset != 0 && Py_TYPE(obj).TpFlags&Py_TPFLAGS_MANAGED_DICT == 0 {
			basicsize += pointerSize
		}
		if Py_TYPE(obj).TpWeaklistoffset > 0 {
			basicsize += pointerSize
		}
		if !Is(slotnames, Py_None) {
			basicsize += pointerSize * PyList_GET_SIZE(asList(slotnames))
		}
		if Py_TYPE(obj).TpBasicsize > basicsize {
			PyErr_Format(ts, PyExc_TypeError, "cannot pickle '%.200s' object", Py_TYPE(obj).TpName)
			return NULL
		}
	}

	if !Is(slotnames, Py_None) && PyList_GET_SIZE(asList(slotnames)) > 0 {
		slots := PyDict_New()
		names := asList(slotnames)
		slotnamesSize := PyList_GET_SIZE(names)
		for i := 0; i < slotnamesSize; i++ {
			name := names.ObItem[i]
			var value Value
			if PyObject_GetOptionalAttr(ts, obj, name, &value) < 0 {
				return NULL
			}
			// It is not an error if the attribute is not present.
			if !value.IsNULL() {
				if PyDict_SetItem(ts, slots, name, value) != 0 {
					return NULL
				}
			}

			// The list is stored on the class so it may mutate while we
			// iterate over it
			if slotnamesSize != PyList_GET_SIZE(names) {
				PyErr_Format(ts, PyExc_RuntimeError, "__slotnames__ changed size during iteration")
				return NULL
			}
		}

		// If we found some slot attributes, pack them in a tuple along
		// the original attribute dictionary.
		if PyDict_GET_SIZE(asDict(slots)) > 0 {
			state = PyTuple_Pack(state, slots)
		}
	}

	return state
}

// object_getstate returns the state of obj for pickle: what its
// __getstate__ returns, passing required to object.__getstate__.
func object_getstate(ts *ThreadState, obj Value, required bool) Value {
	getstate := PyObject_GetAttr(ts, obj, _Py_ID.__getstate__.value())
	if getstate.IsNULL() {
		return NULL
	}
	if PyCFunction_Check(getstate) && Is(cast[PyCFunctionObject](getstate.O).mSelf, obj) &&
		isObjectGetstate(cast[PyCFunctionObject](getstate.O).mMl) {
		// If __getstate__ is not overridden pass the required argument.
		return object_getstate_default(ts, obj, required)
	}
	return _PyObject_CallNoArgs(ts, getstate)
}

// isObjectGetstate reports whether ml is the method def of
// object.__getstate__ (PyCFunction_GET_FUNCTION(getstate) ==
// object___getstate__).
func isObjectGetstate(ml *PyMethodDef) bool {
	return ml != nil && ml == objectMethodDef("__getstate__")
}

// objectMethodDef returns the entry named name of object's method table.
func objectMethodDef(name string) *PyMethodDef {
	for i := range PyBaseObject_Type.TpMethods {
		if PyBaseObject_Type.TpMethods[i].MlName == name {
			return &PyBaseObject_Type.TpMethods[i]
		}
	}
	return nil
}

// _PyObject_GetState returns the state of obj for pickle and copy.
func _PyObject_GetState(ts *ThreadState, obj Value) Value {
	return object_getstate(ts, obj, false)
}

// object___getstate__ is object.__getstate__(): helper for pickle.
func object___getstate__(ts *ThreadState, self Value) Value {
	return object_getstate_default(ts, self, false)
}

// _PyObject_GetNewArguments sets *args and *kwargs to the arguments of
// __new__ for copying obj: from __getnewargs_ex__ or __getnewargs__, or
// NULL when obj has neither.
func _PyObject_GetNewArguments(ts *ThreadState, obj Value, args, kwargs *Value) int {
	if args == nil || kwargs == nil {
		PyErr_BadInternalCall(ts)
		return -1
	}

	// We first attempt to fetch the arguments for __new__ by calling
	// __getnewargs_ex__ on the object.
	getnewargsEx := _PyObject_LookupSpecial(ts, obj, _Py_ID.__getnewargs_ex__)
	if !getnewargsEx.IsNULL() {
		newargs := _PyObject_CallNoArgs(ts, getnewargsEx)
		if newargs.IsNULL() {
			return -1
		}
		if !PyTuple_Check(newargs) {
			PyErr_Format(ts, PyExc_TypeError, "__getnewargs_ex__ should return a tuple, not '%.200s'",
				Py_TYPE(newargs).TpName)
			return -1
		}
		if PyTuple_GET_SIZE(asTuple(newargs)) != 2 {
			PyErr_Format(ts, PyExc_ValueError, "__getnewargs_ex__ should return a tuple of length 2, not %zd",
				PyTuple_GET_SIZE(asTuple(newargs)))
			return -1
		}
		*args = asTuple(newargs).ObItem[0]
		*kwargs = asTuple(newargs).ObItem[1]

		// XXX We should perhaps allow None to be passed here.
		if !PyTuple_Check(*args) {
			PyErr_Format(ts, PyExc_TypeError,
				"first item of the tuple returned by __getnewargs_ex__ must be a tuple, not '%.200s'",
				Py_TYPE(*args).TpName)
			*args, *kwargs = NULL, NULL
			return -1
		}
		if !PyDict_Check(*kwargs) {
			PyErr_Format(ts, PyExc_TypeError,
				"second item of the tuple returned by __getnewargs_ex__ must be a dict, not '%.200s'",
				Py_TYPE(*kwargs).TpName)
			*args, *kwargs = NULL, NULL
			return -1
		}
		return 0
	} else if PyErr_Occurred(ts) != nil {
		return -1
	}

	// The object does not have __getnewargs_ex__ so we fallback on using
	// __getnewargs__ instead.
	getnewargs := _PyObject_LookupSpecial(ts, obj, _Py_ID.__getnewargs__)
	if !getnewargs.IsNULL() {
		*args = _PyObject_CallNoArgs(ts, getnewargs)
		if args.IsNULL() {
			return -1
		}
		if !PyTuple_Check(*args) {
			PyErr_Format(ts, PyExc_TypeError, "__getnewargs__ should return a tuple, not '%.200s'",
				Py_TYPE(*args).TpName)
			*args = NULL
			return -1
		}
		*kwargs = NULL
		return 0
	} else if PyErr_Occurred(ts) != nil {
		return -1
	}

	// The object does not have __getnewargs_ex__ and __getnewargs__. This
	// may mean __new__ does not takes any arguments on this object, or
	// that the object does not implement the reduce protocol for pickling
	// or copying.
	*args = NULL
	*kwargs = NULL
	return 0
}

// _PyObject_GetItemsIter sets *listitems to an iterator over obj when it
// is a list, and *dictitems to one over its items when it is a dict (None
// otherwise).
func _PyObject_GetItemsIter(ts *ThreadState, obj Value, listitems, dictitems *Value) int {
	if listitems == nil || dictitems == nil {
		PyErr_BadInternalCall(ts)
		return -1
	}

	if !PyList_Check(obj) {
		*listitems = Py_None
	} else {
		*listitems = PyObject_GetIter(ts, obj)
		if listitems.IsNULL() {
			return -1
		}
	}

	if !PyDict_Check(obj) {
		*dictitems = Py_None
	} else {
		items := PyObject_CallMethodNoArgs(ts, obj, _Py_ID.items.value())
		if items.IsNULL() {
			*listitems = NULL
			return -1
		}
		*dictitems = PyObject_GetIter(ts, items)
		if dictitems.IsNULL() {
			*listitems = NULL
			return -1
		}
	}
	return 0
}

// reduce_newobj is the reduction of obj for pickle protocols >= 2:
// (copyreg.__newobj__, (cls, *args), state, listitems, dictitems), or
// with copyreg.__newobj_ex__ when __new__ takes keyword arguments.
func reduce_newobj(ts *ThreadState, obj Value) Value {
	var args, kwargs, newobj, newargs Value

	if Py_TYPE(obj).TpNew == nil {
		PyErr_Format(ts, PyExc_TypeError, "cannot pickle '%.200s' object", Py_TYPE(obj).TpName)
		return NULL
	}
	if _PyObject_GetNewArguments(ts, obj, &args, &kwargs) < 0 {
		return NULL
	}

	copyreg := import_copyreg(ts)
	if copyreg.IsNULL() {
		return NULL
	}
	hasargs := !args.IsNULL()
	if kwargs.IsNULL() || PyDict_GET_SIZE(asDict(kwargs)) == 0 {
		newobj = PyObject_GetAttr(ts, copyreg, _Py_ID.__newobj__.value())
		if newobj.IsNULL() {
			return NULL
		}
		n := 0
		if !args.IsNULL() {
			n = PyTuple_GET_SIZE(asTuple(args))
		}
		items := make([]Value, n+1)
		items[0] = typeValue(Py_TYPE(obj))
		for i := 0; i < n; i++ {
			items[i+1] = asTuple(args).ObItem[i]
		}
		newargs = tupleFromSlice(items).value()
	} else if !args.IsNULL() {
		newobj = PyObject_GetAttr(ts, copyreg, _Py_ID.__newobj_ex__.value())
		if newobj.IsNULL() {
			return NULL
		}
		newargs = PyTuple_Pack(typeValue(Py_TYPE(obj)), args, kwargs)
	} else {
		// args == NULL
		PyErr_BadInternalCall(ts)
		return NULL
	}

	state := object_getstate(ts, obj, !(hasargs || PyList_Check(obj) || PyDict_Check(obj)))
	if state.IsNULL() {
		return NULL
	}
	var listitems, dictitems Value
	if _PyObject_GetItemsIter(ts, obj, &listitems, &dictitems) < 0 {
		return NULL
	}

	return PyTuple_Pack(newobj, newargs, state, listitems, dictitems)
}

// _common_reduce is the reduction of self for the pickle protocol proto,
// which object.__reduce__ and object.__reduce_ex__ share.
func _common_reduce(ts *ThreadState, self Value, proto int) Value {
	if proto >= 2 {
		return reduce_newobj(ts, self)
	}

	copyreg := import_copyreg(ts)
	if copyreg.IsNULL() {
		return NULL
	}

	return PyObject_CallMethodObjArgs(ts, copyreg, _Py_ID._reduce_ex.value(), self, MakeInt(int64(proto)))
}

// object___reduce__ is object.__reduce__(): helper for pickle.
func object___reduce__(ts *ThreadState, self Value) Value {
	return _common_reduce(ts, self, 0)
}

// object___reduce_ex__ is object.__reduce_ex__(protocol): helper for
// pickle.
func object___reduce_ex__(ts *ThreadState, self, arg Value) Value {
	protocol := PyLong_AsInt(ts, arg)
	if protocol == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return object___reduce_ex___impl(ts, self, protocol)
}

func object___reduce_ex___impl(ts *ThreadState, self Value, protocol int) Value {
	var reduce Value
	if PyObject_GetOptionalAttr(ts, self, _Py_ID.__reduce__.value(), &reduce) < 0 {
		return NULL
	}
	if !reduce.IsNULL() {
		cls := typeValue(Py_TYPE(self))
		clsreduce := PyObject_GetAttr(ts, cls, _Py_ID.__reduce__.value())
		if clsreduce.IsNULL() {
			return NULL
		}

		override := !Is(clsreduce, interpObjreduce(ts))
		if override {
			return _PyObject_CallNoArgs(ts, reduce)
		}
	}

	return _common_reduce(ts, self, protocol)
}
