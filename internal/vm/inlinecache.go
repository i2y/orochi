// Per-instruction inline caches (DESIGN.md, Type version tags and inline
// caches). The caches live in a side array of each code object, indexed by
// instruction, so the bytecode encoding and marshal format do not change.
//
// A cache records the exact object type or dictionaries it resolved for,
// together with their type or mutation versions. Every hit repeats only
// the operation that the full protocol was proven to perform for that
// guarded state; any other object or version takes the full protocol and
// may replace the cache.

package vm

import (
	"math"
	"unsafe"
	"weak"

	"github.com/i2y/orochi/internal/bytecode"
)

// inlineCache is the cache entry of one instruction. owner is the exact
// attribute type (*TypeObject) for attribute caches and the globals
// (*DictObject) for global caches; shapeOrBuiltins is the instance shape or
// the builtins dict.
//
// owner, entry and value are borrowed (cacheRef): Go's collector does not
// trace them, as CPython's caches hold no reference to what they point to.
// For the kinds that a type version guards, the guard proves that the
// objects are alive whenever it holds: the type is the one of the object at
// hand, its version tags are never reused, and while the version is the
// same the dicts of its MRO still hold the values that the cache found
// there. The other kinds (global, builtin and module names, calls, and the
// attribute kinds whose guard does not prove the life of everything they
// point to) hold their objects in keep, which publishStrong fills. A shape
// is held strongly: it points to its parent shapes and attribute names,
// never to a class, and an instance of another class (after a __class__
// assignment) can still use a shape whose type has died.
//
// auxVersion is a second version for the kinds with two guards. An attribute
// entry with a shape, or for a slot, has the offset of the instExt in its
// instances there.
//
// The kind of an entry decides the operation of its instruction (siteOp): call
// syncSiteOp after a change of it.
//
// An entry has the size of a line of most data caches, half of one on some. An
// array of more than 512 bytes begins 8 bytes after a line, where Go has its
// type: what a hit reads is not in the last 8 bytes.
type inlineCache struct {
	version         uint32
	auxVersion      uint32
	shapeOrBuiltins unsafe.Pointer
	index           int32
	kind            uint8
	backoff         uint8
	backoffShift    uint8
	polymorphic     bool // more is an *attrPolyCache
	value           cacheValue
	entry           cacheRef
	owner           cacheRef
	more            unsafe.Pointer // nil, or a *cacheKeep, which begins an attrPolyCache
}

var _ [64 - unsafe.Sizeof(inlineCache{})]struct{}

// keep returns what holds the objects of c, or nil.
func (c *inlineCache) keep() *cacheKeep { return (*cacheKeep)(c.more) }

// poly returns the further entries of c, or nil.
func (c *inlineCache) poly() *attrPolyCache {
	if !c.polymorphic {
		return nil
	}
	return (*attrPolyCache)(c.more)
}

// makePolymorphic gives c room for further entries.
func (c *inlineCache) makePolymorphic() {
	p := &attrPolyCache{}
	if k := c.keep(); k != nil {
		p.keep = *k
	}
	c.more, c.polymorphic = unsafe.Pointer(p), true
}

// globalsVersion and builtinsVersion are the versions of the two dicts of a
// cacheBuiltin entry. They have 64 bits and are in the place of value, which such
// an entry does not have.
func (c *inlineCache) globalsVersion() uint64  { return c.value.n }
func (c *inlineCache) builtinsVersion() uint64 { return uint64(c.value.o) }

// cacheRef is the address of an object that a cache entry borrows, CPython's
// borrowed reference: an integer to Go's collector, so the cache keeps
// nothing alive. A guard compares it with an object at hand (is), which is
// always valid; only once the guards of the entry hold may it become a
// pointer again (pointer), when the guards prove that the object is alive
// or keep holds it. A pointer made from the address of a dead object would
// make Go's collector fail on a stack or register that holds it.
type cacheRef uintptr

// refOf is the cacheRef of p.
func refOf(p unsafe.Pointer) cacheRef { return cacheRef(uintptr(p)) }

// is reports whether r is the address of p, with no conversion of r.
func (r cacheRef) is(p unsafe.Pointer) bool { return r == cacheRef(uintptr(p)) }

// pointer converts r back to the pointer that it was made from. It reads
// the word of r as a pointer, so that the conversion is one load of the
// field, as a pointer field's is, and no uintptr becomes a pointer through
// arithmetic (which go vet and checkptr reject). Call it only once the
// guards of the cache entry have held.
func (r *cacheRef) pointer() unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(r)) }

// cacheValue is a borrowed Value: N as it is, and O as a cacheRef.
type cacheValue struct {
	n uint64
	o cacheRef
}

func cacheValueOf(v Value) cacheValue { return cacheValue{n: v.N, o: refOf(unsafe.Pointer(v.O))} }

// get is the Value; the guards of the entry must have held (cacheRef.pointer).
func (v *cacheValue) get() Value { return Value{N: v.n, O: (*Object)(v.o.pointer())} }

// is reports whether v is x (Is), with no conversion of v.
func (v *cacheValue) is(x Value) bool { return v.o.is(unsafe.Pointer(x.O)) && v.n == x.N }

func (v *cacheValue) isNULL() bool { return v.o == 0 }

// cacheKeep holds the objects of a cache entry whose guard does not prove
// their life, so that the borrowed copies in the entry stay valid. The
// frame sweep drops it with the entry for the kinds that it registers.
type cacheKeep struct {
	owner unsafe.Pointer
	entry unsafe.Pointer
	value *Object
}

// publishBorrowed sets the borrowed objects of c for a kind whose guard
// proves their life, and drops what c held before.
func (c *inlineCache) publishBorrowed(owner, entry unsafe.Pointer, value Value) {
	c.owner = refOf(owner)
	c.entry = refOf(entry)
	c.value = cacheValueOf(value)
	if k := c.keep(); k != nil {
		*k = cacheKeep{}
	}
}

// publishStrong sets the objects of c and holds them in c.keep, for a kind
// whose guard does not prove their life.
func (c *inlineCache) publishStrong(owner, entry unsafe.Pointer, value Value) {
	if c.more == nil {
		c.more = unsafe.Pointer(&cacheKeep{})
	}
	k := c.keep()
	k.owner = owner
	k.entry = entry
	k.value = value.O
	c.owner = refOf(owner)
	c.entry = refOf(entry)
	c.value = cacheValueOf(value)
}

// dropObjects clears the objects of c and what keep holds for them.
func (c *inlineCache) dropObjects() {
	c.owner = 0
	c.entry = 0
	c.value = cacheValue{}
	if k := c.keep(); k != nil {
		*k = cacheKeep{}
	}
}

// attrPolyCache holds the polymorphic attribute entries that do not fit in
// the first cache line. Four types, or shapes of a type, in total cover the
// ordinary small polymorphism of object-oriented programs (CPython's inline caches are
// polymorphic as well); a site with more types falls back to replacement
// and backoff through the first entry.
type attrPolyCache struct {
	keep    cacheKeep // of the first entry (inlineCache.more)
	entries [3]inlineCache

	// sites holds the first entry of the cache and these three for the forms
	// OpLoadAttrInstances (kind is cacheAttrInstance) and OpLoadMethods
	// (cacheAttrMethod). kind is cacheEmpty where the entries have no form.
	// See sync.
	kind  uint8
	sites [4]polySite
}

// pythonCallSimpleCacheKey identifies one filled simple-call cache without
// keeping its code object alive. The frame sweep uses these keys to drop
// the strong function reference in the cache before Go's collector runs.
type pythonCallSimpleCacheKey struct {
	code weak.Pointer[PyCodeObject]
	pc   int32
}

