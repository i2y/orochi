// Translates Objects/weakrefobject.c of CPython 3.15.3 with the inline
// functions of Include/weakrefobject.h, Include/cpython/weakrefobject.h and
// Include/internal/pycore_weakref.h, and the weak reference list access of
// Include/internal/pycore_object.h: weak references (weakref.ref, which is
// weakref.ReferenceType), weakref.ProxyType and weakref.CallableProxyType.
//
// orochi: there are no reference counts; Go's collector owns memory. So:
//
//   - Where the weak references live. CPython keeps the head of an
//     object's list of weak references at tp_weaklistoffset in the object.
//     Here the object's Go struct has a field of type *weakrefList at
//     layout.weaklistOffset (_PyObject_GET_WEAKREFS_LISTPTR), nil until the
//     first weak reference; tp_weaklistoffset keeps CPython's value for
//     __weakrefoffset__ and _PyType_SUPPORTS_WEAKREFS. The lists of the
//     static types are kept per interpreter, as CPython keeps them.
//   - The list holds its weak references weakly. In CPython a weak
//     reference unlinks itself from the list when it is deallocated; here
//     the list holds weak pointers, in CPython's list order (the basic ref,
//     the basic proxy, then the others as insert_head and insert_after put
//     them), and skips and prunes those whose weak reference Go has
//     collected. A weak reference the program dropped stops counting once
//     Go collects it, not at once: getweakrefcount(), getweakrefs() and
//     __weakref__ may still see it until a collection (gc.collect()).
//   - A weak reference holds its referent weakly: wr_object is a weak
//     pointer to the header of the referent (the start of its allocation),
//     and the weak reference is dead once that returns nil. The referent
//     dies at some collection after the program dropped it, not when the
//     program drops it; gc.collect() (gcmodule.go) collects and runs the
//     callbacks before it returns. Values that are not heap objects (small
//     ints, floats, None, True, False) never support weak references:
//     their types have tp_weaklistoffset 0.
//   - Callbacks. The first weak reference to a referent makes its list, and
//     the first one with a callback registers
//     runtime.AddCleanup(referent, weakrefListCleanup, list); the
//     list records the interpreter weakly and never refers to the referent,
//     which would then never be collected. The cleanup runs on a goroutine
//     of the Go runtime, which must not run Python code: it queues the
//     list to its interpreter and schedules a collection on the
//     interpreter's thread states (_Py_ScheduleGC, gcmodule.go); the
//     _Py_RunGC that their eval breakers then run calls runWeakrefQueue,
//     the callback part of PyObject_ClearWeakRefs, for each queued list on
//     a thread of the interpreter, in CPython's order. A callback in
//     Python code waits until its package has returned (weakrefwait.go).
//     As in CPython, only the weak references still alive get their
//     callback: that of a weak reference the program dropped never runs.
//     Unlike CPython, a weak reference that Go collects together with its
//     referent gets no callback either: one that only the referent keeps
//     alive (say in its __dict__), whose callback CPython calls because the
//     referent's deallocation clears the weak references before the dict,
//     or one in a cycle with the referent, which CPython's cyclic collector
//     clears without calling the callback too. The order of the callbacks
//     of different referents that die in the same collection is the order
//     in which Go ran their cleanups.
//   - Deallocation (weakref_dealloc, proxy_dealloc and clear_weakref,
//     which only they call), the GC traversal (gc_traverse, gc_clear), the
//     locks of the free-threaded build and the memory-error path of
//     PyObject_ClearWeakRefs disappear.

package vm

import (
	"runtime"
	"slices"
	"sync/atomic"
	"unsafe"
	"weak"
)

// PyWeakReference is the base struct for the Python ReferenceType,
// ProxyType, and CallableProxyType.
type PyWeakReference struct {
	Object

	/* The object to which this is a weak reference, or Py_None if none.
	 * Note that this is a stealth reference:  wr_object's refcount is
	 * not incremented to reflect this pointer.
	 */
	// orochi: a weak pointer to the referent's header. The zero Pointer,
	// whose Value is nil, stands for Py_None (the weak reference was
	// cleared); Value also returns nil once Go has collected the referent.
	wrObject weak.Pointer[Object]

	/* A callable to invoke when wr_object dies, or NULL if none. */
	wrCallback Value

	/* A cache for wr_object's hash code.  As usual for hashes, this is -1
	 * if the hash code isn't known yet.
	 */
	hash Py_hash_t

	// wrList is the list of weak references to wr_object that holds this
	// one, or nil once it is cleared (orochi: in place of wr_prev and
	// wr_next, see weakrefList). The list does not refer to the referent.
	wrList *weakrefList
}

// value returns the Value that refers to wr.
func (wr *PyWeakReference) value() Value { return valueOf(wr) }

// _PyWeakref_CAST returns the weak reference op refers to.
func _PyWeakref_CAST(op Value) *PyWeakReference { return cast[PyWeakReference](op.O) }

// _PyWeakref_RefType, _PyWeakref_ProxyType and _PyWeakref_CallableProxyType
// are weakref.ReferenceType (weakref.ref), weakref.ProxyType and
// weakref.CallableProxyType.
var (
	_PyWeakref_RefType           TypeObject
	_PyWeakref_ProxyType         TypeObject
	_PyWeakref_CallableProxyType TypeObject
)

// PyWeakref_CheckRef reports whether op is a weakref.ref.
func PyWeakref_CheckRef(op Value) bool { return PyObject_TypeCheck(op, &_PyWeakref_RefType) }

// PyWeakref_CheckRefExact reports whether op is an exact weakref.ref.
func PyWeakref_CheckRefExact(op Value) bool { return Py_IS_TYPE(op, &_PyWeakref_RefType) }

// PyWeakref_CheckProxy reports whether op is a weak proxy.
func PyWeakref_CheckProxy(op Value) bool {
	return Py_IS_TYPE(op, &_PyWeakref_ProxyType) ||
		Py_IS_TYPE(op, &_PyWeakref_CallableProxyType)
}

// PyWeakref_Check reports whether op is a weak reference or a weak proxy.
func PyWeakref_Check(op Value) bool { return PyWeakref_CheckRef(op) || PyWeakref_CheckProxy(op) }

// weakrefList is the list of the weak references to an object: CPython's
// doubly linked list of PyWeakReference through wr_prev and wr_next,
// whose head the object holds at tp_weaklistoffset.
//
// orochi: the list holds its weak references weakly (see the file's
// comment): refs are weak pointers in the reverse of CPython's list order. The
// last one is the head, where a weak reference with a callback joins, and where the
// death of the referent begins, so that neither moves the others: many objects can
// be watched through weak references to one. The functions count the places from the
// head. next skips the weak references that Go has collected and
// prunes them. The list may outlive the referent: the weak references in
// it refer to it, and the cleanup of the referent queues it to its
// interpreter.
type weakrefList struct {
	refs []weak.Pointer[PyWeakReference]

	// first is the room of refs for one weak reference, as most lists have.
	first [1]weak.Pointer[PyWeakReference]

	// interp is the interpreter of the weak references, to which the
	// cleanup of the referent queues the list (weak: a list must not keep
	// its interpreter, which may refer to the referent, alive).
	interp weak.Pointer[Interpreter]

	// hasCallbacks is set once a weak reference with a callback joins the
	// list; only such lists are queued when the referent dies. The
	// cleanup reads it from another goroutine.
	hasCallbacks atomic.Bool

	// counted is set when the list counts in callbackLists, and early while it
	// counts in earlyLists too.
	counted, early atomic.Bool

	// waits is set while the referent is a young async generator and has no
	// cleanup for the callbacks in the list yet (cleanupWaits). The GIL guards
	// it.
	waits bool

	// maker is the number of the thread that made the first weak reference with
	// a callback: the low bits of its ThreadState.id (weakrefwait.go).
	maker uint32
}

