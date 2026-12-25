// The module asyncpg.protocol.record: Record, the row of a result, its
// descriptor and its iterators.
//
// orochi: written from the behavior of the compiled module (the module is in C
// in asyncpg, record/recordobj.c). The memory of a Record is a Go slice, inline
// in the object for a few items.

package asyncpg

import (
	"github.com/i2y/orochi/internal/vm"
)

type recordState struct {
	recordClass, descriptorClass     *vm.TypeObject
	recordIterClass, recordItemsIter *vm.TypeObject
}

// recordDescriptor is RecordDescriptor: the names of the columns, and the
// mapping from a name to the index of its column.
type recordDescriptor struct {
	vm.Object
	mapping Value
	keys    *vm.TupleObject
}

// record is Record. An item is NULL only in a record that Python code has made
// with RecordDescriptor.make_record.
type record struct {
	vm.Object
	desc  *recordDescriptor
	items []Value
}

type recordWith[A any] struct {
	record
	room A
}

func newRecordWith[A any]() *recordWith[A] { return &recordWith[A]{} }

// newRecord makes a record of n items, which are NULL. class is Record or a
// class that derives from it.
func newRecord(ts *TS, class *vm.TypeObject, desc *recordDescriptor, n int) *record {
	var r *record
	if class != stateOf(ts).recordClass {
		v := vm.PyType_GenericAlloc(ts, class, 0)
		if v.IsNULL() {
			return nil
		}
		r = vm.ObjectOf[record](v)
		r.items = make([]Value, n)
	} else {
		switch {
		case n == 1:
			x := newRecordWith[[1]Value]()
			r, x.items = &x.record, x.room[:]
		case n == 2:
			x := newRecordWith[[2]Value]()
			r, x.items = &x.record, x.room[:]
		case n <= 4:
			x := newRecordWith[[4]Value]()
			r, x.items = &x.record, x.room[:n:n]
		case n <= 7:
			x := newRecordWith[[7]Value]()
			r, x.items = &x.record, x.room[:n:n]
		case n <= 10:
			x := newRecordWith[[10]Value]()
			r, x.items = &x.record, x.room[:n:n]
		default:
			r = &record{items: make([]Value, n)}
		}
		r.ObType = class
	}
	r.desc = desc
	return r
}

// checkRecordClass says whether class can be the class of a record.
func checkRecordClass(ts *TS, class *vm.TypeObject) bool {
	if class.TpFlags&vm.Py_TPFLAGS_HAVE_GC == 0 {
		typeError(ts, "record subclass is not tracked by GC")
		return false
	}
	if !vm.PyType_IsSubtype(class, stateOf(ts).recordClass) {
		typeError(ts, "record_class is expected to be a subclass of asyncpg.Record, got %R", vm.TypeValue(class))
		return false
	}
	return true
}

func isRecord(ts *TS, v Value) bool { return vm.PyObject_TypeCheck(v, stateOf(ts).recordClass) }

func orNone(v Value) Value {
	if v.IsNULL() {
		return vm.Py_None
	}
	return v
}

// tuple returns the items as a tuple.
func (r *record) tuple() Value {
	for _, v := range r.items {
		if v.IsNULL() {
			items := make([]Value, len(r.items))
			for i, v := range r.items {
				items[i] = orNone(v)
			}
			return vm.PyTuple_FromSlice(items)
		}
	}
	return vm.PyTuple_FromSlice(r.items[:len(r.items):len(r.items)])
}

// lookup returns the item with the name key. found is false without an
// exception when there is none.
func (r *record) lookup(ts *TS, key Value) (v Value, found bool) {
	index := vm.PyObject_GetItem(ts, r.desc.mapping, key)
	if index.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return vm.NULL, false
	}
	i := -1
	if vm.PyIndex_Check(index) {
		if i = vm.PyNumber_AsSsize_t(ts, index, vm.PyExc_IndexError); i == -1 {
			vm.X_PyErr_Clear(ts)
		}
	}
	if i < 0 || i >= len(r.items) {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "invalid record descriptor")
		return vm.NULL, false
	}
	return orNone(r.items[i]), true
}

func (r *record) item(ts *TS, i int) Value {
	if i < 0 || i >= len(r.items) {
		vm.PyErr_SetString(ts, vm.PyExc_IndexError, "record index out of range")
		return vm.NULL
	}
	return orNone(r.items[i])
}