const (
	cacheEmpty uint8 = iota

	// The one entry of all sites of a code object past the first maxSites. It
	// never becomes another kind, as they would read each other's: what fills
	// an entry asks for cacheEmpty or attrCacheMayFill, or leaves this kind as
	// it is.
	cacheNever

	// Attribute load and method-load caches.
	cacheAttrInstance // the shape slot index of the instance
	cacheAttrClass    // an ordinary class attribute, with no instance entry
	cacheAttrNonData  // a non-data descriptor, with no instance entry
	cacheAttrData     // a data descriptor, independent of instance entries
	cacheAttrMethod   // a method descriptor, with no instance entry

	// A Python __slots__ member, at index in instExt.slots (CPython's
	// LOAD_ATTR_SLOT and STORE_ATTR_SLOT). The type version guards the
	// member descriptor that the index came from.
	cacheAttrSlot
	cacheStoreSlot

	// A property whose fget is one exact simple Python function (CPython's
	// LOAD_ATTR_PROPERTY). value is the function and entry its code
	// object. Both loops enter the function as a call does (enterProperty,
	// pushPythonInlineFrame): when its frame cannot be pushed, the generic
	// descriptor protocol runs instead.
	cacheAttrProperty

	// An ordinary attribute or method descriptor found in the MRO of a
	// class object itself (CPython's LOAD_ATTR_CLASS and
	// LOAD_ATTR_CLASS_WITH_METACLASS_CHECK). owner is the metatype,
	// version the class object's type version, and auxVersion the
	// metatype's version when the metatype is mutable or a heap type.
	cacheAttrClassObject

	// Attribute store caches.
	cacheStoreShape // replace the shape slot index
	cacheStoreAdd   // add through the cached shape transition

	// Global name caches.
	cacheGlobal  // found in globals, as a direct entry cache
	cacheBuiltin // absent from globals, found in builtins

	// A positional call of any Python function that binds each argument to a
	// parameter of its own (OpCallPySimple). The guard is a number in the code
	// of the callee (coExactArgs), and the cache holds nothing.
	cacheCallPySimple

	// A positional call of one exact Python function object whose binding
	// needs defaults, keyword-only defaults, cells or closure variables.
	// owner is a *pythonCallGeneralCache, value the function and entry its
	// code object.
	cacheCallPyGeneral

	// The same for a callee with cell variables, whose frame the driver
	// makes (the cells are allocations, which evalFast does not call).
	cacheCallPyGeneralCells

	// A CALL_KW of one exact Python function object, CPython's CALL_KW_PY,
	// whose keywords name parameters by identity. owner is a
	// *pythonCallGeneralCache whose kwnames is the instruction's tuple of
	// names and kwslots the parameter of each keyword, value the function,
	// entry its code object and index the number of arguments, self and
	// keyword values included. The instruction stays CALL_KW.
	cacheCallPyKw

	// The same for a callee with cell variables, whose frame the driver
	// makes.
	cacheCallPyKwCells

	// A CALL_KW of Python functions of one code with *args or **kwargs. owner is
	// a *kwVariadicCache, entry the code object and index the number of
	// arguments, as in cacheCallPyKw. The driver makes the frame.
	cacheCallPyKwVariadic

	// A positional call of the exact len builtin. value is the builtin.
	cacheCallLen

	// A simple-call site whose guard failed repeatedly. It stays in the
	// generic CALL instead of respecializing a polymorphic instruction.
	cacheCallPySimpleMegamorphic

	// An attribute found in the dict of an exact module. owner is the
	// module object, shapeOrBuiltins the dict keys object and entry the
	// entry itself. Reading the entry on each hit tracks replacement of
	// the value with no dict-version validation at all; structural changes
	// replace the keys object or clear the entry. value is the name, as in
	// cacheGlobal.
	cacheModuleAttr

	// A Python __getitem__ function of one exact heap type. owner is the
	// container type, version its type version, value the function and
	// entry its code object (CPython's BINARY_OP_SUBSCR_GETITEM).
	cacheGetItemPy

	// An attribute in the exact dict of an instance, at index among the
	// dict's entries (CPython's LOAD_ATTR_WITH_HINT and
	// STORE_ATTR_WITH_HINT). The type has no attribute of the name, or, for
	// a load, a non-data one that the dict shadows. Each hit checks that the
	// entry at index is still the name's.
	cacheAttrDictHint
	cacheStoreDictHint

	// A method descriptor of a type whose __dict__ pointer is a field of its
	// own (tp_dictoffset, so no shape storage), loaded for a call from an
	// instance that has no dict yet that could shadow it (CPython's
	// LOAD_ATTR_METHOD_LAZY_DICT). value is the descriptor. Each hit
	// checks that the dict is still absent (lazyDictAbsent).
	cacheAttrMethodLazyDict

	// A method descriptor (cacheAttrMethodWithDict) or an attribute that is
	// not a descriptor (cacheAttrClassWithDict) of a type whose instances
	// keep their attributes in shape storage, loaded from an instance that
	// keeps them in a real dict instead (after __dict__ access, deepcopy,
	// unpickling, or past SHARED_KEYS_MAX_SIZE), which has no entry of the
	// name. These are CPython's LOAD_ATTR_METHOD_WITH_VALUES and
	// LOAD_ATTR_NONDESCRIPTOR_WITH_VALUES: there an instance whose __dict__
	// was materialized keeps its inline values, and the guards prove that
	// it has no attribute of the name. value is the attribute. Each hit
	// checks that the instance is out of shape storage and that its dict
	// still has no entry of the name (instanceDictLacks).
	cacheAttrMethodWithDict
	cacheAttrClassWithDict

	// The adaptive calls of C functions and methods (OpCallNative), named
	// after the CPython instructions they translate. Their guards are in
	// callNativeFast. value is the callable for the identity-guarded kinds
	// (isinstance and list.append) and empty for the rest.
	cacheCallNativeListAppend    // CALL_LIST_APPEND
	cacheCallNativeIsinstance    // CALL_ISINSTANCE
	cacheCallNativeType1         // CALL_TYPE_1
	cacheCallNativeStr1          // CALL_STR_1
	cacheCallNativeTuple1        // CALL_TUPLE_1
	cacheCallNativeBuiltinO      // CALL_BUILTIN_O
	cacheCallNativeBuiltinFast   // CALL_BUILTIN_FAST
	cacheCallNativeBuiltinFastKw // CALL_BUILTIN_FAST_WITH_KEYWORDS
	cacheCallNativeBuiltinNoargs // orochi: a builtin of METH_NOARGS, which CPython does not specialize
	cacheCallNativeMethodO       // CALL_METHOD_DESCRIPTOR_O
	cacheCallNativeMethodNoargs  // CALL_METHOD_DESCRIPTOR_NOARGS
	cacheCallNativeMethodFast    // CALL_METHOD_DESCRIPTOR_FAST
	cacheCallNativeMethodFastKw  // CALL_METHOD_DESCRIPTOR_FAST_WITH_KEYWORDS

	cacheCallNativeClass // CALL_BUILTIN_CLASS
	cacheCallNativeNew   // orochi: T.__new__(cls, ...) of a T that Go code makes
	cacheCallNativeOther // orochi: what nativeOtherCallable names, by its TpCall

	// orochi: CALL_PY_AOT, a positional call of one exact Python function
	// object whose code is compiled to Go (aot.go), in an OpCallNative. value is
	// the function and entry its code object, which is part of the guard because
	// __code__ can be reassigned.
	cacheCallPyAOT

	// orochi: a positional call of any generator, coroutine or async generator
	// function (CPython's CALL_PY_EXACT_ARGS or CALL_PY_GENERAL and the
	// RETURN_GENERATOR of the callee), in an OpCallNative (callGenerator). The
	// cache holds nothing.
	cacheCallPyGen

	// A positional call of any Python function with *args or **kwargs, in an
	// OpCallNative (callVariadic). The cache holds nothing.
	cacheCallPyVariadic

	// A call of a class that makes the object and enters a Python __init__, in an
	// OpCallNative (callInit). The guard is in the class (TypeObject.init), and
	// the cache holds nothing.
	cacheCallInit

	// orochi: a call of asyncio.events.Handle._run, or of another function with
	// as many parameters as arguments at the same site, in an OpCallNative
	// (callHandle). The cache holds nothing.
	cacheCallHandle

	// What a FOR_ITER has met, which is in the instruction (iterKind), not in
	// a cache: noteForIter.
	cacheForRange
	cacheForList
	cacheForTuple
	cacheForEnumerate // with the unpacking of its items
	cacheForZip       // with the unpacking of its items
	cacheForOther     // another one, or more than one

	// The caches of GET_ITER say whether the loop fills the list that was made
	// just before (loopFillsList).
	cacheIterFillsList
	cacheIterOther

	// What _super_lookup_descr found for the class in entry and the object
	// type in owner, whose version guards it: for an instance of the type, or
	// for the type itself, as in a classmethod.
	// index is 1 for an instance when a call takes the value and the instance: the
	// value is a function, or another method that need not be bound.
	cacheSuperInstance
	cacheSuperType

	// The method descriptor that a LOAD_SPECIAL found for the type in owner.
	cacheSpecial

	// o.__class__, object's own (descrDunderClass): the class, with nothing to
	// look at but its version.
	cacheAttrDunderClass

	// cacheAttrClassObject for a classmethod, which is the value: a call gets its
	// function and the class (classMethodFunction), and a load a bound method.
	// classmethod.__init__ can give it another callable, so that is read at each hit.
	cacheAttrClassMethod
)

// attrCacheMayFill applies the backoff of an attribute cache. A polymorphic
// instruction otherwise pays for a full resolution plus a cache publication
// on every access, and an instruction whose plans fail pays for a plan on
// every access. Backing off exponentially leaves the full protocol in
// charge after repeated guard misses or failed plans, while still retrying
// occasionally enough for a site that becomes stable later.
func attrCacheMayFill(c *inlineCache) bool {
	if c.kind == cacheNever {
		return false
	}
	if c.backoff == 0 {
		return true
	}
	if c.kind == cacheEmpty {
		// Every plan so far failed (noteAttrCacheFailure).
		c.backoff--
		return false
	}
	// A partially filled polymorphic entry is still learning its types. The
	// backoff is for sites whose small polymorphic set is already full.
	// The kinds that keep only one entry have nothing to learn: a second
	// type replaces the first, so a site that alternates between types
	// would otherwise plan and publish on every access.
	if !c.polymorphic {
		if !singleEntryCacheKind(c.kind) {
			return true
		}
		c.backoff--
		return false
	}
	for i := range c.poly().entries {
		if c.poly().entries[i].kind == cacheEmpty {
			return true
		}
	}
	c.backoff--
	return false
}

// singleEntryCacheKind reports whether kind is held in the first entry of
// a cache only, never in a polymorphic one: those whose guard objects the
// frame sweep drops, the Python frames that the slow loop pushes, and the
// class-object caches, whose owner is a metatype that many classes share.
func singleEntryCacheKind(kind uint8) bool {
	return kind == cacheAttrProperty || kind == cacheAttrClassObject || kind == cacheAttrClassMethod || kind == cacheGetItemPy || kind == cacheSpecial
}

// noteAttrCacheFill remembers a publication in the backoff state. A cache
// of one of the single-entry kinds backs off further than the polymorphic
// ones: a site that sees many classes (or properties) replaces its only
// entry again and again, and each replacement is a plan, a registration for
// the frame sweep and a publication.
func noteAttrCacheFill(c *inlineCache) {
	limit := uint8(5)
	if singleEntryCacheKind(c.kind) {
		limit = 7
	}
	if c.backoffShift < limit {
		c.backoffShift++
	}
	c.backoff = 1<<c.backoffShift - 1
}

// noteAttrCacheFailure remembers a plan that left the cache empty: the
// next 2**k-1 executions of the instruction take the full protocol without
// planning, k growing with each failure, as CPython's unspecialize backs
// off with adaptive_counter_backoff after a failed specialization. The
// first publication restarts the shift for noteAttrCacheFill
// (startAttrCacheFill).
func noteAttrCacheFailure(c *inlineCache) {
	if c.backoffShift < 7 {
		c.backoffShift++
	}
	c.backoff = 1<<c.backoffShift - 1
}

// startAttrCacheFill ends the failure backoff when c is about to hold its
// first entry, so that the polymorphism backoff of noteAttrCacheFill starts
// from the beginning, as CPython's adaptive_counter_cooldown resets the
// backoff after a successful specialization.
func startAttrCacheFill(c *inlineCache) {
	if c.kind == cacheEmpty {
		c.backoffShift = 0
	}
}

// cacheOwnerIs reports whether c's owner is tp. It compares addresses and
// never converts owner to a *TypeObject: only the attribute kinds hold a
// type there, while an entry of cacheModuleAttr holds the module and the
// call kinds a function cache or nothing, and a *TypeObject made from the
// address of a smaller allocation is a pointer to memory that the
// allocation does not have (unsafe.Pointer rule 1: the result type may be
// no larger than the variable the address points to; -race's checkptr
// rejects it), and the owner of a borrowed entry may be dead. The guard
// that every attribute load runs first sees entries of any kind, so it
// compares through this.
func cacheOwnerIs(c *inlineCache, tp *TypeObject) bool { return c.owner.is(unsafe.Pointer(tp)) }
func cacheShape(c *inlineCache) *instanceShape         { return (*instanceShape)(c.shapeOrBuiltins) }

// cacheGlobalsIs reports whether the globals of a cacheGlobal or
// cacheBuiltin entry are mp.
func cacheGlobalsIs(c *inlineCache, mp *DictObject) bool { return c.owner.is(unsafe.Pointer(mp)) }
func cacheBuiltins(c *inlineCache) *DictObject {
	return (*DictObject)(c.shapeOrBuiltins)
}

// cacheDictEntry is the dict entry of a cacheGlobal, cacheBuiltin or
// cacheModuleAttr entry, which keep holds.
// orochi: an entry that has a key has a value, since no table is split and
// a deletion clears both: a hit compares the key alone.
func cacheDictEntry(c *inlineCache) *PyDictUnicodeEntry {
	return (*PyDictUnicodeEntry)(c.entry.pointer())
}

// attrCacheTypeValid reports whether c's exact-type and type-version guard
// holds for tp.
func attrCacheTypeValid(c *inlineCache, tp *TypeObject) bool {
	return cacheOwnerIs(c, tp) && tp.TpVersionTag != 0 &&
		tp.TpVersionTag == c.version
}

// descriptorClassification is CPython's DescriptorClassification of
// Python/specialize.c: what a type attribute is, for the kinds of attribute
// cache that can represent it.
type descriptorClassification uint8

const (
	descrOverriding descriptorClassification = iota
	descrMethod
	descrProperty
	descrObjectSlot
	descrOtherSlot
	descrNonOverriding
	descrBuiltinClassMethod
	descrPythonClassMethod
	descrNonDescriptor
	descrMutable
	descrAbsent
	descrDunderClass
	descrGetSetOverridden
	descrGetattributeIsPythonFunction
)

