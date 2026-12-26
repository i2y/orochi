// The host types: heap types whose instances refer to Go values of the
// program that embeds orochi (the root package's Class, class.go), and the
// scope of those references on a thread state. The vm never looks at the
// Go value: an instance is the host's struct, which starts with Object, and
// the type's descriptors and slots are functions of the host, which check
// the instance (its class and its binding) before they look inside it.
//
// orochi: CPython has no counterpart. PyType_FromHostSpec takes the steps
// of PyType_FromMetaclass that its spec needs, as PyType_FromModuleAndSpec
// and structseq_type_from_spec do, and gives a mapping type the mixin
// methods of _collections_abc.Mapping or MutableMapping, as a class that
// derives from the ABC gets them.

package vm

import (
	"slices"
	"unsafe"
)

/* ----- the scope of the host's bindings on a thread state */

// HostScope is the scope of the bindings that the host makes on a thread
// state (PyThreadState_HostScope): they end together when the scope ends,
// at the end of the thread state's Run or of its Python thread
// (PyThreadState_Clear), or when the host ends it
// (PyThreadState_EndHostScope). Ending a scope is one store: an instance
// tests Ended when it is used. Only the thread that holds the GIL reads or
// writes a scope.
type HostScope struct{ ended bool }

// Ended reports whether the scope s has ended.
func (s *HostScope) Ended() bool { return s.ended }

// PyThreadState_HostScope returns the host scope of ts. It makes one when
// ts has none: at the first call, and at the first call after the last
// scope of ts ended.
func PyThreadState_HostScope(ts *ThreadState) *HostScope {
	s := ts.hostScope
	if s == nil {
		s = new(HostScope)
		ts.hostScope = s
	}
	return s
}

// PyThreadState_EndHostScope ends the host scope of ts, if it has one, and
// the bindings in it. The next PyThreadState_HostScope makes a new scope.
func PyThreadState_EndHostScope(ts *ThreadState) {
	if s := ts.hostScope; s != nil {
		s.ended = true
		ts.hostScope = nil
	}
}

/* ----- host types */

// NewHostLayout returns a layout of host instances, structs T that start
// with Object, whose types keep host: what HostTypeData returns for them.
// The host makes one layout for each of its classes, once, and gives it to
// every type of the class (HostTypeSpec.Layout); the types share it, so it
// must not change.
func NewHostLayout[T any](host any) *Layout {
	if host == nil {
		panic("orochi: NewHostLayout: nil host")
	}
	l := layoutOf[T](0)
	l.host = host
	return l
}

// HostTypeData returns what the host keeps with t (NewHostLayout), or nil
// when t is not a host type. It reads only the type, so it is safe for any
// object's type: the host calls it on Py_TYPE(obj) to check that obj is one
// of its instances before it converts obj to its struct.
func HostTypeData(t *TypeObject) any {
	if l := t.layout; l != nil {
		return l.host
	}
	return nil
}