func recordSubscript(ts *TS, self, key Value) Value {
	r := vm.ObjectOf[record](self)
	if vm.PyIndex_Check(key) {
		i := vm.PyNumber_AsSsize_t(ts, key, vm.PyExc_IndexError)
		if i == -1 && vm.PyErr_Occurred(ts) != nil {
			return vm.NULL
		}
		if i < 0 {
			i += len(r.items)
		}
		return r.item(ts, i)
	}
	if vm.PySlice_Check(key) {
		return vm.PyObject_GetItem(ts, r.tuple(), key)
	}
	v, found := r.lookup(ts, key)
	if !found && vm.PyErr_Occurred(ts) == nil {
		vm.PyErr_SetObject(ts, vm.PyExc_KeyError, key)
	}
	return v
}

func recordGet(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	n := len(args)
	if kwnames != nil {
		n -= len(kwnames.ObItem)
	}
	if n < 1 || n > 2 {
		typeError(ts, "Record.get() expected 1 or 2 arguments, got %d", n)
		return vm.NULL
	}
	if n != len(args) {
		typeError(ts, "Record.get() takes no keyword arguments")
		return vm.NULL
	}
	v, found := vm.ObjectOf[record](self).lookup(ts, args[0])
	switch {
	case found:
		return v
	case vm.PyErr_Occurred(ts) != nil:
		return vm.NULL
	case n == 2:
		return args[1]
	}
	return vm.Py_None
}

func recordRepr(ts *TS, self Value) Value {
	r := vm.ObjectOf[record](self)
	name := typeName(self)
	if len(r.desc.keys.ObItem) < len(r.items) {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "invalid record mapping")
		return vm.NULL
	}
	switch vm.Py_ReprEnter(ts, self) {
	case 0:
	case -1:
		return vm.NULL
	default:
		return str("<" + name + " ...>")
	}
	defer vm.Py_ReprLeave(ts, self)
	w := vm.PyUnicodeWriter_Create(ts, 12+5*len(r.items))
	if w == nil {
		return vm.NULL
	}
	ok := vm.PyUnicodeWriter_WriteUTF8(ts, w, "<"+name) == 0
	for i := 0; ok && i < len(r.items); i++ {
		ok = vm.PyUnicodeWriter_WriteChar(ts, w, ' ') == 0 &&
			vm.PyUnicodeWriter_WriteStr(ts, w, r.desc.keys.ObItem[i]) == 0 &&
			vm.PyUnicodeWriter_WriteChar(ts, w, '=') == 0
		if !ok {
			break
		}
		if v := r.items[i]; v.IsNULL() {
			ok = vm.PyUnicodeWriter_WriteUTF8(ts, w, "<NULL>") == 0
		} else {
			ok = vm.PyUnicodeWriter_WriteRepr(ts, w, v) == 0
		}
	}
	if !ok || vm.PyUnicodeWriter_WriteChar(ts, w, '>') < 0 {
		vm.PyUnicodeWriter_Discard(w)
		return vm.NULL
	}
	return vm.PyUnicodeWriter_Finish(ts, w)
}

func recordCompare(ts *TS, v, w Value, op int) Value {
	side := func(x Value) Value {
		switch {
		case isRecord(ts, x):
			return vm.ObjectOf[record](x).tuple()
		case vm.PyTuple_CheckExact(x):
			return x
		case vm.PyTuple_Check(x):
			// The items are compared, whatever the class says.
			return vm.PyTuple_GetSlice(ts, x, 0, vm.PyTuple_Size(ts, x))
		}
		return vm.NULL
	}
	a, b := side(v), side(w)
	if a.IsNULL() || b.IsNULL() {
		return vm.Py_NotImplemented
	}
	return vm.PyObject_RichCompare(ts, a, b, op)
}

func recordContains(ts *TS, self, key Value) int {
	if !isRecord(ts, self) {
		return -1
	}
	index := vm.PyObject_GetItem(ts, vm.ObjectOf[record](self).desc.mapping, key)
	if index.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return 0
	}
	return 1
}

// anyArgs is a method that ignores its arguments, as those of the original do.
func anyArgs(name string, f func(ts *TS, self Value) Value) vm.PyMethodDef {
	return vm.PyMethodDef{MlName: name, MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
		MlMeth: vm.MethFastcallKw(func(ts *TS, self Value, _ []Value, _ *vm.TupleObject) Value { return f(ts, self) })}
}