// classifyDescriptor is classify_descriptor: a mutable attribute value can
// become a descriptor without invalidating the type version of the class it
// was found on, so only immutable values classify by their current slots.
func classifyDescriptor(descr Value, hasGetattr bool) descriptorClassification {
	if descr.IsNULL() {
		return descrAbsent
	}
	descType := Py_TYPE(descr)
	if descType.TpFlags&Py_TPFLAGS_IMMUTABLETYPE == 0 {
		return descrMutable
	}
	if descType.TpDescrSet != nil {
		if descType == &PyMemberDescr_Type {
			member := cast[PyMemberDescrObject](descr.O)
			if member.dMember.ObjectSlot {
				return descrObjectSlot
			}
			return descrOtherSlot
		}
		if descType == &PyProperty_Type {
			if hasGetattr {
				return descrGetSetOverridden
			}
			return descrProperty
		}
		return descrOverriding
	}
	if descType.TpDescrGet != nil {
		if descType.TpFlags&Py_TPFLAGS_METHOD_DESCRIPTOR != 0 {
			return descrMethod
		}
		if Py_IS_TYPE(descr, &PyClassMethodDescr_Type) {
			return descrBuiltinClassMethod
		}
		if Py_IS_TYPE(descr, &PyClassMethod_Type) {
			return descrPythonClassMethod
		}
		return descrNonOverriding
	}
	return descrNonDescriptor
}

// descriptorIsClass is descriptor_is_class: object's __class__ slot wrapper.
func descriptorIsClass(ts *ThreadState, descr Value, name *StrObject) bool {
	return PyUnicode_CompareWithASCIIString(name, "__class__") == 0 &&
		Is(descr, _PyType_Lookup(ts, &PyBaseObject_Type, name))
}

// cacheablePropertyFget is the property half of LOAD_ATTR_PROPERTY: an
// exact property whose getter is an exact Python function taking the
// instance as its only positional argument. coSimpleCall is orochi's
// frame-pushing form of CPython's SIMPLE_FUNCTION test (the direct frame
// setup has no cell or closure prologue to run).
func cacheablePropertyFget(descr Value) (Value, *PyCodeObject, bool) {
	if !Py_IS_TYPE(descr, &PyProperty_Type) {
		return NULL, nil, false
	}
	fget := cast[propertyobject](descr.O).propGet
	if fget.IsNULL() || !Py_IS_TYPE(fget, &PyFunction_Type) {
		return NULL, nil, false
	}
	fn := asFunction(fget)
	if !simplePythonCallCandidate(fn, 1) {
		return NULL, nil, false
	}
	return fget, fn.funcCode, true
}

// analyzeDescriptorLoad is analyze_descriptor_load. The version is the type
// version for which the classification is valid, or 0 when it cannot be
// cached.
func analyzeDescriptorLoad(ts *ThreadState, tp *TypeObject, name *StrObject) (Value, descriptorClassification, uint32) {
	hasGetattr := false
	haveGAVersion := false
	var gaVersion uint32
	getattroSlot := tp.TpGetattro
	if isFunc(getattroSlot, PyObject_GenericGetAttr) {
		// Normal attribute lookup.
	} else if isFunc(getattroSlot, _Py_slot_tp_getattr_hook) || isFunc(getattroSlot, _Py_slot_tp_getattro) {
		getattribute, version := _PyType_LookupAndVersion(ts, tp, _Py_ID.__getattribute__)
		haveGAVersion = true
		gaVersion = version
		defaultGetattribute := _PyType_Lookup(ts, &PyBaseObject_Type, _Py_ID.__getattribute__)
		hasCustomGetattribute := !getattribute.IsNULL() && !Is(getattribute, defaultGetattribute)
		getattr := _PyType_Lookup(ts, tp, _Py_ID.__getattr__)
		hasGetattr = !getattr.IsNULL()
		if hasCustomGetattribute {
			if !hasGetattr && Py_IS_TYPE(getattribute, &PyFunction_Type) {
				return getattribute, descrGetattributeIsPythonFunction, gaVersion
			}
			return NULL, descrGetSetOverridden, gaVersion
		}
	} else {
		return NULL, descrGetSetOverridden, uint32(tp.TpVersionTag)
	}

	descr, descrVersion := _PyType_LookupAndVersion(ts, tp, name)
	version := descrVersion
	if haveGAVersion {
		version = gaVersion
	}
	if descriptorIsClass(ts, descr, name) {
		return descr, descrDunderClass, version
	}
	return descr, classifyDescriptor(descr, hasGetattr), version
}

// pythonObjectSlot returns the instExt.slots index of a Python __slots__
// member descriptor. forStore applies the checks of STORE_ATTR_SLOT.
func pythonObjectSlot(descr, obj Value, forStore bool) (int, bool) {
	if !Py_IS_TYPE(descr, &PyMemberDescr_Type) {
		return -1, false
	}
	member := cast[PyMemberDescrObject](descr.O)
	dmem := member.dMember
	if !dmem.ObjectSlot || dmem.SlotIndex < 0 || !PyObject_TypeCheck(obj, member.dType) {
		return -1, false
	}
	if !forStore && dmem.Flags&Py_AUDIT_READ != 0 {
		return -1, false
	}
	if forStore && (dmem.Flags&Py_READONLY != 0 || dmem.ReadOnly) {
		return -1, false
	}
	return dmem.SlotIndex, true
}

// slotAttrCacheHit reads a cached Python __slots__ entry. An unset slot is
// a miss, as LOAD_ATTR_SLOT's DEOPT_IF(attr_o == NULL) is, so the full
// protocol raises member_get's AttributeError.
func slotAttrCacheHit(obj Value, c *inlineCache) (Value, bool) {
	l := Py_TYPE(obj).layout
	if l == nil || l.extOffset == 0 || c.index < 0 {
		return NULL, false
	}
	slots := instExtOf(obj, l).slots
	if int(c.index) >= len(slots) || slots[c.index].IsNULL() {
		return NULL, false
	}
	return slots[c.index], true
}

// slotStoreCacheHit writes a cached Python __slots__ entry. A NULL value
// (a deletion) is a miss: member_set can raise when the slot is already
// empty, and DELETE_ATTR never takes this instruction cache in any event.
func slotStoreCacheHit(obj, value Value, c *inlineCache) bool {
	if value.IsNULL() {
		return false
	}
	l := Py_TYPE(obj).layout
	if l == nil || l.extOffset == 0 || c.index < 0 {
		return false
	}
	slots := instExtOf(obj, l).slots
	if int(c.index) >= len(slots) {
		return false
	}
	slots[c.index] = value
	return true
}

// planClassLoadAttrCache is specialize_class_load_attr: the cacheable result
// of loading name from the class object obj itself.
func planClassLoadAttrCache(ts *ThreadState, obj Value, name *StrObject) attrCachePlan {
	var plan attrCachePlan
	cls := asType(obj)
	metatype := Py_TYPE(obj)
	if !_PyType_IsReady(metatype) || !isFunc(metatype.TpGetattro, type_getattro) {
		return plan
	}
	metadescr, metaVersion := _PyType_LookupAndVersion(ts, metatype, name)
	switch classifyDescriptor(metadescr, false) {
	case descrMethod, descrNonDescriptor, descrNonOverriding, descrBuiltinClassMethod, descrPythonClassMethod, descrAbsent:
	case descrOverriding, descrOtherSlot:
		// orochi: a getset or a member of the metatype, such as __name__,
		// __dict__ and __mro__, comes before what the class has.
		if metaVersion != 0 {
			plan.kind = cacheAttrData
			plan.value = metadescr
			plan.index = -1
			plan.version = metaVersion
		}
		return plan
	default:
		return plan
	}

	descr, kind, tpVersion := analyzeDescriptorLoad(ts, cls, name)
	if tpVersion == 0 {
		return plan
	}
	// orochi: the cache borrows the metatype (inlineCache), so its version
	// also guards a heap metatype that is immutable, which can die and leave
	// its address to another type; a static one cannot.
	metaclassCheck := metatype.TpFlags&Py_TPFLAGS_IMMUTABLETYPE == 0 || metatype.TpFlags&Py_TPFLAGS_HEAPTYPE != 0
	if metaclassCheck && metaVersion == 0 {
		return plan
	}
	switch kind {
	case descrMethod, descrNonDescriptor, descrPythonClassMethod:
		plan.kind = cacheAttrClassObject
		if kind == descrPythonClassMethod {
			plan.kind = cacheAttrClassMethod
		}
		plan.value = descr
		plan.index = -1
		plan.version = tpVersion
		if metaclassCheck {
			plan.auxVersion = metaVersion
		}

	case descrMutable:
		// orochi extends CPython here, which does not specialize a value
		// of a mutable type (an enum member, a singleton kept in a class
		// attribute): such a value can become a descriptor when its type
		// gains __get__, and that changes no version of the class that
		// holds it. type_getattro asks only whether the value's type has
		// tp_descr_get, so the cache also guards the exact type of the
		// value and that type's version, which every change of its
		// __get__ (including through a base) moves. The value must be no
		// descriptor now.
		dt := Py_TYPE(descr)
		if dt.TpDescrGet != nil || dt.TpDescrSet != nil || !assign_version_tag(ts, dt) {
			return plan
		}
		plan.kind = cacheAttrClassObject
		plan.value = descr
		plan.entry = unsafe.Pointer(dt)
		plan.index = int(int32(dt.TpVersionTag))
		plan.version = tpVersion
		if metaclassCheck {
			plan.auxVersion = metaVersion
		}
	}
	return plan
}

// classMethodFunction returns the callable of a classmethod if that is a function,
// which a call can enter with the class as its first argument, or NULL.
func classMethodFunction(cm Value) Value {
	if fn := cast[classmethod](cm.O).cmCallable; fn.O != nil && fn.O.ObType == &PyFunction_Type {
		return fn
	}
	return NULL
}

// classLoadAttrCacheHit resolves an attribute found in the MRO of a class
// object. The class version guards the class MRO; the metatype version,
// when present, guards the metatype lookup that can shadow it.
func classLoadAttrCacheHit(obj Value, c *inlineCache) (Value, bool) {
	metatype := Py_TYPE(obj)
	if !cacheOwnerIs(c, metatype) || metatype.TpFlags&Py_TPFLAGS_TYPE_SUBCLASS == 0 {
		return NULL, false
	}
	// The metatype's version first: the cache borrows the metatype, and a
	// static one, which has no version here, never dies.
	if c.auxVersion != 0 && metatype.TpVersionTag != c.auxVersion {
		return NULL, false
	}
	cls := asType(obj)
	if cls.TpVersionTag == 0 || cls.TpVersionTag != c.version {
		return NULL, false
	}
	value := c.value.get()
	if c.entry != 0 {
		// The value has a mutable type (see planClassLoadAttrCache), which
		// the cache borrows: it compares the address with the value's type
		// before it reads the version.
		dt := Py_TYPE(value)
		if !c.entry.is(unsafe.Pointer(dt)) || dt.TpVersionTag != uint32(c.index) {
			return NULL, false
		}
	}
	return value, true
}

// cacheableClassAttr reports whether the class attribute value's own type
// cannot change underneath a cache. Python instances of heap types are
// deliberately excluded: adding __get__ or __set__ to their class later
// changes descriptor precedence without changing the receiver type's
// version. Static types are immutable, so functions, builtin descriptors
// and the ordinary immutable values of class dicts are safe to cache.
func cacheableClassAttr(v Value) bool {
	return v.IsNULL() || Py_TYPE(v).TpFlags&Py_TPFLAGS_IMMUTABLETYPE != 0
}