// next returns the weak reference of l at place i or after it that Go has
// not collected, with its place, removing the collected ones before it
// from l; it returns nil and -1 at the end of the list. A nil l is the
// empty list.
func (l *weakrefList) next(i int) (*PyWeakReference, int) {
	if l == nil {
		return nil, -1
	}
	for i < len(l.refs) {
		at := len(l.refs) - 1 - i
		if wr := l.refs[at].Value(); wr != nil {
			return wr, i
		}
		if i == 0 {
			l.refs[at] = weak.Pointer[PyWeakReference]{}
			l.refs = l.refs[:at]
		} else {
			l.prune(at + 1)
		}
	}
	return nil, -1
}

// prune removes the weak references that Go has collected from the first n of refs,
// which are the last ones of the list.
func (l *weakrefList) prune(n int) {
	kept := l.refs[:0]
	for i, ref := range l.refs {
		if i >= n || ref.Value() != nil {
			kept = append(kept, ref)
		}
	}
	clear(l.refs[len(kept):])
	l.refs = kept
}

// weakrefListPrunes is the length from which a list looks for the weak references
// that Go has collected before it takes more memory.
const weakrefListPrunes = 8

// insert puts wr in l at place i.
func (l *weakrefList) insert(i int, wr *PyWeakReference) {
	if n := len(l.refs); n == cap(l.refs) && n >= weakrefListPrunes {
		if l.prune(n - i); len(l.refs) > n/2 {
			l.refs = slices.Grow(l.refs, n)
		}
	}
	l.refs = append(l.refs, weak.Pointer[PyWeakReference]{})
	at := len(l.refs) - 1 - i
	copy(l.refs[at+1:], l.refs[at:])
	l.refs[at] = weak.Make(wr)
}

// place returns the place of wr, which is in l.
func (l *weakrefList) place(wr *PyWeakReference) int {
	for i := len(l.refs) - 1; i >= 0; i-- {
		if l.refs[i].Value() == wr {
			return len(l.refs) - 1 - i
		}
	}
	panic("orochi: a weak reference is not in its list")
}

// remove takes wr out of l.
func (l *weakrefList) remove(wr *PyWeakReference) {
	at := len(l.refs) - 1 - l.place(wr)
	l.refs = slices.Delete(l.refs, at, at+1)
}

// _PyType_SUPPORTS_WEAKREFS reports whether the instances of t can be
// weakly referenced (Include/internal/pycore_object.h).
func _PyType_SUPPORTS_WEAKREFS(t *TypeObject) bool { return t.TpWeaklistoffset != 0 }

// _PyObject_GET_WEAKREFS_LISTPTR returns the address of op's list of weak
// references (Include/internal/pycore_object.h), whose type supports weak
// references. orochi: CPython keeps the list of a static type in the
// interpreter's managed_static_type_state of the type; here it is in the
// interpreter's GC state (see _PyStaticType_GET_WEAKREFS_LISTPTR). Other
// objects have it in their Go struct at layout.weaklistOffset.
func _PyObject_GET_WEAKREFS_LISTPTR(ts *ThreadState, op Value) **weakrefList {
	if PyType_Check(op) && asType(op).TpFlags&_Py_TPFLAGS_STATIC_BUILTIN != 0 {
		return _PyStaticType_GET_WEAKREFS_LISTPTR(ts.interp, asType(op))
	}
	// Essentially _PyObject_GET_WEAKREFS_LISTPTR_FROM_OFFSET():
	return _PyObject_GET_WEAKREFS_LISTPTR_FROM_OFFSET(op)
}

// _PyObject_GET_WEAKREFS_LISTPTR_FROM_OFFSET returns the address of the
// field of op's Go struct that holds its list of weak references
// (orochi: at layout.weaklistOffset, in place of tp_weaklistoffset).
func _PyObject_GET_WEAKREFS_LISTPTR_FROM_OFFSET(op Value) **weakrefList {
	t := Py_TYPE(op)
	offset := t.layout.weaklistOffset
	if offset == 0 {
		panic("orochi: the type " + t.TpName + " has tp_weaklistoffset but its layout has no weak reference list")
	}
	return (**weakrefList)(unsafe.Add(unsafe.Pointer(op.O), offset))
}

// _PyStaticType_GET_WEAKREFS_LISTPTR returns the address of the list of
// weak references to the static type t in interp. orochi: C's macro takes
// the managed_static_type_state of t; here the lists are in a map of the
// interpreter's GC state (gcmodule.go), made on first use.
func _PyStaticType_GET_WEAKREFS_LISTPTR(interp *Interpreter, t *TypeObject) **weakrefList {
	gcstate := &interp.gc
	p := gcstate.staticTypeWeaklists[t]
	if p == nil {
		if gcstate.staticTypeWeaklists == nil {
			gcstate.staticTypeWeaklists = make(map[*TypeObject]**weakrefList)
		}
		p = new(*weakrefList)
		gcstate.staticTypeWeaklists[t] = p
	}
	return p
}

// GET_WEAKREFS_LISTPTR is _PyObject_GET_WEAKREFS_LISTPTR (C's macro casts
// its result to PyWeakReference **).
func GET_WEAKREFS_LISTPTR(ts *ThreadState, o Value) **weakrefList {
	return _PyObject_GET_WEAKREFS_LISTPTR(ts, o)
}

// _PyWeakref_GetWeakrefCount returns the number of weak references to obj.
func _PyWeakref_GetWeakrefCount(ts *ThreadState, obj Value) int {
	if !_PyType_SUPPORTS_WEAKREFS(Py_TYPE(obj)) {
		return 0
	}

	count := 0
	list := *GET_WEAKREFS_LISTPTR(ts, obj)
	head, i := list.next(0)
	for head != nil {
		count++
		head, i = list.next(i + 1)
	}
	return count
}

// init_weakref initializes the new weak reference self to ob.
func init_weakref(self *PyWeakReference, ob, callback Value) {
	self.hash = -1
	self.wrObject = weak.Make(ob.O)
	self.wrList = nil // wr_prev = wr_next = NULL
	self.wrCallback = callback
	// orochi: self->vectorcall = weakref_vectorcall is the type's tp_call.
}

// clear_weakref_lock_held clears the weakref and steals its callback into
// callback, if provided.
func clear_weakref_lock_held(self *PyWeakReference, callback *Value) {
	if self.wrObject != (weak.Pointer[Object]{}) {
		/* If 'self' is the end of the list (and thus self->wr_next ==
		   NULL) then the weakref list itself (and thus the value of *list)
		   will end up being set to NULL. */
		// orochi: self leaves its list (wrList), which the referent,
		// possibly gone, does not need to give.
		self.wrList.remove(self)
		self.wrObject = weak.Pointer[Object]{}
		self.wrList = nil
	}
	if callback != nil {
		*callback = self.wrCallback
		self.wrCallback = NULL
	}
}

/* Cyclic gc uses this to *just* clear the passed-in reference, leaving
 * the callback intact and uncalled.  It must be possible to call self's
 * tp_dealloc() after calling this, so self has to be left in a sane enough
 * state for that to work.  We expect tp_dealloc to decref the callback
 * then.  The reason for not letting clear_weakref() decref the callback
 * right now is that if the callback goes away, that may in turn trigger
 * another callback (if a weak reference to the callback exists) -- running
 * arbitrary Python code in the middle of gc is a disaster.  The convolution
 * here allows gc to delay triggering such callbacks until the world is in
 * a sane state again.
 */