func recordSlots(t *vm.TypeObject) {
	t.TpNew = func(ts *TS, t *vm.TypeObject, _ *vm.TupleObject, _ *vm.DictObject) Value {
		if t == stateOf(ts).recordClass {
			typeError(ts, "cannot create '%s' instances", t.TpName)
		} else {
			vm.PyErr_Format(ts, vm.PyExc_SystemError, "could not get record module state from '%s'", t.TpName)
		}
		return vm.NULL
	}
	t.TpRepr = recordRepr
	t.TpHash = func(ts *TS, self Value) vm.Py_hash_t {
		return vm.PyObject_Hash(ts, vm.ObjectOf[record](self).tuple())
	}
	t.TpRichcompare = recordCompare
	t.TpIter = func(ts *TS, self Value) Value { return newRecordIter(ts, self) }
	t.OwnSlots().SqLength = func(_ *TS, self Value) int { return len(vm.ObjectOf[record](self).items) }
	t.OwnSlots().SqItem = func(ts *TS, self Value, i int) Value { return vm.ObjectOf[record](self).item(ts, i) }
	t.OwnSlots().SqContains = recordContains
	t.OwnSlots().MpLength = t.SqLength
	t.OwnSlots().MpSubscript = recordSubscript
	t.TpMethods = []vm.PyMethodDef{
		anyArgs("items", func(ts *TS, self Value) Value {
			return vm.ValueOf(&recordIter{Object: vm.Object{ObType: stateOf(ts).recordItemsIter}, record: vm.ObjectOf[record](self)})
		}),
		anyArgs("keys", func(ts *TS, self Value) Value {
			return vm.PyObject_GetIter(ts, vm.ValueOf(vm.ObjectOf[record](self).desc.keys))
		}),
		anyArgs("values", newRecordIter),
		{MlName: "get", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS, MlMeth: vm.MethFastcallKw(recordGet)},
		noargs("__reduce__", func(ts *TS, self Value) Value {
			typeError(ts, "cannot pickle '%s' object", typeName(self))
			return vm.NULL
		}),
		oneArg("__reduce_ex__", func(ts *TS, self, arg Value) Value {
			n, ok := asInt32(ts, arg)
			if !ok {
				return vm.NULL
			}
			// A class that derives from Record can have a __reduce__.
			f := attr(ts, vm.TypeValue(vm.Py_TYPE(self)), strDunderReduce)
			if f.IsNULL() {
				return vm.NULL
			}
			if n < 2 || !vm.Is(f, attr(ts, vm.TypeValue(stateOf(ts).recordClass), strDunderReduce)) {
				return call(ts, self, strDunderReduce)
			}
			typeError(ts, "cannot pickle %s objects", vm.Py_TYPE(self).TpName)
			return vm.NULL
		}),
	}
}

/* ----- the iterators */

// recordIter is RecordIterator and RecordItemsIterator. record is nil after the
// end.
type recordIter struct {
	vm.Object
	record *record
	index  int
}

func newRecordIter(ts *TS, self Value) Value {
	return vm.ValueOf(&recordIter{Object: vm.Object{ObType: stateOf(ts).recordIterClass}, record: vm.ObjectOf[record](self)})
}

func recordIterSlots(items bool) func(t *vm.TypeObject) {
	return func(t *vm.TypeObject) {
		t.TpIter = vm.PyObject_SelfIter
		t.TpIternext = func(_ *TS, self Value) Value {
			it := vm.ObjectOf[recordIter](self)
			if it.record == nil {
				return vm.NULL
			}
			i := it.index
			if i >= len(it.record.items) || items && i >= len(it.record.desc.keys.ObItem) {
				it.record = nil
				return vm.NULL
			}
			it.index++
			v := orNone(it.record.items[i])
			if items {
				return vm.PyTuple_Pack(it.record.desc.keys.ObItem[i], v)
			}
			return v
		}
		t.TpMethods = []vm.PyMethodDef{noargs("__length_hint__", func(_ *TS, self Value) Value {
			it := vm.ObjectOf[recordIter](self)
			if it.record == nil {
				return vm.MakeInt(0)
			}
			return vm.MakeInt(int64(len(it.record.items) - it.index))
		})}
	}
}

/* ----- the descriptor */

func newDescriptor(ts *TS, mapping, keys Value) *recordDescriptor {
	return &recordDescriptor{Object: vm.Object{ObType: stateOf(ts).descriptorClass}, mapping: mapping, keys: vm.ObjectOf[vm.TupleObject](keys)}
}