// attrCacheShape returns the shape storage of obj when it still is the
// shape the cache resolved for.
func attrCacheShape(c *inlineCache, obj Value) (*instExt, bool) {
	// A nil shape means that the exact type gives its instances no attribute
	// dict at all (str, list and most other built-in instances), so no
	// instance entry can shadow the cached class attribute.
	if cacheShape(c) == nil {
		return nil, true
	}
	ext, ok := instanceShapeStorage(obj)
	if !ok || ext.shape != cacheShape(c) {
		return nil, false
	}
	return ext, true
}

// dictEntryForStr returns the entry of the exact str key in mp, when mp
// still has a Unicode table and the key is present.
func dictEntryForStr(ts *ThreadState, mp *DictObject, key Value) (*PyDictUnicodeEntry, bool) {
	if !DK_IS_UNICODE(mp.maKeys) || !PyUnicode_CheckExact(key) {
		return nil, false
	}
	var value Value
	ix := _Py_dict_lookup(ts, mp, key, unicode_get_hash(key), &value)
	if ix < 0 || value.IsNULL() {
		return nil, false
	}
	return &DK_UNICODE_ENTRIES(mp.maKeys)[ix], true
}

// dictEntryCacheHit reads a cached dict entry for key. valid is false when
// the keys object or the entry no longer represents key.
func dictEntryCacheHit(mp *DictObject, keys unsafe.Pointer, entry *PyDictUnicodeEntry, key Value) (Value, bool) {
	if mp == nil || unsafe.Pointer(mp.maKeys) != keys {
		return NULL, false
	}
	if entry == nil || entry.meValue.IsNULL() {
		return NULL, false
	}
	if entry.meKey != key.O {
		return NULL, false
	}
	return entry.meValue, true
}

// instanceDictHintEntry returns the entry at index of the dict of obj when
// it holds the attribute name, as the guards of CPython's
// LOAD_ATTR_WITH_HINT check it; otherwise nil. l is the layout of obj's
// type, which the cache's type guard has checked: a cacheAttrDictHint or
// cacheStoreDictHint is only made for a type whose instances have a dict
// pointer (so l is not nil, and obj is not an int or float held in a
// Value). It is small enough to inline into evalFast.
func instanceDictHintEntry(obj Value, l *layout, index int32, name Value) *PyDictUnicodeEntry {
	if l.dictOffset == 0 {
		return nil
	}
	if mp := *(**DictObject)(unsafe.Add(unsafe.Pointer(obj.O), l.dictOffset)); mp != nil {
		if dk := mp.maKeys; dk.dkKind != DICT_KEYS_GENERAL && uint(index) < uint(dk.dkNentries) {
			if ep := unicodeEntryAt(dk.dkEntries, int(index)); ep.meKey == name.O && !ep.meValue.IsNULL() {
				return ep
			}
		}
	}
	return nil
}

// instanceDictHintStoreEntry is instanceDictHintEntry for a store: nil
// also when the instance dict is the dict of a type (an instance's __dict__
// may be assigned any dict), which changes through insertdict
// (typeDictWrite).
func instanceDictHintStoreEntry(obj Value, l *layout, index int32, name Value) *PyDictUnicodeEntry {
	if l.dictOffset == 0 {
		return nil
	}
	if mp := *(**DictObject)(unsafe.Add(unsafe.Pointer(obj.O), l.dictOffset)); mp != nil && mp.maOwner == nil {
		if dk := mp.maKeys; dk.dkKind != DICT_KEYS_GENERAL && uint(index) < uint(dk.dkNentries) {
			if ep := unicodeEntryAt(dk.dkEntries, int(index)); ep.meKey == name.O && !ep.meValue.IsNULL() {
				return ep
			}
		}
	}
	return nil
}

// instanceDictHint returns the index of the attribute name among the
// entries of the exact dict of obj, for a cacheAttrDictHint or
// cacheStoreDictHint (specialize_dict_access_hint); otherwise -1.
func instanceDictHint(ts *ThreadState, obj Value, name *StrObject) int {
	dictptr := _PyObject_GetDictPtr(obj)
	if dictptr == nil {
		return -1
	}
	mp := *dictptr
	if mp == nil || !PyDict_CheckExact(mp.value()) || !DK_IS_UNICODE(mp.maKeys) {
		return -1
	}
	var value Value
	ix := _Py_dict_lookup(ts, mp, name.value(), unicode_get_hash(name.value()), &value)
	if ix < 0 || ix > math.MaxInt32 || value.IsNULL() {
		return -1
	}
	return int(ix)
}

// instanceDictLacks reports whether obj, an instance of a type whose
// instances keep their attributes in shape storage (l is its layout, which
// the cache's type guard has checked), keeps them in a real dict instead,
// and whether that dict has no entry of name, for a cacheAttrMethodWithDict
// or cacheAttrClassWithDict. An instance with no dict has no attribute. A
// table whose keys are not all exact strs is the full protocol's.
func instanceDictLacks(obj Value, l *layout, name *StrObject) bool {
	ext := instExtOf(obj, l)
	if ext.shape != nil {
		return false
	}
	mp := ext.dict
	if mp == nil {
		return true
	}
	if mp.maKeys.dkKind != DICT_KEYS_UNICODE {
		return false
	}
	return unicodekeys_lookup_unicode(mp.maKeys, name.value(), unicodeHash(name)) == DKIX_EMPTY
}

// moduleAttrCacheHit resolves an exact module attribute entry.
// builtinEntryCacheHit reads the cached builtins entry after the caller has
// validated the globals and builtins mutation versions. Reading the entry on
// every hit is essential: replacing an existing builtin's value does not
// change the key-set version, while inserting or deleting a name does.
func builtinEntryCacheHit(entry *PyDictUnicodeEntry, name Value) (Value, bool) {
	if entry == nil || entry.meValue.IsNULL() || entry.meKey != name.O {
		return NULL, false
	}
	return entry.meValue, true
}

func moduleAttrCacheHit(obj Value, c *inlineCache, name *StrObject) (Value, bool) {
	if !PyModule_CheckExact(obj) || !c.owner.is(unsafe.Pointer(obj.O)) {
		return NULL, false
	}
	return dictEntryCacheHit(asModule(obj).mdDict, c.shapeOrBuiltins, cacheDictEntry(c), name.value())
}

// loadAttrCacheHit resolves obj.name through c. ok is false when a guard
// does not hold; otherwise value is the result (NULL with an exception
// when a descriptor raised).
func loadAttrCacheHit(ts *ThreadState, obj Value, c *inlineCache, name *StrObject) (value Value, ok bool) {
	if c.kind == cacheModuleAttr {
		return moduleAttrCacheHit(obj, c, name)
	}
	if !attrCacheTypeValid(c, Py_TYPE(obj)) {
		if c.kind == cacheAttrClassObject {
			return classLoadAttrCacheHit(obj, c)
		}
		if c.kind == cacheAttrClassMethod {
			if v, ok := classLoadAttrCacheHit(obj, c); ok {
				return PyMethod_New(ts, cast[classmethod](v.O).cmCallable, obj), true
			}
		}
		return NULL, false
	}
	switch c.kind {
	case cacheAttrInstance:
		ext, ok := attrCacheShape(c, obj)
		if !ok || c.index < 0 || int(c.index) >= len(ext.shapeValues) {
			return NULL, false
		}
		return ext.shapeValues[c.index], true

	case cacheAttrClass:
		if _, ok := attrCacheShape(c, obj); !ok {
			return NULL, false
		}
		return c.value.get(), true

	case cacheAttrNonData, cacheAttrMethod:
		if _, ok := attrCacheShape(c, obj); !ok {
			return NULL, false
		}
		f := Py_TYPE(c.value.get()).TpDescrGet
		if f == nil {
			return NULL, false
		}
		return f(ts, c.value.get(), obj, typeValue(Py_TYPE(obj))), true

	case cacheAttrData:
		f := Py_TYPE(c.value.get()).TpDescrGet
		if f == nil {
			return NULL, false
		}
		return f(ts, c.value.get(), obj, typeValue(Py_TYPE(obj))), true

	case cacheAttrDictHint:
		if ep := instanceDictHintEntry(obj, Py_TYPE(obj).layout, c.index, name.value()); ep != nil {
			return ep.meValue, true
		}

	case cacheAttrClassWithDict:
		if instanceDictLacks(obj, Py_TYPE(obj).layout, name) {
			return c.value.get(), true
		}

	case cacheAttrMethodWithDict:
		if instanceDictLacks(obj, Py_TYPE(obj).layout, name) {
			f := Py_TYPE(c.value.get()).TpDescrGet
			if f == nil {
				return NULL, false
			}
			return f(ts, c.value.get(), obj, typeValue(Py_TYPE(obj))), true
		}

	default:
		return loadAttrCacheHitSpecial(obj, c)
	}
	return NULL, false
}

// loadAttrCacheHitSpecial is loadAttrCacheHit for the kinds of the class,
// slot and module caches, kept out of its switch: the descriptor kinds
// above are the hot ones.
func loadAttrCacheHitSpecial(obj Value, c *inlineCache) (Value, bool) {
	switch c.kind {
	case cacheAttrClassObject:
		// A class loading from itself, whose metatype it is.
		return classLoadAttrCacheHit(obj, c)
	case cacheAttrSlot:
		return slotAttrCacheHit(obj, c)
	case cacheAttrDunderClass:
		return typeValue(Py_TYPE(obj)), true
	}
	return NULL, false
}

// attrCachePlan is the cacheable result of the descriptor and instance
// lookup, before the full attribute protocol runs once.
type attrCachePlan struct {
	shape      *instanceShape
	value      Value
	entry      unsafe.Pointer
	index      int
	kind       uint8
	version    uint32
	auxVersion uint32
}

// planAttrCache resolves what the generic attribute protocol will do for
// obj.name when that resolution can be guarded exactly. It does not run
// the descriptor or return the attribute.
func planAttrCache(ts *ThreadState, obj Value, name *StrObject, forMethod bool) attrCachePlan {
	if PyType_Check(obj) && PyUnicode_CheckExact(name.value()) {
		return planClassLoadAttrCache(ts, obj, name)
	}
	return planInstanceAttrCache(ts, obj, name, forMethod)
}

// missedProperty returns the function of the property name of tp when a frame of
// it can be run as for cacheAttrProperty, or nil. An instruction that met
// properties and now meets many types asks for it, which has only one entry.
func missedProperty(ts *ThreadState, tp *TypeObject, name *StrObject) *PyFunctionObject {
	if !_PyType_IsReady(tp) || !isFunc(tp.TpGetattro, PyObject_GenericGetAttr) || !PyUnicode_CheckExact(name.value()) {
		return nil
	}
	descr := _PyType_Lookup(ts, tp, name)
	if descr.IsNULL() {
		return nil
	}
	fget, _, ok := cacheablePropertyFget(descr)
	if !ok {
		return nil
	}
	return asFunction(fget)
}