func _PyWeakref_ClearRef(self *PyWeakReference) {
	clear_weakref_lock_held(self, nil)
}

// weakref_vectorcall is calling a weak reference, ref(): it returns the
// referent, or None when it is dead. orochi: the tp_call of the type, in
// place of the vectorcall field and PyVectorcall_Call.
func weakref_vectorcall(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	if !_PyArg_NoKwnames(ts, "weakref", kwnames) {
		return NULL
	}
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "weakref", nargs, 0, 0) {
		return NULL
	}
	obj := _PyWeakref_GET_REF(self)
	if obj.IsNULL() {
		return Py_None
	}
	return obj
}

// weakref_hash_lock_held returns the hash of the referent of self, which
// self keeps once it knows it.
func weakref_hash_lock_held(ts *ThreadState, self *PyWeakReference) Py_hash_t {
	if self.hash != -1 {
		return self.hash
	}
	obj := _PyWeakref_GET_REF(self.value())
	if obj.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "weak object has gone away")
		return -1
	}
	// orochi: a subclass of weakref.ref can have weak references to its
	// instances, so that obj is a reference too, and so on.
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return -1
	}
	self.hash = PyObject_Hash(ts, obj)
	_Py_LeaveRecursiveCall(ts)
	return self.hash
}

// weakref_hash is hash(ref).
func weakref_hash(ts *ThreadState, op Value) Py_hash_t {
	self := _PyWeakref_CAST(op)
	return weakref_hash_lock_held(ts, self)
}

// weakref_repr is repr(ref).
func weakref_repr(ts *ThreadState, self Value) Value {
	obj := _PyWeakref_GET_REF(self)
	if obj.IsNULL() {
		return PyUnicode_FromFormat(ts, "<weakref at %p; dead>", self)
	}

	name := _PyObject_LookupSpecial(ts, obj, _Py_ID.__name__)
	if name.IsNULL() && PyErr_Occurred(ts) != nil {
		return NULL
	}
	var repr Value
	if name.IsNULL() || !PyUnicode_Check(name) {
		repr = PyUnicode_FromFormat(ts, "<weakref at %p; to '%T' at %p>",
			self, obj, obj)
	} else {
		repr = PyUnicode_FromFormat(ts, "<weakref at %p; to '%T' at %p (%U)>",
			self, obj, obj, name)
	}
	return repr
}

/* Weak references only support equality, not ordering. Two weak references
   are equal if the underlying objects are equal. If the underlying object has
   gone away, they are equal if they are identical. */

// weakref_richcompare compares weak references.
func weakref_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if (op != Py_EQ && op != Py_NE) ||
		!PyWeakref_Check(self) ||
		!PyWeakref_Check(other) {
		return Py_NotImplemented
	}
	obj := _PyWeakref_GET_REF(self)
	// orochi: weak pointers made from the same referent are equal and
	// return the same object, or both nil: one Value call (about 10 ns,
	// which C's pointer read does not cost) serves both.
	other_obj := obj
	if _PyWeakref_CAST(self).wrObject != _PyWeakref_CAST(other).wrObject {
		other_obj = _PyWeakref_GET_REF(other)
	}
	if obj.IsNULL() || other_obj.IsNULL() {
		res := Is(self, other)
		if op == Py_NE {
			res = !res
		}
		return PyBool_FromLong(res)
	}
	return PyObject_RichCompare(ts, obj, other_obj, op)
}

/* Given the head of an object's list of weak references, extract the
 * two callback-less refs (ref and proxy).  Used to determine if the
 * shared references exist and to determine the back link for newly
 * inserted references.
 */
// orochi: get_basic_refs takes the list, whose head (and next weak
// reference) next gives.
func get_basic_refs(list *weakrefList, refp, proxyp **PyWeakReference) {
	*refp = nil
	*proxyp = nil

	head, i := list.next(0)
	if head != nil && head.wrCallback.IsNULL() {
		/* We need to be careful that the "basic refs" aren't
		   subclasses of the main types.  That complicates this a
		   little. */
		if PyWeakref_CheckRefExact(head.value()) {
			*refp = head
			head, i = list.next(i + 1)
		}
		if head != nil &&
			head.wrCallback.IsNULL() &&
			PyWeakref_CheckProxy(head.value()) {
			*proxyp = head
			/* head = head->wr_next; */
		}
	}
}

/* Insert 'newref' in the list after 'prev'.  Both must be non-NULL. */
func insert_after(newref, prev *PyWeakReference) {
	// orochi: newref joins the list of prev at the place after prev's.
	list := prev.wrList
	list.insert(list.place(prev)+1, newref)
	newref.wrList = list
}

/* Insert 'newref' at the head of the list; 'list' points to the variable
 * that stores the head.
 */
// orochi: *list is not nil: get_or_create_weakref makes the list first.
func insert_head(newref *PyWeakReference, list **weakrefList) {
	(*list).insert(0, newref)
	newref.wrList = *list
}

/* See if we can reuse either the basic ref or proxy in list instead of
 * creating a new weakref
 */
func try_reuse_basic_ref(list *weakrefList, typ *TypeObject, callback Value) *PyWeakReference {
	if !callback.IsNULL() {
		return nil
	}
	if typ == &_PyWeakref_RefType {
		// orochi: the basic ref is the head of the list if there is one;
		// each weak reference that get_basic_refs looks at costs a call.
		if head, _ := list.next(0); head != nil && is_basic_ref(head) {
			return head
		}
		return nil
	}

	var ref, proxy *PyWeakReference
	get_basic_refs(list, &ref, &proxy)

	var cand *PyWeakReference
	if (typ == &_PyWeakref_ProxyType) ||
		(typ == &_PyWeakref_CallableProxyType) {
		cand = proxy
	}

	// orochi: _Py_TryIncref(cand) succeeds: next returned a live weak
	// reference.
	if cand != nil {
		return cand
	}
	return nil
}

// is_basic_ref reports whether ref is the basic ref: an exact
// weakref.ref without a callback.
func is_basic_ref(ref *PyWeakReference) bool {
	return ref.wrCallback.IsNULL() && PyWeakref_CheckRefExact(ref.value())
}

// is_basic_proxy reports whether proxy is the basic proxy: a proxy
// without a callback.
func is_basic_proxy(proxy *PyWeakReference) bool {
	return proxy.wrCallback.IsNULL() && PyWeakref_CheckProxy(proxy.value())
}

// is_basic_ref_or_proxy reports whether wr is the basic ref or proxy.
func is_basic_ref_or_proxy(wr *PyWeakReference) bool {
	return is_basic_ref(wr) || is_basic_proxy(wr)
}

/* Insert `newref` in the appropriate position in `list` */
func insert_weakref(newref *PyWeakReference, list **weakrefList) {
	var ref, proxy *PyWeakReference
	get_basic_refs(*list, &ref, &proxy)

	var prev *PyWeakReference
	if is_basic_ref(newref) {
		prev = nil
	} else if is_basic_proxy(newref) {
		prev = ref
	} else {
		if proxy == nil {
			prev = ref
		} else {
			prev = proxy
		}
	}

	if prev == nil {
		insert_head(newref, list)
	} else {
		insert_after(newref, prev)
	}
}

// allocate_weakref returns a new weak reference of type typ to obj.
// orochi: PyType_GenericAlloc is the tp_alloc of every type.
func allocate_weakref(ts *ThreadState, typ *TypeObject, obj, callback Value) *PyWeakReference {
	newref := PyType_GenericAlloc(ts, typ, 0)
	if newref.IsNULL() {
		return nil
	}
	wr := _PyWeakref_CAST(newref)
	init_weakref(wr, obj, callback)
	return wr
}