func descriptorSlots(t *vm.TypeObject) {
	t.TpNew = func(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
		if kwds != nil && vm.PyDict_GET_SIZE(kwds) != 0 {
			typeError(ts, "RecordDescriptor() takes no keyword arguments")
			return vm.NULL
		}
		if len(args.ObItem) != 2 {
			typeError(ts, "RecordDescriptor() takes exactly 2 arguments (%d given)", len(args.ObItem))
			return vm.NULL
		}
		if !vm.PyTuple_CheckExact(args.ObItem[1]) {
			typeError(ts, "keys must be a tuple")
			return vm.NULL
		}
		return vm.ValueOf(newDescriptor(ts, args.ObItem[0], args.ObItem[1]))
	}
	t.TpMethods = []vm.PyMethodDef{{MlName: "make_record", MlFlags: vm.METH_FASTCALL, MlMeth: vm.MethFastcall(func(ts *TS, self Value, args []Value) Value {
		if len(args) != 2 {
			typeError(ts, "RecordDescriptor.make_record() takes exactly 2 arguments (%d given)", len(args))
			return vm.NULL
		}
		if !vm.PyType_Check(args[0]) {
			typeError(ts, "RecordDescriptor.make_record(): first argument must be a type")
			return vm.NULL
		}
		n, ok := asInt64(ts, args[1])
		if !ok {
			return vm.NULL
		}
		if n < 0 {
			vm.PyErr_SetString(ts, vm.PyExc_SystemError, "asyncpg/protocol/record/recordobj.c:112: bad argument to internal function")
			return vm.NULL
		}
		class := vm.AsType(args[0])
		if !checkRecordClass(ts, class) {
			return vm.NULL
		}
		if n > 1<<40 || !vm.X_PyMem_Fits(int(n)*16) {
			return vm.PyErr_NoMemory(ts)
		}
		r := newRecord(ts, class, vm.ObjectOf[recordDescriptor](self), int(n))
		if r == nil {
			return vm.NULL
		}
		return vm.ValueOf(r)
	})}}
}

// createRecord is _create_record: a record with the values elems.
func createRecord(ts *TS, _ Value, a []Value) Value {
	if vm.Is(a[1], vm.Py_None) {
		typeError(ts, "object of type 'NoneType' has no len()")
		return vm.NULL
	}
	if !vm.PyTuple_CheckExact(a[1]) {
		typeError(ts, "Argument 'elems' has incorrect type (expected tuple, got %s)", typeName(a[1]))
		return vm.NULL
	}
	var keys Value
	if vm.Is(a[0], vm.Py_None) {
		keys = vm.PyTuple_Pack()
	} else if keys = vm.PySequence_Tuple(ts, a[0]); keys.IsNULL() {
		return vm.NULL
	}
	mapping := a[0]
	if vm.Is(mapping, vm.Py_None) {
		mapping = vm.PyDict_New()
	}
	items := vm.ObjectOf[vm.TupleObject](a[1]).ObItem
	r := newRecord(ts, stateOf(ts).recordClass, newDescriptor(ts, mapping, keys), len(items))
	if r == nil {
		return vm.NULL
	}
	copy(r.items, items)
	return vm.ValueOf(r)
}

func recordExec(ts *TS, m Value) int {
	st := ensureState(ts)
	if st.recordClass == nil {
		classes := []struct {
			place **vm.TypeObject
			spec  classSpec
		}{
			{&st.descriptorClass, classSpec{name: "RecordDescriptor", basicsize: 32, layout: vm.LayoutOf[recordDescriptor](0), slots: descriptorSlots}},
			{&st.recordIterClass, classSpec{name: "RecordIterator", basicsize: 32, layout: vm.LayoutOf[recordIter](0), slots: recordIterSlots(false), hidden: true}},
			{&st.recordItemsIter, classSpec{name: "RecordItemsIterator", basicsize: 40, layout: vm.LayoutOf[recordIter](0), slots: recordIterSlots(true), hidden: true}},
			{&st.recordClass, classSpec{name: "Record", basicsize: 40, layout: vm.LayoutOf[record](0), slots: recordSlots, subclass: true}},
		}
		for i := range classes {
			spec := &classes[i].spec
			spec.module, spec.immutable = recordName, true
			t := makeClass(ts, spec)
			if t == nil {
				return -1
			}
			*classes[i].place = t
		}
	}
	for _, t := range []*vm.TypeObject{st.recordClass, st.descriptorClass, st.recordIterClass, st.recordItemsIter} {
		if vm.PyModule_AddType(ts, m, t) < 0 {
			return -1
		}
	}
	return 0
}