// onlyGetattrHook reports whether the attributes of the instances of tp are those
// of PyObject_GenericGetAttr, and a __getattr__ in Python is called only for one
// that is not there (the default __getattribute__ in analyze_descriptor_load). The
// version of tp guards the answer: both names are looked up in its MRO.
func onlyGetattrHook(ts *ThreadState, tp *TypeObject) bool {
	if !isFunc(tp.TpGetattro, _Py_slot_tp_getattr_hook) || _PyType_Lookup(ts, tp, _Py_ID.__getattr__).IsNULL() {
		return false
	}
	getattribute := _PyType_Lookup(ts, tp, _Py_ID.__getattribute__)
	return !getattribute.IsNULL() && Is(getattribute, _PyType_Lookup(ts, &PyBaseObject_Type, _Py_ID.__getattribute__))
}

// planInstanceAttrCache is planAttrCache for an object that is not a class.
//
// The plan is for the version that the type has before its lookups, as CPython's
// specialization records it. A lookup can run the __eq__ of a key in the dict of a
// base, which can modify the type or give the object another one: there is no plan
// then, as it would hold what the type had before. The full protocol runs
// afterwards, and a property's getter can modify the type as well: the version when
// the plan is published can be another one.
func planInstanceAttrCache(ts *ThreadState, obj Value, name *StrObject, forMethod bool) attrCachePlan {
	tp := Py_TYPE(obj)
	if !_PyType_IsReady(tp) || !PyUnicode_CheckExact(name.value()) {
		return attrCachePlan{}
	}
	hook := false
	if !isFunc(tp.TpGetattro, PyObject_GenericGetAttr) && !(isFunc(tp.TpGetattro, contextGetAttr) && !contextOwnAttr(name)) {
		if hook = isFunc(tp.TpGetattro, _Py_slot_tp_getattr_hook); !hook {
			return attrCachePlan{}
		}
	}
	if !assign_version_tag(ts, tp) {
		return attrCachePlan{}
	}
	version := tp.TpVersionTag
	if hook && !onlyGetattrHook(ts, tp) {
		return attrCachePlan{}
	}
	plan := planAttrOfType(ts, tp, obj, name, forMethod, hook)
	if tp.TpVersionTag != version || Py_TYPE(obj) != tp {
		return attrCachePlan{}
	}
	plan.version = version
	return plan
}

// planAttrOfType is planInstanceAttrCache for obj of the type tp, without the
// version. hook reports whether tp has a __getattr__ (onlyGetattrHook).
func planAttrOfType(ts *ThreadState, tp *TypeObject, obj Value, name *StrObject, forMethod, hook bool) attrCachePlan {
	var plan attrCachePlan
	descr := _PyType_Lookup(ts, tp, name)
	behind := false // what descr gives is not cached, only that it is behind an attribute of the instance
	if hook && !descr.IsNULL() && Py_TYPE(descr).TpDescrGet != nil && !_PyType_HasFeature(Py_TYPE(descr), Py_TPFLAGS_METHOD_DESCRIPTOR) {
		// GETSET_OVERRIDDEN: what the descriptor raises can be an
		// AttributeError, for which __getattr__ is called. The slot of an
		// instance is read without it; an unset one is no hit.
		if PyDescr_IsData(descr) {
			if _, ok := pythonObjectSlot(descr, obj, false); !ok {
				return plan
			}
		} else {
			behind = true
		}
	}
	if !descr.IsNULL() {
		if PyDescr_IsData(descr) {
			if !cacheableClassAttr(descr) {
				return plan
			}
			if descriptorIsClass(ts, descr, name) {
				plan.kind = cacheAttrDunderClass
				plan.index = -1
				return plan
			}
			if !forMethod {
				if fget, fcode, ok := cacheablePropertyFget(descr); ok {
					plan.kind = cacheAttrProperty
					plan.value = fget
					plan.entry = unsafe.Pointer(fcode)
					plan.index = -1
					return plan
				}
			}
			if index, ok := pythonObjectSlot(descr, obj, false); ok {
				plan.kind = cacheAttrSlot
				plan.index = index
				return plan
			}
			plan.kind = cacheAttrData
			plan.value = descr
			plan.index = -1
			return plan
		}
		if !cacheableClassAttr(descr) {
			if !assumePlainValue(ts, tp, descr) {
				return plan
			}
		}
	}

	var shape *instanceShape
	if ext, ok := instanceShapeStorage(obj); ok {
		if _, index, found := shapeLookupSlot(ext, name); found {
			plan.kind = cacheAttrInstance
			plan.shape = ext.shape
			plan.index = index
			return plan
		}
		shape = ext.shape
	} else if dictptr := _PyObject_GetDictPtr(obj); dictptr != nil {
		// A method of a type whose dict pointer is a field of its own, on
		// an instance with no dict yet (specialize_attr_loadclassattr's
		// LOAD_ATTR_METHOD_LAZY_DICT): without shape storage, no dict means
		// no instance attribute at all.
		if forMethod && *dictptr == nil && !layoutHasManagedExtDict(tp.layout) &&
			!descr.IsNULL() && _PyType_HasFeature(Py_TYPE(descr), Py_TPFLAGS_METHOD_DESCRIPTOR) {
			plan.kind = cacheAttrMethodLazyDict
			plan.value = descr
			plan.index = -1
			return plan
		}
		// An instance dict can shadow the class attribute later even when it
		// is empty now. Only a type with no dict pointer at all proves the
		// absence of a shadowing entry. An attribute that the dict holds
		// is found by its index there (specialize_dict_access_hint).
		if index := instanceDictHint(ts, obj, name); index >= 0 {
			plan.kind = cacheAttrDictHint
			plan.index = index
			return plan
		}
		// An instance of a class whose instances keep their attributes in
		// shape storage, with a real dict that has no entry of the name: the
		// method or the non-descriptor of the type is the attribute, as
		// specialize_attr_loadclassattr's LOAD_ATTR_METHOD_WITH_VALUES and
		// LOAD_ATTR_NONDESCRIPTOR_WITH_VALUES resolve it.
		if !descr.IsNULL() && layoutHasManagedExtDict(tp.layout) && instanceDictLacks(obj, tp.layout, name) {
			switch {
			case _PyType_HasFeature(Py_TYPE(descr), Py_TPFLAGS_METHOD_DESCRIPTOR):
				plan.kind = cacheAttrMethodWithDict
			case Py_TYPE(descr).TpDescrGet == nil:
				plan.kind = cacheAttrClassWithDict
			default:
				return plan
			}
			plan.value = descr
			plan.index = -1
		}
		return plan
	}
	if descr.IsNULL() || behind {
		return plan
	}
	plan.shape = shape
	plan.value = descr
	plan.index = -1
	switch {
	case _PyType_HasFeature(Py_TYPE(descr), Py_TPFLAGS_METHOD_DESCRIPTOR):
		plan.kind = cacheAttrMethod
	case Py_TYPE(descr).TpDescrGet != nil:
		plan.kind = cacheAttrNonData
	default:
		plan.kind = cacheAttrClass
	}
	return plan
}

// fillAttrCache publishes plan in c. kind is written last: the cache is
// per instruction and execution is under the GIL, but this keeps the entry
// coherent by construction.
func fillAttrCache(c *inlineCache, tp *TypeObject, plan attrCachePlan) {
	if plan.kind == cacheEmpty {
		return
	}
	startAttrCacheFill(c)
	if plan.kind == cacheAttrProperty {
		// The guard proves the life of the type and of the property, but
		// not of the getter and its code: property.__init__ can replace
		// the getter of the property in place. The frame sweep drops the
		// entry (fillAttrCacheForSite).
		c.publishStrong(unsafe.Pointer(tp), plan.entry, plan.value)
	} else {
		// tp is the exact type of the object at hand, and its version, never
		// reused, guards every hit; while the version holds, the dicts of
		// tp's MRO hold plan.value, which _PyType_Lookup found there (any
		// change of them, a base's included, resets the version: see
		// type_modified_unlocked). For a cacheAttrClassObject, tp is the
		// metatype, the class version guards the value and plan.entry, the
		// type of the value, is compared before it is read
		// (classLoadAttrCacheHit).
		c.publishBorrowed(unsafe.Pointer(tp), plan.entry, plan.value)
	}
	c.shapeOrBuiltins = unsafe.Pointer(plan.shape)
	c.version = plan.version // not that of tp now, which can be a later one
	c.auxVersion = plan.auxVersion
	if plan.shape != nil || plan.kind == cacheAttrSlot || plan.kind == cacheStoreSlot {
		// The version guards the type, and so its layout, which it was made
		// with.
		c.auxVersion = uint32(tp.layout.extOffset)
	}
	c.index = int32(plan.index)
	c.kind = plan.kind
}

// attrCacheReplaces reports whether plan, for tp, takes the place of c: an entry
// of the same type that has become stale, or that is of the same kind and for
// the same shape. Two shapes of one type have an entry each: the instances of a
// class whose constructor sets an attribute only sometimes, or in another
// order, have several. So have a store that adds an attribute and one that
// replaces it.
func attrCacheReplaces(c *inlineCache, tp *TypeObject, plan attrCachePlan) bool {
	return cacheOwnerIs(c, tp) && (c.version != tp.TpVersionTag || c.kind == plan.kind && cacheShape(c) == plan.shape)
}

// fillAttrCachePolymorphic publishes plan in the entry of c that it replaces
// (attrCacheReplaces), or in a free polymorphic slot, to which the first entry
// moves unless one form of the instruction reads both. The first entry is
// overwritten when the small polymorphic set is full, preserving the old
// single-entry replacement behavior as the megamorphic fallback.
func fillAttrCachePolymorphic(c *inlineCache, tp *TypeObject, plan attrCachePlan) {
	if plan.kind == cacheEmpty {
		return
	}
	if c.kind == cacheEmpty || c.kind == cacheModuleAttr || attrCacheReplaces(c, tp, plan) {
		fillAttrCache(c, tp, plan)
		return
	}
	if !c.polymorphic {
		c.makePolymorphic()
	}
	free := -1
	for i := range c.poly().entries {
		e := &c.poly().entries[i]
		if e.kind == cacheEmpty {
			if free < 0 {
				free = i
			}
			continue
		}
		if attrCacheReplaces(e, tp, plan) {
			fillAttrCache(e, tp, plan)
			return
		}
	}
	if free >= 0 {
		e := &c.poly().entries[free]
		oneForm := c.kind == plan.kind && (c.kind == cacheAttrInstance || c.kind == cacheAttrMethod) // attrPolyCache.sync
		if !oneForm && !singleEntryCacheKind(c.kind) {
			// The first entry decides the form of the instruction (siteOp), and
			// what comes later at a site is what stays there, more often than what
			// it began with.
			more, polymorphic := e.more, e.polymorphic
			*e = *c
			e.more, e.polymorphic = more, polymorphic
			e = c
		}
		fillAttrCache(e, tp, plan)
		return
	}
	fillAttrCache(c, tp, plan)
}

// fillAttrCacheForSite publishes plan for the instruction of ownerCode at
// pc. A property cache, which holds its getter (fillAttrCache), is kept in
// the first entry, where python_sweep_thread_frames can drop it, so that
// the cache keeps nothing alive across gc.collect(). A class-object cache
// is kept there too: its owner is the metatype, which many classes share.
func fillAttrCacheForSite(ts *ThreadState, c *inlineCache, tp *TypeObject, plan attrCachePlan, ownerCode *PyCodeObject, pc int) {
	if plan.kind == cacheAttrProperty || plan.kind == cacheAttrClassObject || plan.kind == cacheAttrClassMethod {
		fillAttrCache(c, tp, plan)
		if plan.kind == cacheAttrProperty {
			registerPythonFunctionCache(ts, ownerCode, pc)
		}
		return
	}
	fillAttrCachePolymorphic(c, tp, plan)
}