// HostTypeSpec describes a host type (PyType_FromHostSpec).
type HostTypeSpec struct {
	Name   string // __name__ and __qualname__
	Module string // __module__; for "builtins", tp_name is Name alone
	Doc    string // __doc__, or None when empty
	// Basicsize is the size of an instance (__basicsize__). It is larger
	// than object's, so that object.__getstate__ refuses to pickle an
	// instance (object_getstate_default).
	Basicsize int
	// Layout is the layout of the instances (NewHostLayout).
	Layout *Layout

	// Getset are the attributes of the instances, and Methods their
	// methods, in the order of the type's dict.
	Getset  []PyGetSetDef
	Methods []PyMethodDef
	// Attrs are other attributes of the type, in the order of its dict,
	// after Methods and Getset: the coroutine functions that are its asynchronous
	// methods (PyHostFunction_New).
	Attrs []HostTypeAttr

	// Mapping, when it is not nil, makes the instances mappings.
	Mapping *HostMapping

	// Sequence makes the instances sequences. SqLength, SqItem and MpSubscript, and
	// MpAssSubscript if they can be changed, are among Slots.
	Sequence bool

	// Slots, if it is not nil, sets slots of the method suites, but for those
	// that Mapping sets.
	Slots func(*TypeSlots)
	// Richcompare, Hash, Iter, Iternext and Call are tp_richcompare, tp_hash,
	// tp_iter, tp_iternext and tp_call, or nil. With Richcompare and without Hash
	// the instances have no hash, as for a class of Python. With Iternext and
	// without Iter an instance is its own iterator, and with Sequence and without
	// Iter an iterator goes over the items.
	Richcompare func(ts *ThreadState, self, other Value, op int) Value
	Hash        func(ts *ThreadState, self Value) Py_hash_t
	Iter        func(ts *ThreadState, self Value) Value
	Iternext    func(ts *ThreadState, self Value) Value
	Call        func(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value
	// Buffer returns the memory that self lends (hostGetbuffer), or false with an
	// exception set. It is nil when the instances have no buffer.
	Buffer func(ts *ThreadState, self Value) (HostBuffer, bool)

	// Repr is tp_repr, or nil for object's.
	Repr ReprFunc
	// New is tp_new. When it is nil, Python code cannot make instances
	// (Py_TPFLAGS_DISALLOW_INSTANTIATION).
	New NewFunc
}

// HostTypeAttr is an attribute of a host type.
type HostTypeAttr struct {
	Name  string
	Value Value
}

// HostMapping is the mapping protocol of a host type: the functions that
// its slots call. Each fails with an exception set: -1, or false for Keys.
// Get, Len and Keys are required.
type HostMapping struct {
	// Get returns self[key] and 1, or NULL and 0 when self has no key key:
	// mp_subscript then raises KeyError(key), and sq_contains answers
	// false. (It returns the value, rather than store it through a
	// pointer, so that the call allocates nothing.)
	Get func(ts *ThreadState, self, key Value) (Value, int)
	// Len returns len(self).
	Len func(ts *ThreadState, self Value) int
	// Keys returns the keys of self, in order: what an iterator of self
	// goes over, from a snapshot that iter() takes.
	Keys func(ts *ThreadState, self Value) ([]Value, bool)
	// Set sets self[key] to value. Without it, assignment raises
	// TypeError, as for a mappingproxy.
	Set func(ts *ThreadState, self, key, value Value) int
	// Delete deletes self[key] and returns 1, or returns 0 when self has no
	// key key (KeyError(key)). Without it, del raises TypeError.
	Delete func(ts *ThreadState, self, key Value) int
}

// The mixin methods that a host mapping copies from _collections_abc, as a
// class that derives from Mapping or MutableMapping inherits them.
// MutableMapping.pop compares its default with self.__marker, so the
// mutable mapping takes the marker too.
var (
	hostMappingMixins        = []string{"get", "keys", "items", "values", "__eq__"}
	hostMutableMappingMixins = []string{"pop", "popitem", "clear", "update", "setdefault", "_MutableMapping__marker"}
	hostSequenceMixins       = []string{"index", "count"}
)

// PyType_FromHostSpec returns a new host type of the interpreter of ts
// made from spec, or nil with an exception set.
//
// The type is a heap type whose base is object, made with the steps of
// PyType_FromMetaclass(NULL, NULL, spec, NULL) (see PyType_FromModuleAndSpec).
// Its instances have no __dict__ and no weak references. It is not
// subclassable (no Py_TPFLAGS_BASETYPE) and is immutable
// (Py_TPFLAGS_IMMUTABLETYPE, which also refuses __class__ assignment), and
// without New Python code cannot make instances
// (Py_TPFLAGS_DISALLOW_INSTANTIATION). Its dict holds the descriptors of
// Getset and Methods, the values of Attrs, __module__ and __doc__, __new__
// with New, and __repr__ with Repr.
//
// With a Mapping, the type has mp_subscript, mp_length, sq_contains,
// tp_iter and, when Set or Delete is set, mp_ass_subscript, with their slot
// wrappers in its dict; __hash__ is None, as Mapping's class body sets it,
// and the type has Py_TPFLAGS_MAPPING. The dict gets the mixin methods of
// _collections_abc.Mapping that it lacks (get, keys, items, values and
// __eq__), and those of MutableMapping when Set and Delete are both set
// (pop, popitem, clear, update and setdefault); the type is registered as a
// virtual subclass of that ABC. Iteration goes over a snapshot of Keys
// that iter() takes, and fails, as a dict's does, when len() changes.
//
// With Sequence, the type has Py_TPFLAGS_SEQUENCE, the mixin methods index and
// count of _collections_abc.Sequence, unless the dict has them, and is registered
// as a virtual subclass of that ABC.
//
// gc.get_referents of an instance gives the type alone
// (gcTraverseObject): the rest of the instance is the host's.
func PyType_FromHostSpec(ts *ThreadState, spec *HostTypeSpec) *TypeObject {
	if spec.Name == "" || spec.Layout == nil || spec.Layout.host == nil ||
		spec.Basicsize <= PyBaseObject_Type.TpBasicsize {
		PyErr_BadInternalCall(ts)
		return nil
	}
	m := spec.Mapping
	if m != nil && (m.Get == nil || m.Len == nil || m.Keys == nil) {
		PyErr_BadInternalCall(ts)
		return nil
	}
	module := spec.Module
	if module == "" {
		module = "builtins"
	}
	tpName := spec.Name
	if module != "builtins" {
		tpName = module + "." + spec.Name
	}
	htName := asStr(PyUnicode_FromString(spec.Name))

	bases := asTuple(PyTuple_Pack(typeValue(&PyBaseObject_Type)))
	metaclass := _PyType_CalculateMetaclass(ts, &PyType_Type, bases)
	if metaclass == nil {
		return nil
	}
	base := find_best_base(ts, bases)
	if base == nil {
		return nil
	}

	resValue := PyType_GenericAlloc(ts, metaclass, 0)
	if resValue.IsNULL() {
		return nil
	}
	typ := asType(resValue)
	flags := uint64(Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE)
	if spec.New == nil {
		flags |= Py_TPFLAGS_DISALLOW_INSTANTIATION
	}
	if m != nil {
		flags |= Py_TPFLAGS_MAPPING
	}
	if spec.Sequence {
		flags |= Py_TPFLAGS_SEQUENCE
	}
	typ.TpFlags = flags | Py_TPFLAGS_HEAPTYPE
	typ.HtModule = valueRef{}
	typ.TpBase = base
	typ.TpBases = bases
	typ.HtQualname = htName
	typ.HtName = htName
	typ.TpName = tpName
	typ.TpDoc = spec.Doc
	typ.TpBasicsize = spec.Basicsize
	typ.TpItemsize = 0

	typ.TpGetset = append([]PyGetSetDef(nil), spec.Getset...)
	typ.TpMethods = append([]PyMethodDef(nil), spec.Methods...)
	typ.TpRepr = spec.Repr
	typ.TpNew = spec.New
	if m != nil {
		hostMappingSlots(typ, m)
	}
	hostProtocolSlots(typ, spec)
	typ.layout = spec.Layout
	typ.TpWeaklistoffset = 0
	typ.TpDictoffset = 0

	if PyType_Ready(ts, typ) < 0 {
		return nil
	}

	dict := lookup_tp_dict(ts, typ)
	if PyDict_SetItem(ts, dict.value(), _Py_ID.__module__.value(), PyUnicode_FromString(module)) < 0 {
		return nil
	}
	for _, a := range spec.Attrs {
		if PyDict_SetItem(ts, dict.value(), PyUnicode_InternFromString(ts, a.Name).value(), a.Value) < 0 {
			return nil
		}
	}
	if len(spec.Attrs) != 0 {
		PyType_Modified(ts, typ)
	}
	switch {
	case m != nil && m.Set != nil && m.Delete != nil:
		if hostMixin(ts, typ, "MutableMapping", hostMappingMixins, hostMutableMappingMixins) < 0 {
			return nil
		}
	case m != nil:
		if hostMixin(ts, typ, "Mapping", hostMappingMixins) < 0 {
			return nil
		}
	case spec.Sequence:
		if hostMixin(ts, typ, "Sequence", hostSequenceMixins) < 0 {
			return nil
		}
	}
	return typ
}

// hostProtocolSlots gives typ the slots of spec's protocols other than Mapping.
func hostProtocolSlots(typ *TypeObject, spec *HostTypeSpec) {
	if spec.Sequence {
		typ.TpIter = PySeqIter_New
		typ.OwnSlots().SqContains = func(ts *ThreadState, self, value Value) int {
			return _PySequence_IterSearch(ts, self, value, PY_ITERSEARCH_CONTAINS)
		}
	}
	if spec.Slots != nil {
		spec.Slots(typ.OwnSlots())
	}
	if spec.Buffer != nil {
		typ.OwnSlots().BfGetbuffer = hostGetbuffer(spec.Buffer)
	}
	if spec.Richcompare != nil {
		typ.TpRichcompare = spec.Richcompare
	}
	if spec.Hash != nil {
		typ.TpHash = spec.Hash
	}
	if spec.Call != nil {
		typ.TpCall = spec.Call
	}
	if spec.Iternext != nil {
		typ.TpIter = PyObject_SelfIter
		next, calls := spec.Iternext, 0
		typ.TpIternext = func(ts *ThreadState, self Value) Value {
			// A loop of Go code over an iterator without an end has no other
			// check, as for iter_iternext. The GIL guards the count.
			if calls++; calls&1023 == 0 && _PyIter_CheckBounds(ts, 1024) != 0 {
				return NULL
			}
			return next(ts, self)
		}
	}
	if spec.Iter != nil {
		typ.TpIter = spec.Iter
	}
}

// hostMappingSlots gives typ the mapping slots of m.
func hostMappingSlots(typ *TypeObject, m *HostMapping) {
	get, length, keys, set, del := m.Get, m.Len, m.Keys, m.Set, m.Delete
	typ.OwnSlots().MpLength = length
	typ.OwnSlots().MpSubscript = func(ts *ThreadState, self, key Value) Value {
		value, r := get(ts, self, key)
		switch r {
		case 1:
			return value
		case 0:
			_PyErr_SetKeyError(ts, key)
		}
		return NULL
	}
	typ.OwnSlots().SqContains = func(ts *ThreadState, self, key Value) int {
		_, r := get(ts, self, key)
		return r
	}
	if set != nil || del != nil {
		typ.OwnSlots().MpAssSubscript = func(ts *ThreadState, self, key, value Value) int {
			if value.IsNULL() {
				if del == nil {
					PyErr_Format(ts, PyExc_TypeError, "'%.200s' object does not support item deletion", Py_TYPE(self).TpName)
					return -1
				}
				switch del(ts, self, key) {
				case 1:
					return 0
				case 0:
					_PyErr_SetKeyError(ts, key)
				}
				return -1
			}
			if set == nil {
				PyErr_Format(ts, PyExc_TypeError, "'%.200s' object does not support item assignment", Py_TYPE(self).TpName)
				return -1
			}
			return set(ts, self, key, value)
		}
	}
	typ.TpIter = func(ts *ThreadState, self Value) Value {
		k, ok := keys(ts, self)
		if !ok {
			return NULL
		}
		return valueOf(&hostMappingIterObject{
			Object:  Object{ObType: &hostMappingIter_Type},
			mapping: self,
			keys:    k,
			length:  len(k),
		})
	}
	// Mapping's class body sets __hash__ to None.
	typ.TpHash = PyObject_HashNotImplemented
}

// hostMixin copies to the dict of typ those of the mixin methods that it lacks
// from the class name of _collections_abc, and registers typ as a virtual subclass
// of that ABC.
func hostMixin(ts *ThreadState, typ *TypeObject, name string, mixins ...[]string) int {
	names := slices.Concat(mixins...)
	abc := PyImport_ImportModuleAttrString(ts, "_collections_abc", name)
	if abc.IsNULL() {
		return -1
	}
	if !PyType_Check(abc) {
		PyErr_Format(ts, PyExc_TypeError, "_collections_abc.%s is not a class", name)
		return -1
	}
	dict := lookup_tp_dict(ts, typ).value()
	for _, n := range names {
		key := PyUnicode_InternFromString(ts, n)
		r := PyDict_Contains(ts, dict, key.value())
		if r < 0 {
			return -1
		}
		if r > 0 {
			// The slots of the protocol, and the declared methods, come
			// first, as they would in a class that derives from the ABC.
			continue
		}
		mixin := _PyType_Lookup(ts, asType(abc), key)
		if mixin.IsNULL() {
			PyErr_Format(ts, PyExc_TypeError, "_collections_abc.%s has no %s", name, n)
			return -1
		}
		if PyDict_SetItem(ts, dict, key.value(), mixin) < 0 {
			return -1
		}
		// __eq__ takes tp_richcompare, as type_setattro would make it.
		if update_slot(ts, typ, key) < 0 {
			return -1
		}
	}
	PyType_Modified(ts, typ)
	register := PyUnicode_InternFromString(ts, "register")
	if PyObject_CallMethodOneArg(ts, abc, register.value(), typeValue(typ)).IsNULL() {
		return -1
	}
	return 0
}

/* ----- the iterator of a host mapping */

// hostMappingIterObject is an iterator of a host mapping: a snapshot of its
// keys that iter() took. As dict's iterator does, each __next__ compares
// the length of the mapping with the length at the start, the length of
// the snapshot, and raises RuntimeError when they differ.
type hostMappingIterObject struct {
	Object
	mapping Value // NULL once the iterator is exhausted
	keys    []Value
	index   int
	// length is the length at the start, or -1 once the mapping changed
	// size, so that the error stays (di_used = -1 in dictobject.c).
	length int
}

// hostMappingIter_Type is the type of the iterators of host mappings.
var hostMappingIter_Type TypeObject

func init() {
	hostMappingIter_Type = TypeObject{
		TpName:      "mapping_iterator",
		TpBasicsize: int(unsafe.Sizeof(hostMappingIterObject{})),
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  hostmappingiter_next,
		layout:      layoutOf[hostMappingIterObject](0),
	}
	registerStaticType(&hostMappingIter_Type)
}

func hostmappingiter_next(ts *ThreadState, self Value) Value {
	it := cast[hostMappingIterObject](self.O)
	m := it.mapping
	if m.IsNULL() {
		return NULL
	}
	n := PyObject_Size(ts, m)
	if n < 0 {
		return NULL
	}
	if n != it.length {
		name := Py_TYPE(m).TpName
		if ht := Py_TYPE(m).HtName; ht != nil {
			name = PyUnicode_AsUTF8(ht)
		}
		PyErr_SetString(ts, PyExc_RuntimeError, name+" changed size during iteration")
		it.length = -1 // Make this state sticky
		return NULL
	}
	if it.index >= len(it.keys) {
		it.mapping = NULL
		it.keys = nil
		return NULL
	}
	key := it.keys[it.index]
	it.index++
	return key
}