// get_or_create_weakref returns a weak reference of type typ to obj with
// callback: the basic ref or proxy when one can be reused, else a new one
// put in the list of obj.
func get_or_create_weakref(ts *ThreadState, typ *TypeObject, obj, callback Value) *PyWeakReference {
	if !_PyType_SUPPORTS_WEAKREFS(Py_TYPE(obj)) {
		PyErr_Format(ts, PyExc_TypeError,
			"cannot create weak reference to '%s' object",
			Py_TYPE(obj).TpName)
		return nil
	}
	if Is(callback, Py_None) {
		callback = NULL
	}

	list := GET_WEAKREFS_LISTPTR(ts, obj)
	// orochi: the first weak reference to obj makes its list, which a
	// cleanup of obj queues to run its callbacks when Go collects obj.
	if *list == nil {
		*list = newWeakrefList(ts, obj)
	}
	var newref *PyWeakReference
	if (typ == &_PyWeakref_RefType) ||
		(typ == &_PyWeakref_ProxyType) ||
		(typ == &_PyWeakref_CallableProxyType) {
		basic_ref := try_reuse_basic_ref(*list, typ, callback)
		if basic_ref != nil {
			return basic_ref
		}
		newref = allocate_weakref(ts, typ, obj, callback)
		if newref == nil {
			return nil
		}
		insert_weakref(newref, list)
	} else {
		// We may not be able to safely allocate inside the lock
		newref = allocate_weakref(ts, typ, obj, callback)
		if newref == nil {
			return nil
		}
		insert_weakref(newref, list)
	}
	if !callback.IsNULL() {
		(*list).setHasCallbacks(ts, obj, callback)
	}
	return newref
}

// parse_weakref_init_args parses the arguments of ref.__new__ and
// ref.__init__: the object and the optional callback (keywords are
// ignored).
func parse_weakref_init_args(ts *ThreadState, funcname string, args *TupleObject, kwargs *DictObject,
	obp, callbackp *Value) bool {
	return PyArg_UnpackTuple(ts, args, funcname, 1, 2, obp, callbackp)
}

// weakref___new__ is ref.__new__(type, object[, callback]).
func weakref___new__(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var ob, callback Value
	if parse_weakref_init_args(ts, "__new__", args, kwargs, &ob, &callback) {
		wr := get_or_create_weakref(ts, typ, ob, callback)
		if wr == nil {
			return NULL
		}
		return wr.value()
	}
	return NULL
}

// weakref_type_vectorcall is ref(object[, callback]) without a tuple of the
// arguments, for ref itself. orochi: CPython has none.
func weakref_type_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	if kwnames != nil && len(kwnames.ObItem) != 0 || len(args) < 1 || len(args) > 2 {
		return callTupleDict(ts, type_call, typ, args, kwnames)
	}
	callback := NULL
	if len(args) == 2 {
		callback = args[1]
	}
	wr := get_or_create_weakref(ts, asType(typ), args[0], callback)
	if wr == nil {
		return NULL
	}
	return wr.value()
}

// weakref___init__ is ref.__init__(object[, callback]), which only checks
// its arguments.
func weakref___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	var tmp Value

	if !_PyArg_NoKeywords(ts, "ref", kwargs) {
		return -1
	}

	if parse_weakref_init_args(ts, "__init__", args, kwargs, &tmp, &tmp) {
		return 0
	}
	return -1
}

// weakref_members are the members of weakref.ref.
var weakref_members = []PyMemberDef{
	{Name: "__callback__", Get: func(ts *ThreadState, obj Value) Value {
		// _Py_T_OBJECT: NULL reads as None.
		callback := _PyWeakref_CAST(obj).wrCallback
		if callback.IsNULL() {
			return Py_None
		}
		return callback
	}, Flags: Py_READONLY, ReadOnly: true},
}

// weakref_methods are the methods of weakref.ref.
var weakref_methods = []PyMethodDef{
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias),
		MlFlags: METH_O | METH_CLASS,
		MlDoc:   "Weakrefs are generic over the type of the referenced object."},
}

// proxy_check_ref raises ReferenceError when obj, the referent of a
// proxy, is NULL (the proxy is dead).
func proxy_check_ref(ts *ThreadState, obj Value) bool {
	if obj.IsNULL() {
		PyErr_SetString(ts, PyExc_ReferenceError,
			"weakly-referenced object no longer exists")
		return false
	}
	return true
}

/* If a parameter is a proxy, check that it is still "live" and wrap it,
 * replacing the original value with the raw object.  Raises ReferenceError
 * if the param is a dead proxy.
 */
// orochi: C's macro returns NULL from the function that uses it; UNWRAP
// returns false instead.
func UNWRAP(ts *ThreadState, o *Value) bool {
	if PyWeakref_CheckProxy(*o) {
		*o = _PyWeakref_GET_REF(*o)
		if !proxy_check_ref(ts, *o) {
			return false
		}
	}
	return true
}

// WRAP_UNARY returns the slot that calls generic with the referent of its
// proxy argument.
func WRAP_UNARY(generic func(ts *ThreadState, o Value) Value) unaryfunc {
	return func(ts *ThreadState, proxy Value) Value {
		if !UNWRAP(ts, &proxy) {
			return NULL
		}
		return generic(ts, proxy)
	}
}

// WRAP_BINARY returns the slot that calls generic with its arguments,
// proxies replaced by their referents.
func WRAP_BINARY(generic func(ts *ThreadState, x, y Value) Value) binaryfunc {
	return func(ts *ThreadState, x, y Value) Value {
		if !UNWRAP(ts, &x) {
			return NULL
		}
		if !UNWRAP(ts, &y) {
			return NULL
		}
		return generic(ts, x, y)
	}
}

/* Note that the third arg needs to be checked for NULL since the tp_call
 * slot can receive NULL for this arg.
 */
func WRAP_TERNARY(generic func(ts *ThreadState, proxy, v, w Value) Value) ternaryfunc {
	return func(ts *ThreadState, proxy, v, w Value) Value {
		if !UNWRAP(ts, &proxy) {
			return NULL
		}
		if !UNWRAP(ts, &v) {
			return NULL
		}
		if !w.IsNULL() {
			if !UNWRAP(ts, &w) {
				return NULL
			}
		}
		return generic(ts, proxy, v, w)
	}
}

// WRAP_METHOD returns the method that calls the method special of the
// referent of its proxy.
func WRAP_METHOD(special string) func(ts *ThreadState, proxy Value) Value {
	return func(ts *ThreadState, proxy Value) Value {
		if !UNWRAP(ts, &proxy) {
			return NULL
		}
		return PyObject_CallMethodNoArgs(ts, proxy, internedValue(ts, special))
	}
}

/* direct slots */

// proxy_getattr is WRAP_BINARY(proxy_getattr, PyObject_GetAttr).
// orochi: tp_getattro takes the name as a *StrObject, which is not a
// proxy, so UNWRAP leaves it.
func proxy_getattr(ts *ThreadState, x Value, y *StrObject) Value {
	if !UNWRAP(ts, &x) {
		return NULL
	}
	return PyObject_GetAttr(ts, x, y.value())
}

var proxy_str = reprfunc(WRAP_UNARY(PyObject_Str)) // tp_str is a reprfunc