// attrCacheFull reports whether c has no room for another type. What no entry took
// in evalFast is then looked for in the table of the interpreter (attrTable), which
// is less work than to compare every entry a second time. The entries of
// singleEntryCacheKind and of a module are not in the table.
func attrCacheFull(c *inlineCache) bool {
	if !c.polymorphic || c.poly().entries[len(c.poly().entries)-1].kind == cacheEmpty {
		return false
	}
	return c.kind != cacheModuleAttr && !singleEntryCacheKind(c.kind)
}

// loadAttrCacheHitPolymorphic tries c and then its polymorphic entries.
func loadAttrCacheHitPolymorphic(ts *ThreadState, obj Value, c *inlineCache, name *StrObject) (Value, bool) {
	if value, ok := loadAttrCacheHit(ts, obj, c, name); ok {
		return value, true
	}
	if !c.polymorphic {
		return NULL, false
	}
	for i := range c.poly().entries {
		if value, ok := loadAttrCacheHit(ts, obj, &c.poly().entries[i], name); ok {
			return value, true
		}
	}
	return NULL, false
}

// loadMethodCacheHitPolymorphic tries c and then its polymorphic entries.
func loadMethodCacheHitPolymorphic(ts *ThreadState, obj Value, name *StrObject, c *inlineCache, method *Value) (int, bool) {
	if isMeth, ok := loadMethodCacheHit(ts, obj, name, c, method); ok {
		return isMeth, true
	}
	if !c.polymorphic {
		return 0, false
	}
	for i := range c.poly().entries {
		if isMeth, ok := loadMethodCacheHit(ts, obj, name, &c.poly().entries[i], method); ok {
			return isMeth, true
		}
	}
	return 0, false
}

// storeAttrCacheHitPolymorphic tries c and then its polymorphic entries.
func storeAttrCacheHitPolymorphic(obj, value Value, c *inlineCache, name *StrObject) bool {
	if storeAttrCacheHit(obj, value, c, name) {
		return true
	}
	if !c.polymorphic {
		return false
	}
	for i := range c.poly().entries {
		if storeAttrCacheHit(obj, value, &c.poly().entries[i], name) {
			return true
		}
	}
	return false
}

// fillModuleAttrCache publishes a positive module-dict entry. The lookup
// must already have succeeded; finding the entry here also proves that the
// result came from the module dict rather than from module type or
// module.__getattr__.
func fillModuleAttrCache(ts *ThreadState, obj Value, name *StrObject, c *inlineCache) bool {
	if !PyModule_CheckExact(obj) {
		return false
	}
	dict := asModule(obj).mdDict
	entry, ok := dictEntryForStr(ts, dict, name.value())
	if !ok {
		return false
	}
	if PyLazyImport_CheckExact(entry.meValue) {
		// CPython's SPEC_FAIL_ATTR_MODULE_LAZY_VALUE: no cache holds a
		// lazy value. Reification has replaced it in every writable exact
		// module dict before the fill; a read-only namespace can still
		// hold it.
		return false
	}
	dictWatchLazy(dict)
	startAttrCacheFill(c)
	c.publishStrong(unsafe.Pointer(obj.O), unsafe.Pointer(entry), name.value())
	c.shapeOrBuiltins = unsafe.Pointer(dict.maKeys)
	c.version = 0
	c.auxVersion = 0
	c.index = 0
	c.kind = cacheModuleAttr
	return true
}

// loadAttrWithCache is PyObject_GetAttr guarded by the instruction cache.
func loadAttrWithCache(ts *ThreadState, obj Value, name *StrObject, c *inlineCache, ownerCode *PyCodeObject, pc int) Value {
	if !attrCacheFull(c) {
		if value, ok := loadAttrCacheHitPolymorphic(ts, obj, c, name); ok {
			return value
		}
	}
	return loadAttrCacheMiss(ts, obj, name, c, ownerCode, pc)
}

// loadAttrCacheMiss is loadAttrWithCache once no entry has hit: it plans,
// runs the full protocol and publishes the plan. It is a function of its
// own so that a hit does not pay for the frame of the plan.
func loadAttrCacheMiss(ts *ThreadState, obj Value, name *StrObject, c *inlineCache, ownerCode *PyCodeObject, pc int) Value {
	if !attrCacheMayFill(c) {
		if c.kind == cacheEmpty {
			// What the last plan could not do for the instruction, the
			// table, which has the same plans, does not either.
			return PyObject_GetAttr(ts, obj, name.value())
		}
		return loadAttrByTable(ts, obj, name)
	}
	plan := planAttrCache(ts, obj, name, false)
	value := PyObject_GetAttr(ts, obj, name.value())
	if !value.IsNULL() {
		if fillModuleAttrCache(ts, obj, name, c) {
			registerPythonFunctionCache(ts, ownerCode, pc)
		} else {
			fillAttrCacheForSite(ts, c, Py_TYPE(obj), plan, ownerCode, pc)
		}
		if c.kind != cacheEmpty {
			noteAttrCacheFill(c)
		}
	}
	if c.kind == cacheEmpty {
		noteAttrCacheFailure(c)
	}
	syncSiteOp(ownerCode, pc)
	return value
}

// lazyDictAbsent reports whether obj, of a type with layout l whose
// __dict__ pointer is a field of its own, has no dict yet (CPython's
// _CHECK_ATTR_METHOD_LAZY_DICT). The cache's type guard has checked the
// type.
func lazyDictAbsent(obj Value, l *layout) bool {
	return l != nil && l.dictOffset != 0 &&
		*(**DictObject)(unsafe.Add(unsafe.Pointer(obj.O), l.dictOffset)) == nil
}

// loadMethodCacheHit resolves a method load through c. The result protocol
// is _PyObject_GetMethod's: 1 means the unbound method and owner pair.
func loadMethodCacheHit(ts *ThreadState, obj Value, name *StrObject, c *inlineCache, method *Value) (isMeth int, ok bool) {
	if c.kind == cacheModuleAttr {
		v, hit := moduleAttrCacheHit(obj, c, name)
		if !hit {
			return 0, false
		}
		*method = v
		return 0, true
	}
	if !attrCacheTypeValid(c, Py_TYPE(obj)) {
		if c.kind == cacheAttrClassObject {
			v, hit := classLoadAttrCacheHit(obj, c)
			if !hit {
				return 0, false
			}
			*method = v
			return 0, true
		}
		if c.kind == cacheAttrClassMethod {
			if v, hit := classLoadAttrCacheHit(obj, c); hit {
				if fn := classMethodFunction(v); !fn.IsNULL() {
					*method = fn
					return 1, true
				}
				*method = PyMethod_New(ts, cast[classmethod](v.O).cmCallable, obj)
				return 0, true
			}
		}
		return 0, false
	}
	switch c.kind {
	case cacheAttrInstance:
		ext, ok := attrCacheShape(c, obj)
		if !ok || c.index < 0 || int(c.index) >= len(ext.shapeValues) {
			return 0, false
		}
		*method = ext.shapeValues[c.index]
		return 0, true

	case cacheAttrClass:
		if _, ok := attrCacheShape(c, obj); !ok {
			return 0, false
		}
		*method = c.value.get()
		return 0, true

	case cacheAttrMethod:
		if _, ok := attrCacheShape(c, obj); !ok {
			return 0, false
		}
		*method = c.value.get()
		return 1, true

	case cacheAttrNonData:
		if _, ok := attrCacheShape(c, obj); !ok {
			return 0, false
		}
		f := Py_TYPE(c.value.get()).TpDescrGet
		if f == nil {
			return 0, false
		}
		*method = f(ts, c.value.get(), obj, typeValue(Py_TYPE(obj)))
		return 0, true

	case cacheAttrData:
		f := Py_TYPE(c.value.get()).TpDescrGet
		if f == nil {
			return 0, false
		}
		*method = f(ts, c.value.get(), obj, typeValue(Py_TYPE(obj)))
		return 0, true

	case cacheAttrDictHint:
		if ep := instanceDictHintEntry(obj, Py_TYPE(obj).layout, c.index, name.value()); ep != nil {
			*method = ep.meValue
			return 0, true
		}

	case cacheAttrMethodLazyDict:
		if lazyDictAbsent(obj, Py_TYPE(obj).layout) {
			*method = c.value.get()
			return 1, true
		}

	case cacheAttrMethodWithDict:
		if instanceDictLacks(obj, Py_TYPE(obj).layout, name) {
			*method = c.value.get()
			return 1, true
		}

	case cacheAttrClassWithDict:
		if instanceDictLacks(obj, Py_TYPE(obj).layout, name) {
			*method = c.value.get()
			return 0, true
		}

	default:
		if v, hit := loadAttrCacheHitSpecial(obj, c); hit {
			*method = v
			return 0, true
		}
	}
	return 0, false
}

// loadMethodWithCache is _PyObject_GetMethod guarded by the instruction
// cache.
func loadMethodWithCache(ts *ThreadState, obj Value, name *StrObject, c *inlineCache, method *Value, ownerCode *PyCodeObject, pc int) int {
	if !attrCacheFull(c) {
		if isMeth, ok := loadMethodCacheHitPolymorphic(ts, obj, name, c, method); ok {
			return isMeth
		}
	}
	return loadMethodCacheMiss(ts, obj, name, c, method, ownerCode, pc)
}

// loadMethodCacheMiss is loadMethodWithCache once no entry has hit.
func loadMethodCacheMiss(ts *ThreadState, obj Value, name *StrObject, c *inlineCache, method *Value, ownerCode *PyCodeObject, pc int) int {
	if !attrCacheMayFill(c) {
		if c.kind == cacheEmpty {
			return _PyObject_GetMethod(ts, obj, name, method)
		}
		return loadMethodByTable(ts, obj, name, method)
	}
	plan := planAttrCache(ts, obj, name, true)
	isMeth := _PyObject_GetMethod(ts, obj, name, method)
	if !method.IsNULL() {
		if fillModuleAttrCache(ts, obj, name, c) {
			registerPythonFunctionCache(ts, ownerCode, pc)
		} else {
			fillAttrCacheForSite(ts, c, Py_TYPE(obj), plan, ownerCode, pc)
		}
		if c.kind != cacheEmpty {
			noteAttrCacheFill(c)
		}
	}
	if c.kind == cacheEmpty {
		noteAttrCacheFailure(c)
	}
	syncSiteOp(ownerCode, pc)
	return isMeth
}