// proxy_call is WRAP_TERNARY(proxy_call, PyObject_Call). orochi: tp_call
// is a vectorcall here; the arguments, which C passes as a tuple and a
// dict that UNWRAP leaves as they are, go on unchanged.
func proxy_call(ts *ThreadState, proxy Value, args []Value, kwnames *TupleObject) Value {
	if !UNWRAP(ts, &proxy) {
		return NULL
	}
	return PyObject_Vectorcall(ts, proxy, args, kwnames)
}

// proxy_repr is repr(proxy).
func proxy_repr(ts *ThreadState, proxy Value) Value {
	obj := _PyWeakref_GET_REF(proxy)
	var repr Value
	if !obj.IsNULL() {
		repr = PyUnicode_FromFormat(ts,
			"<weakproxy at %p; to '%T' at %p>",
			proxy, obj, obj)
	} else {
		repr = PyUnicode_FromFormat(ts,
			"<weakproxy at %p; dead>",
			proxy)
	}
	return repr
}

// proxy_setattr sets (or, with NULL, deletes) the attribute name of the
// referent.
func proxy_setattr(ts *ThreadState, proxy Value, name *StrObject, value Value) int {
	obj := _PyWeakref_GET_REF(proxy)
	if !proxy_check_ref(ts, obj) {
		return -1
	}
	return PyObject_SetAttr(ts, obj, name.value(), value)
}

// proxy_richcompare compares the referents.
func proxy_richcompare(ts *ThreadState, proxy, v Value, op int) Value {
	if !UNWRAP(ts, &proxy) {
		return NULL
	}
	if !UNWRAP(ts, &v) {
		return NULL
	}
	return PyObject_RichCompare(ts, proxy, v, op)
}

/* number slots */
var (
	proxy_add        = WRAP_BINARY(PyNumber_Add)
	proxy_sub        = WRAP_BINARY(PyNumber_Subtract)
	proxy_mul        = WRAP_BINARY(PyNumber_Multiply)
	proxy_floor_div  = WRAP_BINARY(PyNumber_FloorDivide)
	proxy_true_div   = WRAP_BINARY(PyNumber_TrueDivide)
	proxy_mod        = WRAP_BINARY(PyNumber_Remainder)
	proxy_divmod     = WRAP_BINARY(PyNumber_Divmod)
	proxy_pow        = WRAP_TERNARY(PyNumber_Power)
	proxy_neg        = WRAP_UNARY(PyNumber_Negative)
	proxy_pos        = WRAP_UNARY(PyNumber_Positive)
	proxy_abs        = WRAP_UNARY(PyNumber_Absolute)
	proxy_invert     = WRAP_UNARY(PyNumber_Invert)
	proxy_lshift     = WRAP_BINARY(PyNumber_Lshift)
	proxy_rshift     = WRAP_BINARY(PyNumber_Rshift)
	proxy_and        = WRAP_BINARY(PyNumber_And)
	proxy_xor        = WRAP_BINARY(PyNumber_Xor)
	proxy_or         = WRAP_BINARY(PyNumber_Or)
	proxy_int        = WRAP_UNARY(PyNumber_Long)
	proxy_float      = WRAP_UNARY(PyNumber_Float)
	proxy_iadd       = WRAP_BINARY(PyNumber_InPlaceAdd)
	proxy_isub       = WRAP_BINARY(PyNumber_InPlaceSubtract)
	proxy_imul       = WRAP_BINARY(PyNumber_InPlaceMultiply)
	proxy_ifloor_div = WRAP_BINARY(PyNumber_InPlaceFloorDivide)
	proxy_itrue_div  = WRAP_BINARY(PyNumber_InPlaceTrueDivide)
	proxy_imod       = WRAP_BINARY(PyNumber_InPlaceRemainder)
	proxy_ipow       = WRAP_TERNARY(PyNumber_InPlacePower)
	proxy_ilshift    = WRAP_BINARY(PyNumber_InPlaceLshift)
	proxy_irshift    = WRAP_BINARY(PyNumber_InPlaceRshift)
	proxy_iand       = WRAP_BINARY(PyNumber_InPlaceAnd)
	proxy_ixor       = WRAP_BINARY(PyNumber_InPlaceXor)
	proxy_ior        = WRAP_BINARY(PyNumber_InPlaceOr)
	proxy_index      = WRAP_UNARY(PyNumber_Index)
	proxy_matmul     = WRAP_BINARY(PyNumber_MatrixMultiply)
	proxy_imatmul    = WRAP_BINARY(PyNumber_InPlaceMatrixMultiply)
)

// proxy_bool is bool(proxy).
func proxy_bool(ts *ThreadState, proxy Value) int {
	o := _PyWeakref_GET_REF(proxy)
	if !proxy_check_ref(ts, o) {
		return -1
	}
	return PyObject_IsTrue(ts, o)
}

/* sequence slots */

// proxy_contains is value in proxy.
func proxy_contains(ts *ThreadState, proxy, value Value) int {
	obj := _PyWeakref_GET_REF(proxy)
	if !proxy_check_ref(ts, obj) {
		return -1
	}
	return PySequence_Contains(ts, obj, value)
}

/* mapping slots */

// proxy_length is len(proxy).
func proxy_length(ts *ThreadState, proxy Value) int {
	obj := _PyWeakref_GET_REF(proxy)
	if !proxy_check_ref(ts, obj) {
		return -1
	}
	return PyObject_Length(ts, obj)
}

var proxy_getitem = WRAP_BINARY(PyObject_GetItem)

// proxy_setitem sets (or, with NULL, deletes) the item key of the
// referent.
func proxy_setitem(ts *ThreadState, proxy, key, value Value) int {
	obj := _PyWeakref_GET_REF(proxy)
	if !proxy_check_ref(ts, obj) {
		return -1
	}
	var res int
	if value.IsNULL() {
		res = PyObject_DelItem(ts, obj, key)
	} else {
		res = PyObject_SetItem(ts, obj, key, value)
	}
	return res
}

/* iterator slots */

// proxy_iter is iter(proxy).
func proxy_iter(ts *ThreadState, proxy Value) Value {
	obj := _PyWeakref_GET_REF(proxy)
	if !proxy_check_ref(ts, obj) {
		return NULL
	}
	return PyObject_GetIter(ts, obj)
}

// proxy_iternext is next(proxy).
func proxy_iternext(ts *ThreadState, proxy Value) Value {
	obj := _PyWeakref_GET_REF(proxy)
	if !proxy_check_ref(ts, obj) {
		return NULL
	}
	if !PyIter_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError,
			"Weakref proxy referenced a non-iterator '%.200s' object",
			Py_TYPE(obj).TpName)
		return NULL
	}
	return PyIter_Next(ts, obj)
}

var (
	proxy_bytes    = WRAP_METHOD("__bytes__")
	proxy_reversed = WRAP_METHOD("__reversed__")
)

// proxy_methods are the methods of weakref.ProxyType.
var proxy_methods = []PyMethodDef{
	{MlName: "__bytes__", MlMeth: methNoargs(proxy_bytes), MlFlags: METH_NOARGS},
	{MlName: "__reversed__", MlMeth: methNoargs(proxy_reversed), MlFlags: METH_NOARGS},
}

// proxy_as_number is the number protocol of the proxy types.
var proxy_as_number = PyNumberMethods{
	NbAdd:                   proxy_add,
	NbSubtract:              proxy_sub,
	NbMultiply:              proxy_mul,
	NbRemainder:             proxy_mod,
	NbDivmod:                proxy_divmod,
	NbPower:                 proxy_pow,
	NbNegative:              proxy_neg,
	NbPositive:              proxy_pos,
	NbAbsolute:              proxy_abs,
	NbBool:                  proxy_bool,
	NbInvert:                proxy_invert,
	NbLshift:                proxy_lshift,
	NbRshift:                proxy_rshift,
	NbAnd:                   proxy_and,
	NbXor:                   proxy_xor,
	NbOr:                    proxy_or,
	NbInt:                   proxy_int,
	NbFloat:                 proxy_float,
	NbInplaceAdd:            proxy_iadd,
	NbInplaceSubtract:       proxy_isub,
	NbInplaceMultiply:       proxy_imul,
	NbInplaceRemainder:      proxy_imod,
	NbInplacePower:          proxy_ipow,
	NbInplaceLshift:         proxy_ilshift,
	NbInplaceRshift:         proxy_irshift,
	NbInplaceAnd:            proxy_iand,
	NbInplaceXor:            proxy_ixor,
	NbInplaceOr:             proxy_ior,
	NbFloorDivide:           proxy_floor_div,
	NbTrueDivide:            proxy_true_div,
	NbInplaceFloorDivide:    proxy_ifloor_div,
	NbInplaceTrueDivide:     proxy_itrue_div,
	NbIndex:                 proxy_index,
	NbMatrixMultiply:        proxy_matmul,
	NbInplaceMatrixMultiply: proxy_imatmul,
}

// proxy_as_sequence is the sequence protocol of the proxy types.
var proxy_as_sequence = PySequenceMethods{
	SqLength:   proxy_length,
	SqContains: proxy_contains,
}

// proxy_as_mapping is the mapping protocol of the proxy types.
var proxy_as_mapping = PyMappingMethods{
	MpLength:       proxy_length,
	MpSubscript:    proxy_getitem,
	MpAssSubscript: proxy_setitem,
}

var weakref_Proxy_slots = TypeSlots{
	PyNumberMethods:   proxy_as_number,
	PySequenceMethods: proxy_as_sequence,
	PyMappingMethods:  proxy_as_mapping,
}

var weakref_CallableProxy_slots = TypeSlots{
	PyNumberMethods:   proxy_as_number,
	PySequenceMethods: proxy_as_sequence,
	PyMappingMethods:  proxy_as_mapping,
}

func init() {
	_PyWeakref_RefType = TypeObject{
		TpName:      "weakref.ReferenceType",
		TpBasicsize: 64, // sizeof(PyWeakReference)
		TpCall:      weakref_vectorcall,
		TpRepr:      weakref_repr,
		TpHash:      weakref_hash,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_HAVE_VECTORCALL | Py_TPFLAGS_BASETYPE,
		TpRichcompare: weakref_richcompare,
		TpMethods:     weakref_methods,
		TpMembers:     weakref_members,
		TpInit:        weakref___init__,
		TpNew:         weakref___new__,
		TpVectorcall:  weakref_type_vectorcall,
		layout:        layoutOf[PyWeakReference](0),
	}

	_PyWeakref_ProxyType = TypeObject{
		TpName:      "weakref.ProxyType",
		TpBasicsize: 64, // sizeof(PyWeakReference)
		TpRepr:      proxy_repr,
		TypeSlots:   &weakref_Proxy_slots,
		// Notice that tp_hash is intentionally omitted as proxies are "mutable" (when the reference dies).
		TpStr:         proxy_str,
		TpGetattro:    proxy_getattr,
		TpSetattro:    proxy_setattr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpRichcompare: proxy_richcompare,
		TpIter:        proxy_iter,
		TpIternext:    proxy_iternext,
		TpMethods:     proxy_methods,
		layout:        layoutOf[PyWeakReference](0),
	}

	_PyWeakref_CallableProxyType = TypeObject{
		TpName:        "weakref.CallableProxyType",
		TpBasicsize:   64, // sizeof(PyWeakReference)
		TpRepr:        proxy_repr,
		TypeSlots:     &weakref_CallableProxy_slots,
		TpCall:        proxy_call,
		TpStr:         proxy_str,
		TpGetattro:    proxy_getattr,
		TpSetattro:    proxy_setattr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpRichcompare: proxy_richcompare,
		TpIter:        proxy_iter,
		TpIternext:    proxy_iternext,
		layout:        layoutOf[PyWeakReference](0),
	}
	registerStaticType(&_PyWeakref_RefType)
	registerStaticType(&_PyWeakref_ProxyType)
	registerStaticType(&_PyWeakref_CallableProxyType)
}

// PyWeakref_NewRef returns a weak reference to ob with callback (NULL or
// None: none).
func PyWeakref_NewRef(ts *ThreadState, ob, callback Value) Value {
	wr := get_or_create_weakref(ts, &_PyWeakref_RefType, ob, callback)
	if wr == nil {
		return NULL
	}
	return wr.value()
}

// PyWeakref_NewProxy returns a weak proxy to ob with callback (NULL or
// None: none), callable when ob is.
func PyWeakref_NewProxy(ts *ThreadState, ob, callback Value) Value {
	typ := &_PyWeakref_ProxyType
	if PyCallable_Check(ob) {
		typ = &_PyWeakref_CallableProxyType
	}
	wr := get_or_create_weakref(ts, typ, ob, callback)
	if wr == nil {
		return NULL
	}
	return wr.value()
}

// PyWeakref_IsDead reports whether the weak reference ref is dead: 1, 0,
// or -1 with an exception set.
func PyWeakref_IsDead(ts *ThreadState, ref Value) int {
	if ref.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1
	}
	if !PyWeakref_Check(ref) {
		PyErr_Format(ts, PyExc_TypeError, "expected a weakref, got %T", ref)
		return -1
	}
	return b2i(_PyWeakref_IS_DEAD(ref))
}

// PyWeakref_GetRef sets *pobj to the referent of ref and returns 1, or
// sets it to NULL and returns 0 when ref is dead; it returns -1 with an
// exception set on error.
func PyWeakref_GetRef(ts *ThreadState, ref Value, pobj *Value) int {
	if ref.IsNULL() {
		*pobj = NULL
		PyErr_BadInternalCall(ts)
		return -1
	}
	if !PyWeakref_Check(ref) {
		*pobj = NULL
		PyErr_SetString(ts, PyExc_TypeError, "expected a weakref")
		return -1
	}
	*pobj = _PyWeakref_GET_REF(ref)
	return b2i(!(*pobj).IsNULL())
}

// PyWeakref_GetObject returns the referent of ref, or None when it is dead
// (deprecated since 3.13).
func PyWeakref_GetObject(ts *ThreadState, ref Value) Value {
	if ref.IsNULL() || !PyWeakref_Check(ref) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	obj := _PyWeakref_GET_REF(ref)
	if obj.IsNULL() {
		return Py_None
	}
	return obj // borrowed reference
}

// _PyWeakref_GET_REF returns the referent of the weak reference ref_obj,
// or NULL when it is dead.
func _PyWeakref_GET_REF(ref_obj Value) Value {
	ref := _PyWeakref_CAST(ref_obj)

	obj := ref.wrObject.Value()
	if obj == nil {
		// clear_weakref() was called (orochi: or Go has collected the
		// referent)
		return NULL
	}
	// orochi: Value() returned a strong pointer: _Py_TryIncref succeeds.
	// A referent with a weak list is a heap object, whose Value has N 0.
	return objectValue(obj)
}

// _PyWeakref_IS_DEAD reports whether the weak reference ref_obj is dead.
func _PyWeakref_IS_DEAD(ref_obj Value) bool {
	ref := _PyWeakref_CAST(ref_obj)
	// orochi: a cleared weak reference has the zero Pointer, whose Value
	// is nil, as is that of a weak pointer to a collected referent (C's
	// _is_dead()).
	return ref.wrObject.Value() == nil
}