// storeAttrCacheHit performs a cached shape store. ok is false when a
// guard does not hold.
func storeAttrCacheHit(obj Value, value Value, c *inlineCache, name *StrObject) (ok bool) {
	if !attrCacheTypeValid(c, Py_TYPE(obj)) {
		return false
	}
	tp := Py_TYPE(obj)
	if !isFunc(tp.TpSetattro, PyObject_GenericSetAttr) {
		return false
	}
	if c.kind == cacheStoreSlot {
		return slotStoreCacheHit(obj, value, c)
	}
	if c.kind == cacheStoreDictHint {
		ep := instanceDictHintStoreEntry(obj, Py_TYPE(obj).layout, c.index, name.value())
		if ep == nil || value.IsNULL() {
			return false
		}
		if PyLazyImport_CheckExact(value) {
			// A lazy value takes the generic store, whose dict writes
			// invalidate the caches of a watched dict.
			return false
		}
		ep.meValue = value
		return true
	}
	ext, active := instanceShapeStorage(obj)
	if !active {
		return false
	}
	switch c.kind {
	case cacheStoreShape:
		if ext.shape != cacheShape(c) || c.index < 0 || int(c.index) >= len(ext.shapeValues) {
			return false
		}
		ext.shapeValues[c.index] = value
		return true

	case cacheStoreAdd:
		next := cacheShape(c)
		if next == nil || next.parent != ext.shape || next.index < 0 {
			return false
		}
		appendShapeValue(ext, next, value)
		return true
	}
	return false
}

// storeAttrWithCache is PyObject_SetAttr guarded by the instruction cache.
// Deletions always take the full protocol (they materialize shape storage).
func storeAttrWithCache(ts *ThreadState, obj Value, name *StrObject, value Value, ownerCode *PyCodeObject, pc int) int {
	c := cacheAt(ownerCode, pc)
	if !attrCacheFull(c) && storeAttrCacheHitPolymorphic(obj, value, c, name) {
		return 0
	}

	if !attrCacheMayFill(c) {
		if c.kind == cacheEmpty {
			return PyObject_SetAttr(ts, obj, name.value(), value)
		}
		return storeAttrByTable(ts, obj, name, value)
	}
	tp := Py_TYPE(obj)
	plan, res := storeAttrPlanned(ts, obj, name, value)
	if plan.kind != cacheEmpty {
		fillAttrCachePolymorphic(c, tp, plan)
		noteAttrCacheFill(c)
		syncSiteOp(ownerCode, pc)
	}
	if c.kind == cacheEmpty {
		noteAttrCacheFailure(c)
	}
	return res
}

// storeAttrPlanned is PyObject_SetAttr, and returns the plan of a cache for the
// next store like it, which is empty when there is none or the store fails.
func storeAttrPlanned(ts *ThreadState, obj Value, name *StrObject, value Value) (plan attrCachePlan, res int) {
	tp := Py_TYPE(obj)
	cacheable := false
	hint := false
	slotIndex := -1
	version := uint32(0)
	var descr Value
	var before *instanceShape
	if _PyType_IsReady(tp) && isFunc(tp.TpSetattro, PyObject_GenericSetAttr) &&
		PyUnicode_CheckExact(name.value()) && assign_version_tag(ts, tp) {
		version = tp.TpVersionTag
		descr = _PyType_Lookup(ts, tp, name)
		if !descr.IsNULL() && Py_TYPE(descr).TpDescrSet != nil {
			if index, ok := pythonObjectSlot(descr, obj, true); ok && !value.IsNULL() {
				slotIndex = index
			}
		}
		if (descr.IsNULL() || Py_TYPE(descr).TpDescrSet == nil && (cacheableClassAttr(descr) || assumePlainValue(ts, tp, descr))) &&
			!value.IsNULL() {
			if ext, ok := instanceShapeStorage(obj); ok {
				cacheable = true
				before = ext.shape
			} else {
				// STORE_ATTR_WITH_HINT. orochi: also an attribute for which
				// the type has a value (specialize_attr_store: ABSENT only).
				hint = true
			}
		}
	}

	res = PyObject_SetAttr(ts, obj, name.value(), value)
	if res != 0 || tp.TpVersionTag != version || Py_TYPE(obj) != tp {
		return plan, res // the last two as in planInstanceAttrCache
	}
	if slotIndex >= 0 {
		plan.kind = cacheStoreSlot
		plan.index = slotIndex
	} else if hint {
		if index := instanceDictHint(ts, obj, name); index >= 0 {
			plan.kind = cacheStoreDictHint
			plan.index = index
		}
	} else if cacheable {
		plan = planStoreShapeCache(obj, name, before)
	}
	plan.value, plan.version = descr, version
	return plan, res
}

// planStoreShapeCache plans the cache of a store that found obj in shape
// storage with the shape before: the replacement of an existing slot, or
// the transition that added name.
func planStoreShapeCache(obj Value, name *StrObject, before *instanceShape) attrCachePlan {
	var plan attrCachePlan
	ext, ok := instanceShapeStorage(obj)
	if !ok {
		return plan
	}
	if ext.shape == before {
		if _, index, found := shapeLookupSlot(ext, name); found {
			plan.kind = cacheStoreShape
			plan.shape = before
			plan.index = index
		}
	} else if ext.shape != nil && ext.shape.parent == before && unicode_eq(ext.shape.key, name) {
		plan.kind = cacheStoreAdd
		plan.shape = ext.shape
		plan.index = ext.shape.index
	}
	return plan
}

// storeDictWithCache replaces an existing exact-dict entry through the
// instruction cache. Insertions, deletions and non-identical keys take the
// full dict path; the hit path is only the value store and version mutation
// that PyDict_SetItem performs for the same state.
func storeDictWithCache(ts *ThreadState, mp *DictObject, name, value Value, c *inlineCache) int {
	if c.kind == cacheGlobal && cacheGlobalsIs(c, mp) && !PyLazyImport_CheckExact(value) {
		if unsafe.Pointer(mp.maKeys) == c.shapeOrBuiltins {
			entry := cacheDictEntry(c)
			if entry != nil && !entry.meValue.IsNULL() && entry.meKey == name.O {
				entry.meValue = value
				return 0
			}
		}
	}
	if PyDict_SetItem(ts, mp.value(), name, value) != 0 {
		return -1
	}
	// orochi: no store cache for the dict of a type (namespaces of exec),
	// which changes through insertdict (typeDictWrite), nor for a name whose
	// value compiled code depends on.
	if entry, ok := dictEntryForStr(ts, mp, name); ok && c.kind != cacheNever && (mp.maOwner == nil || mp.maOwner.mayCacheStore(name)) {
		c.publishStrong(unsafe.Pointer(mp), unsafe.Pointer(entry), NULL)
		c.shapeOrBuiltins = unsafe.Pointer(mp.maKeys)
		c.version = 0
		c.auxVersion = 0
		c.index = 0
		c.kind = cacheGlobal
	}
	return 0
}

// builtinShadowCacheHit revalidates a builtin cache whose globals key-set
// version changed. It is out of line so the ordinary version-hit path stays
// compact; mutations are the uncommon case at most call sites.
//
//go:noinline
func builtinShadowCacheHit(ts *ThreadState, globals, builtins *DictObject, name Value, c *inlineCache) (Value, bool) {
	if !cacheGlobalsIs(c, globals) || cacheBuiltins(c) != builtins || builtins.maVersion != c.builtinsVersion() ||
		!DK_IS_UNICODE(globals.maKeys) {
		// Among keys that are not all exact strs the probe below could run an
		// __eq__, which can change the builtins: the full lookup's order.
		return NULL, false
	}
	value, ok := builtinEntryCacheHit(cacheDictEntry(c), name)
	if !ok {
		return NULL, false
	}
	// A global inserted after the cache was filled shadows the builtin.
	// Checking that one negative directly is much cheaper than discarding the
	// cache after every unrelated key-set mutation of globals (a module-level
	// "except E as x" inserts and deletes x on every exception, for instance).
	// The full lookup in the caller remains authoritative when this probe
	// errors or finds a shadow.
	var shadow Value
	hash := setHashFast(ts, name)
	if hash == -1 {
		return NULL, true
	}
	ix := _Py_dict_lookup_threadsafe(ts, globals, name, hash, &shadow)
	if ix == DKIX_ERROR || !shadow.IsNULL() {
		return NULL, false
	}
	// Republishing the version is sound: the next key-set mutation, of this
	// name or another, invalidates it again. It also lets a cache recover
	// when the mutations stop.
	c.value.n = globals.maVersion
	return value, true
}

// loadGlobalWithCache is _PyEval_LoadGlobal guarded by the mutation
// versions of the globals and builtins dicts. Keep every hit in this small
// wrapper: the interpreter executes one for nearly every global or builtin
// name, while the fill and revalidation logic is cold enough to live out of
// line.
func loadGlobalWithCache(ts *ThreadState, globals, builtins *DictObject, name Value, c *inlineCache, ownerCode *PyCodeObject, pc int) Value {
	switch c.kind {
	case cacheGlobal:
		if cacheGlobalsIs(c, globals) {
			if value, ok := dictEntryCacheHit(globals, c.shapeOrBuiltins, cacheDictEntry(c), name); ok {
				return value
			}
		}
	case cacheBuiltin:
		if cacheGlobalsIs(c, globals) && cacheBuiltins(c) == builtins &&
			globals.maVersion == c.globalsVersion() && builtins.maVersion == c.builtinsVersion() {
			if value, ok := builtinEntryCacheHit(cacheDictEntry(c), name); ok {
				return value
			}
		}
	}
	return loadGlobalCacheMiss(ts, globals, builtins, name, c, ownerCode, pc)
}

//go:noinline
func loadGlobalCacheMiss(ts *ThreadState, globals, builtins *DictObject, name Value, c *inlineCache, ownerCode *PyCodeObject, pc int) Value {
	if c.kind == cacheBuiltin {
		if value, shadowHit := builtinShadowCacheHit(ts, globals, builtins, name, c); shadowHit {
			return value
		}
	}

	value := _PyEval_LoadGlobal(ts, globals, builtins, name)
	if value.IsNULL() ||
		!PyAnyDict_CheckExact(globals.value()) || !PyAnyDict_CheckExact(builtins.value()) {
		return value
	}

	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	if c.kind == cacheNever {
		return value
	}
	if entry, ok := dictEntryForStr(ts, globals, name); ok {
		if PyLazyImport_CheckExact(entry.meValue) {
			// No cache is filled from a lazy value: the read-only
			// namespace of an exec can still hold one after reification.
			return value
		}
		fillGlobalCache(c, globals, entry, name)
		syncSiteOp(ownerCode, pc)
		return value
	}
	entry, ok := dictEntryForStr(ts, builtins, name)
	if !ok || !DK_IS_UNICODE(globals.maKeys) {
		// Of globals whose keys are not all exact strs, dictEntryForStr does
		// not tell whether they have the name (specialize_load_global takes no
		// such globals either).
		*c = inlineCache{}
		syncSiteOp(ownerCode, pc)
		return value
	}
	if PyLazyImport_CheckExact(entry.meValue) {
		return value
	}
	fillBuiltinCache(c, globals, builtins, entry, name)
	syncSiteOp(ownerCode, pc)
	return value
}

// fillGlobalCache publishes the entry of name in globals for a load of it.
func fillGlobalCache(c *inlineCache, globals *DictObject, entry *PyDictUnicodeEntry, name Value) {
	if c.kind == cacheNever {
		return
	}
	dictWatchLazy(globals)
	// The keys object and the entry are those of globals, and value is the
	// name, which the entry must still have.
	c.publishStrong(unsafe.Pointer(globals), unsafe.Pointer(entry), name)
	c.shapeOrBuiltins = unsafe.Pointer(globals.maKeys)
	c.version = 0
	c.auxVersion = 0
	c.index = 0
	c.kind = cacheGlobal
}