/* Note that there's an inlined copy-paste of handle_callback() in gcmodule.c's
 * handle_weakrefs().
 */
func handle_callback(ts *ThreadState, ref *PyWeakReference, callback Value) {
	cbresult := PyObject_CallOneArg(ts, callback, ref.value())

	if cbresult.IsNULL() {
		PyErr_FormatUnraisable(ts, "Exception ignored while "+
			"calling weakref callback %R", callback)
	}
}

/* This function is called by the tp_dealloc handler to clear weak references.
 *
 * This iterates through the weak references for 'object' and calls callbacks
 * for those references which have one.  It returns when all callbacks have
 * been attempted.
 */
// orochi: no tp_dealloc calls it (there is no deallocation); it clears
// the weak references of the live object and calls their callbacks.
// There is no reference count to check. The work after the list is found
// is that of clear_callbacks and call_callbacks, which also run for the lists of the
// referents that Go collects.
func PyObject_ClearWeakRefs(ts *ThreadState, object Value) {
	if object.IsNULL() ||
		!_PyType_SUPPORTS_WEAKREFS(Py_TYPE(object)) {
		PyErr_BadInternalCall(ts)
		return
	}

	list := GET_WEAKREFS_LISTPTR(ts, object)
	if *list == nil {
		// Fast path for the common case
		return
	}
	calls := clear_callbacks(*list)
	for i, call := range calls {
		if ts.unwinds { // the callback before it had switched to another greenlet
			gcstate := &ts.interp.gc
			gcstate.weakrefMu.Lock()
			gcstate.weakrefCalls = append(gcstate.weakrefCalls, calls[i:]...)
			gcstate.weakrefMu.Unlock()
			return
		}
		call.run(ts)
	}
}

// weakrefCall is a weak reference that is cleared, and its callback.
type weakrefCall struct {
	ref, callback Value
	maker         uint32 // weakrefList.maker
	waited        bool   // for its package, as long as it may (weakrefwait.go)
}

// run calls the callback.
func (call weakrefCall) run(ts *ThreadState) {
	// orochi: see dropInterrupted (finalize.go).
	if PyCFunction_Check(call.callback) || !cancel_leave_out(ts) {
		exc := PyErr_GetRaisedException(ts)
		handle_callback(ts, _PyWeakref_CAST(call.ref), call.callback)
		PyErr_SetRaisedException(ts, exc)
	}
}

// clear_callbacks clears the weak references of list and returns those that have a
// callback: the part of PyObject_ClearWeakRefs after it finds the list, before the
// callbacks. orochi: runWeakrefQueue calls it for the list of each referent that Go
// has collected; a slice holds the weak references and their callbacks in place of
// the tuple.
func clear_callbacks(list *weakrefList) []weakrefCall {
	/* Remove the callback-less basic and proxy references, which always appear
	   at the head of the list.
	*/
	for done := false; !done; {
		head, _ := list.next(0)
		if head != nil && is_basic_ref_or_proxy(head) {
			var callback Value
			clear_weakref_lock_held(head, &callback)
		}
		head, _ = list.next(0)
		done = head == nil || !is_basic_ref_or_proxy(head)
	}

	/* Deal with non-canonical (subtypes or refs with callbacks) references. */
	num_weakrefs := 0
	for head, i := list.next(0); head != nil; head, i = list.next(i + 1) {
		num_weakrefs++
	}
	if num_weakrefs == 0 {
		return nil
	}

	tuple := make([]weakrefCall, 0, num_weakrefs)

	for done := false; !done; {
		var callback Value
		cur, _ := list.next(0)
		if cur != nil {
			clear_weakref_lock_held(cur, &callback)
			// orochi: _Py_TryIncref(cur) succeeds: next returned a live
			// weak reference.
			if !callback.IsNULL() {
				tuple = append(tuple, weakrefCall{ref: cur.value(), callback: callback, maker: list.maker})
			}
		}
		head, _ := list.next(0)
		done = head == nil
	}

	return tuple
}

// PyUnstable_Object_ClearWeakRefsNoCallbacks clears the weak references to
// obj without calling their callbacks.
func PyUnstable_Object_ClearWeakRefsNoCallbacks(ts *ThreadState, obj Value) {
	if _PyType_SUPPORTS_WEAKREFS(Py_TYPE(obj)) {
		_PyWeakref_ClearWeakRefsNoCallbacks(ts, obj)
	}
}

/* This function is called by _PyStaticType_Dealloc() to clear weak references.
 *
 * This is called at the end of runtime finalization, so we can just
 * wipe out the type's weaklist.  We don't bother with callbacks
 * or anything else.
 */
func _PyStaticType_ClearWeakRefs(interp *Interpreter, typ *TypeObject) {
	list := _PyStaticType_GET_WEAKREFS_LISTPTR(interp, typ)
	for {
		head, _ := (*list).next(0)
		if head == nil {
			break
		}
		_PyWeakref_ClearRef(head)
	}
}

// _PyWeakref_ClearWeakRefsNoCallbacks clears all the weak references to obj
// but leaves their callbacks uncalled and intact.
func _PyWeakref_ClearWeakRefsNoCallbacks(ts *ThreadState, obj Value) {
	/* Modeled after GET_WEAKREFS_LISTPTR().

	   This is never triggered for static types so we can avoid the
	   (slightly) more costly _PyObject_GET_WEAKREFS_LISTPTR(). */
	list := _PyObject_GET_WEAKREFS_LISTPTR_FROM_OFFSET(obj)
	for {
		head, _ := (*list).next(0)
		if head == nil {
			break
		}
		_PyWeakref_ClearRef(head)
	}
}

// _PyWeakref_IsDead reports whether the weak reference weakref is dead.
func _PyWeakref_IsDead(weakref Value) bool {
	return _PyWeakref_IS_DEAD(weakref)
}

// The rest is orochi's: the lists' cleanups and the queue of the lists
// whose referents Go has collected (see the file's comment).

// newWeakrefList returns the new, empty list of the weak references to
// obj, made with the first of them.
func newWeakrefList(ts *ThreadState, obj Value) *weakrefList {
	list := &weakrefList{interp: interpreterWeakPointer(ts.interp)}
	list.refs = list.first[:0]
	return list
}

// setHasCallbacks records that a weak reference to obj with callback joined l,
// the list of obj. The first time, obj gets a cleanup, which queues the list
// to its interpreter once Go has found obj unreachable. The first time that a
// program can see what the callback does (quietWeakrefCallback), the list
// counts among those of the interpreter whose callbacks a collection can still
// run (callbackLists), until the cleanup. Static types, which every interpreter
// shares and Go never collects, get none (their lists are per interpreter). A
// list without callbacks needs no cleanup, which costs as much as the weak
// reference itself.
func (l *weakrefList) setHasCallbacks(ts *ThreadState, obj, callback Value) {
	if PyType_Check(obj) && asType(obj).TpFlags&_Py_TPFLAGS_STATIC_BUILTIN != 0 {
		l.hasCallbacks.Store(true)
		return
	}
	if (!l.counted.Load() || l.early.Load()) && !quietWeakrefCallback(ts, callback) {
		early := earlyWeakrefCallback(ts, callback)
		if interp := l.interp.Value(); interp == nil {
		} else if l.counted.CompareAndSwap(false, true) {
			interp.gc.callbackLists.Add(1)
			if early {
				l.early.Store(true)
				interp.gc.earlyLists.Add(1)
			}
			weakrefListCounted(ts, obj)
		} else if !early && l.early.CompareAndSwap(true, false) {
			interp.gc.earlyLists.Add(-1)
		}
	}
	if !l.hasCallbacks.Load() {
		l.maker = uint32(ts.id)
		if asyncgenYoung(obj) && !l.counted.Load() {
			l.waits = true
			return
		}
		l.addCleanup(obj.O)
	}
	runtime.KeepAlive(obj.O)
}

// addCleanup gives obj, the referent of l, the cleanup that queues l.
func (l *weakrefList) addCleanup(obj *Object) {
	l.waits = false
	if l.hasCallbacks.CompareAndSwap(false, true) {
		runtime.AddCleanup(obj, weakrefListCleanup, l)
	}
}

// interpreterWeakPointer returns a weak pointer to interp, made once.
func interpreterWeakPointer(interp *Interpreter) weak.Pointer[Interpreter] {
	gcstate := &interp.gc
	if gcstate.interpWeak == (weak.Pointer[Interpreter]{}) {
		gcstate.interpWeak = weak.Make(interp)
	}
	return gcstate.interpWeak
}

// weakrefListCleanup is the cleanup of the referent of list, which Go
// runs on a goroutine of its own once the referent is unreachable. It must
// not run Python code: it queues the list to its interpreter, when the
// list has weak references with callbacks, and schedules a collection
// (_Py_ScheduleGC) on each thread state of the interpreter.
func weakrefListCleanup(list *weakrefList) {
	if list.hasCallbacks.Load() {
		run_guard_of(list.interp, list.collected)
	}
}

func (list *weakrefList) collected() {
	interp := list.interp.Value()
	if interp == nil {
		return
	}
	gcstate := &interp.gc
	gcstate.weakrefMu.Lock()
	gcstate.weakrefPending = append(gcstate.weakrefPending, list)
	gcstate.weakrefMu.Unlock()
	if list.counted.Load() {
		if list.early.Load() {
			gcstate.earlyLists.Add(-1)
		}
		gcstate.callbackLists.Add(-1)
	}
	scheduleGCAll(interp)
}

// runPendingWeakrefCallbacks clears the weak references of the lists that
// the cleanups of collected referents have queued and calls their
// callbacks, on ts, the thread of their interpreter (_Py_RunGC and
// gc.collect() call it). A callback can itself reach an eval-breaker check
// and so _Py_RunGC again; that nested call returns while this one runs.
// The lists queued meanwhile are drained here, in order but without the
// unbounded Python recursion that running each batch inside the previous
// callback caused.
func runPendingWeakrefCallbacks(ts *ThreadState) { runWeakrefQueue(ts, false, true) }

// runWeakrefQueue is runPendingWeakrefCallbacks. With yield it stops before
// the next callback when a signal has arrived whose handler ts is to run
// (_Py_RunGC): those that are left stay queued. Without now a callback waits
// while its package is on the stack (weakrefwait.go).
func runWeakrefQueue(ts *ThreadState, yield, now bool) {
	if ts.unwinds {
		return // as runQueue (finalize.go)
	}
	gcstate := &ts.interp.gc
	gcstate.weakrefMu.Lock()
	waits := &gcstate.weakrefWaits
	if gcstate.weakrefRunning || len(gcstate.weakrefPending)+len(gcstate.weakrefCalls) == 0 &&
		!(waits.ready() || now && len(waits.calls) != 0) {
		gcstate.weakrefMu.Unlock()
		return
	}
	gcstate.weakrefRunning = true
	if calls := waits.take(now); calls != nil {
		gcstate.weakrefCalls = append(calls, gcstate.weakrefCalls...)
	}
	gcstate.weakrefPass++
	ts.weakrefPass = gcstate.weakrefPass
	gcstate.weakrefMu.Unlock()
	defer gcstate.endWeakrefPass(ts)
	// orochi: their steps are counted apart (steps.go).
	steps_enter_collector(ts)
	interrupted := ts.lateFrame
	ts.lateFrame = ts.currentFrame
	defer func() {
		ts.lateFrame = interrupted
		steps_leave_collector(ts)
	}()
	var places weakrefPlaces
	for {
		if yield && signalHandlersPending(ts) {
			with_lock(&gcstate.weakrefMu, waits.settle)
			return
		}
		gcstate.weakrefMu.Lock()
		if len(gcstate.weakrefCalls) != 0 {
			call := gcstate.weakrefCalls[0]
			gcstate.weakrefCalls[0] = weakrefCall{}
			gcstate.weakrefCalls = gcstate.weakrefCalls[1:]
			gcstate.weakrefMu.Unlock()
			if import_lockGone(ts, call) {
				continue
			}
			if !now {
				if pkg := places.inside(ts, &call); pkg != "" {
					gcstate.weakrefMu.Lock()
					gcstate.waitWeakrefCall(ts.interp, call, pkg)
					gcstate.weakrefMu.Unlock()
					continue
				}
			}
			call.run(ts)
			if ts.weakrefPass == 0 { // endWeakrefPass
				if idle_queued(ts.interp) {
					_Py_ScheduleGC(ts)
				}
				return
			}
			continue
		}
		gcstate.weakrefCalls = nil
		if len(gcstate.weakrefPending) == 0 {
			waits.settle()
			ready := waits.ready() // a frame of a callback ended, or the timer
			gcstate.weakrefMu.Unlock()
			if ready {
				_Py_ScheduleGC(ts)
			}
			return
		}
		list := gcstate.weakrefPending[0]
		gcstate.weakrefPending[0] = nil
		gcstate.weakrefPending = gcstate.weakrefPending[1:]
		gcstate.weakrefMu.Unlock()
		calls := clear_callbacks(list)
		gcstate.weakrefMu.Lock()
		gcstate.weakrefCalls = append(gcstate.weakrefCalls, calls...)
		gcstate.weakrefMu.Unlock()
	}
}

// endWeakrefPass ends the pass of ts over the callbacks: at its end, or when a
// callback switches to another greenlet, as endPass does (finalize.go).
func (gcstate *_gc_runtime_state) endWeakrefPass(ts *ThreadState) {
	if ts.weakrefPass == 0 {
		return
	}
	gcstate.weakrefMu.Lock()
	if gcstate.weakrefPass == ts.weakrefPass {
		gcstate.weakrefRunning = false
	}
	gcstate.weakrefMu.Unlock()
	ts.weakrefPass = 0
}

// dropPendingWeakrefCallbacks drops the callbacks in Python code that wait for
// runWeakrefQueue (dropInterrupted in finalize.go).
func dropPendingWeakrefCallbacks(interp *Interpreter) {
	gcstate := &interp.gc
	gcstate.weakrefMu.Lock()
	defer gcstate.weakrefMu.Unlock()
	if gcstate.weakrefRunning {
		return
	}
	gcstate.weakrefWaits.calls = nil // all in Python code
	gcstate.weakrefWaits.settle()
	gcstate.weakrefCalls = slices.DeleteFunc(gcstate.weakrefCalls, func(call weakrefCall) bool { return !PyCFunction_Check(call.callback) })
	for _, list := range gcstate.weakrefPending {
		for _, ref := range list.refs {
			if wr := ref.Value(); wr != nil && !wr.wrCallback.IsNULL() && !PyCFunction_Check(wr.wrCallback) {
				wr.wrCallback = NULL
			}
		}
	}
}

// weakrefListHead returns the head of obj's list of weak references, or
// NULL when the list is empty: the value of __weakref__ (subtype_getweakref
// in typeobject.go). orochi: the head is the first weak reference of the
// list that Go has not collected.
func weakrefListHead(ts *ThreadState, obj Value) Value {
	head, _ := (*_PyObject_GET_WEAKREFS_LISTPTR(ts, obj)).next(0)
	if head == nil {
		return NULL
	}
	return head.value()
}