// fillBuiltinCache publishes the entry of name in builtins for a load of it in
// a frame whose globals have no such name.
func fillBuiltinCache(c *inlineCache, globals, builtins *DictObject, entry *PyDictUnicodeEntry, name Value) {
	if c.kind == cacheNever {
		return
	}
	dictWatchLazy(builtins)
	c.publishStrong(unsafe.Pointer(globals), unsafe.Pointer(entry), NULL)
	c.shapeOrBuiltins = unsafe.Pointer(builtins)
	c.value = cacheValue{n: globals.maVersion, o: cacheRef(builtins.maVersion)}
	c.version = 0
	c.auxVersion = 0
	c.index = 0
	c.kind = cacheBuiltin
}

// simplePythonCallCandidate reports whether fn's current code can bind this
// positional call by copying the arguments directly. coSimpleCall already
// certifies the immutable non-generator, optimized, non-variadic,
// keyword-only-free and closure-free properties.
func simplePythonCallCandidate(fn *PyFunctionObject, positional int) bool {
	code := fn.funcCode
	return positional == code.coArgcount && code.coSimpleCall
}

// fillGetItemCache is the specialization of BINARY_OP NB_SUBSCR for a
// container of a heap type whose __getitem__ is one exact simple Python
// function of two positional parameters (CPython's BINARY_OP_SUBSCR_GETITEM).
// The slow loop pushes the function's frame for a hit. evalFast has it from the
// class (specialMethods.item).
func fillGetItemCache(ts *ThreadState, c *inlineCache, container Value, ownerCode *PyCodeObject, pc int) {
	if !attrCacheMayFill(c) {
		return
	}
	tp := Py_TYPE(container)
	if _PyType_IsReady(tp) && assign_version_tag(ts, tp) {
		descr, version := _PyType_LookupAndVersion(ts, tp, _Py_ID.__getitem__)
		// The __eq__ of a key in the dict of a base can modify tp during the lookup.
		if version != 0 && version == tp.TpVersionTag && !descr.IsNULL() && Py_IS_TYPE(descr, &PyFunction_Type) {
			if fn := asFunction(descr); simplePythonCallCandidate(fn, 2) {
				startAttrCacheFill(c)
				// The guard proves the life of the type and of its
				// __getitem__, but not of the code, which a __code__
				// assignment replaces. The frame sweep drops the entry.
				c.publishStrong(unsafe.Pointer(tp), unsafe.Pointer(fn.funcCode), descr)
				c.shapeOrBuiltins = nil
				c.version = version
				c.auxVersion = 0
				c.index = 0
				c.kind = cacheGetItemPy
				registerPythonFunctionCache(ts, ownerCode, pc)
				noteAttrCacheFill(c)
				return
			}
		}
	}
	if c.kind == cacheEmpty {
		noteAttrCacheFailure(c)
	}
}

// registerPythonFunctionCache lets the frame sweep drop the strong
// function reference of a cache at ownerCode's pc before Go collection, or
// the module of a cacheModuleAttr entry, which CPython's LOAD_ATTR_MODULE
// does not hold (it keeps the version of the module dict's keys).
func registerPythonFunctionCache(ts *ThreadState, ownerCode *PyCodeObject, pc int) {
	if interp := ts.interp; interp != nil {
		key := pythonCallSimpleCacheKey{code: weak.Make(ownerCode), pc: int32(pc)}
		if interp.simpleCallCaches == nil {
			interp.simpleCallCaches = make(map[pythonCallSimpleCacheKey]struct{})
		}
		interp.simpleCallCaches[key] = struct{}{}
	}
}

// fillSimpleCallCache makes the CALL at pc of ownerCode, which calls fn with a
// positional argument for each parameter, an OpCallPySimple, a call that runs a
// handle of asyncio (callHandle), or a call of compiled code. The cache of the
// last holds the function, which the frame sweep drops before Go's collector can
// keep it alive through the cache.
func fillSimpleCallCache(ts *ThreadState, ownerCode *PyCodeObject, pc int, callable Value, fn *PyFunctionObject, positional int) {
	c := cacheAt(ownerCode, pc)
	c.dropObjects()
	c.shapeOrBuiltins = nil
	c.version = 0
	c.auxVersion = 0
	c.index = int32(positional)
	c.kind = cacheCallPySimple
	c.backoffShift = 0
	if positional == 1 && handleRunSite(ts, fn.funcCode) {
		c.kind = cacheCallHandle
		ownerCode.code[pc].Op = bytecode.OpCallNative
		return
	}
	ownerCode.code[pc].Op = bytecode.OpCallPySimple
	if fn.funcCode.coAOT == nil {
		return
	}
	// A sweep can put the compiled code of a function that is not used now into
	// use again (aotEnv.retry): the site then starts anew.
	registerPythonFunctionCache(ts, ownerCode, pc)
	if aotHasEntry(fn.funcCode) {
		c.publishStrong(nil, unsafe.Pointer(fn.funcCode), callable)
		fillAOTCallCache(ownerCode, pc)
	}
}

// fillGeneralCallCache publishes the guard of one positional Python call
// whose binding needs the general fast frame initializer.
func fillGeneralCallCache(ts *ThreadState, ownerCode *PyCodeObject, pc int, callable Value, fn *PyFunctionObject, positional int, aux *pythonCallGeneralCache) {
	c := cacheAt(ownerCode, pc)
	c.publishStrong(unsafe.Pointer(aux), unsafe.Pointer(fn.funcCode), callable)
	c.shapeOrBuiltins = nil
	c.version = 0
	c.auxVersion = 0
	c.index = int32(positional)
	c.kind = cacheCallPyGeneral
	if fn.funcCode.coNcellvars != 0 {
		c.kind = cacheCallPyGeneralCells
	}
	c.backoffShift = 0
	if interp := ts.interp; interp != nil {
		key := pythonCallSimpleCacheKey{code: weak.Make(ownerCode), pc: int32(pc)}
		if interp.simpleCallCaches == nil {
			interp.simpleCallCaches = make(map[pythonCallSimpleCacheKey]struct{})
		}
		interp.simpleCallCaches[key] = struct{}{}
	}
	ownerCode.code[pc].Op = bytecode.OpCallPyGeneral
}

// fillKwCallCache publishes the guard of a CALL_KW site that calls the
// Python function fn with nargs arguments (CALL_KW_PY). The instruction is
// not rewritten: its keyword names are in a register that a CALL lacks.
func fillKwCallCache(ts *ThreadState, ownerCode *PyCodeObject, pc int, callable Value, fn *PyFunctionObject, nargs int, aux *pythonCallGeneralCache) {
	c := cacheAt(ownerCode, pc)
	c.publishStrong(unsafe.Pointer(aux), unsafe.Pointer(fn.funcCode), callable)
	c.shapeOrBuiltins = nil
	c.version = 0
	c.auxVersion = 0
	c.index = int32(nargs)
	c.kind = cacheCallPyKw
	if fn.funcCode.coNcellvars != 0 {
		c.kind = cacheCallPyKwCells
	}
	c.backoffShift = 0
	if interp := ts.interp; interp != nil {
		key := pythonCallSimpleCacheKey{code: weak.Make(ownerCode), pc: int32(pc)}
		if interp.simpleCallCaches == nil {
			interp.simpleCallCaches = make(map[pythonCallSimpleCacheKey]struct{})
		}
		interp.simpleCallCaches[key] = struct{}{}
	}
}

// noteSimpleCallMiss counts a guard failure. Repeated failures deoptimize
// the instruction to the generic CALL permanently.
func noteSimpleCallMiss(ownerCode *PyCodeObject, pc int) {
	c := cacheAt(ownerCode, pc)
	if c.backoff < 255 {
		c.backoff++
	}
	if c.backoff < 3 {
		return
	}
	c.dropObjects()
	c.shapeOrBuiltins = nil
	c.version = 0
	c.auxVersion = 0
	c.index = 0
	c.kind = cacheCallPySimpleMegamorphic
	ownerCode.code[pc].Op = bytecode.OpCall
}

// builtinLenCallable reports whether callable is the exact builtin len
// function object shape whose method is builtin_len.
func builtinLenCallable(callable Value) bool {
	if !Py_IS_TYPE(callable, &PyCFunction_Type) && !Py_IS_TYPE(callable, &PyCMethod_Type) {
		return false
	}
	cf := cast[PyCFunctionObject](callable.O)
	meth, ok := cf.mMl.MlMeth.(methO)
	return ok && isFunc(meth, builtin_len)
}

// callLenHit reports whether the OpCallLen in at pc of code is CALL_LEN's
// hit: its cache holds the len that it calls, of one positional argument.
func callLenHit(code *PyCodeObject, pc int, in *bytecode.Instr, regs []Value) bool {
	c := cacheOf(code, in)
	base := int(in.B)
	positional := int(in.C)
	if !regs[base+1].IsNULL() {
		positional++
	}
	return c.kind == cacheCallLen && c.value.is(regs[base]) && positional == 1
}

// fillLenCallCache publishes the exact-builtin guard of one len call site
// and rewrites its instruction.
func fillLenCallCache(ts *ThreadState, ownerCode *PyCodeObject, pc int, callable Value, positional int) {
	c := cacheAt(ownerCode, pc)
	c.publishStrong(nil, nil, callable)
	c.shapeOrBuiltins = nil
	c.version = 0
	c.auxVersion = 0
	c.index = int32(positional)
	c.kind = cacheCallLen
	c.backoffShift = 0
	if interp := ts.interp; interp != nil {
		key := pythonCallSimpleCacheKey{code: weak.Make(ownerCode), pc: int32(pc)}
		if interp.simpleCallCaches == nil {
			interp.simpleCallCaches = make(map[pythonCallSimpleCacheKey]struct{})
		}
		interp.simpleCallCaches[key] = struct{}{}
	}
	ownerCode.code[pc].Op = bytecode.OpCallLen
}

// pushPythonInlineFrame pushes the frame of fn, one exact simple Python
// function of one or two positional parameters, for the instruction that
// frame.instrPtr names (CPython's _PUSH_FRAME of LOAD_ATTR_PROPERTY and
// BINARY_OP_SUBSCR_GETITEM). When the call needs the generic protocol's calls
// (pending work, recursion, or the events of a tool of sys.monitoring) it has no
// effect and
// returns false; otherwise ts.currentFrame is the new frame.
//
// The slow loop makes this push, not evalFast: a call or an inlined push in
// evalFast grows its stack frame and register spills, which slowed every
// benchmark of bench/ by 1 to 4 percent.
func pushPythonInlineFrame(ts *ThreadState, frame *_PyInterpreterFrame, fn *PyFunctionObject, arg0, arg1 Value) bool {
	callcode := fn.funcCode
	positional := callcode.coArgcount
	if framestressBuild {
		framestressBeforeCall(ts)
	}
	if ts.pyRecursionRemaining <= 0 || ts.entryBreaker() && !ts.mayEnter(callcode) {
		return false
	}
	simpleFrame := pushCallFrame(ts, fn, frame)
	simpleFrame.monNext, simpleFrame.monPending = 0, 0
	simpleFrame.localsplus[0] = arg0
	if positional == 2 {
		simpleFrame.localsplus[1] = arg1
	}
	for i := positional; i < callcode.coNlocalsplus; i++ {
		simpleFrame.localsplus[i].O = nil
	}
	framestressPoisonFrame(simpleFrame)
	ts.currentFrame = simpleFrame
	ts.pyRecursionRemaining--
	return true
}
