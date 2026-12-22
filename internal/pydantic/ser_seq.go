// Translates the serializers of pydantic-core for sequences and sets:
// src/serializers/type_serializers/list.rs, tuple.rs, named_tuple.rs,
// set_frozenset.rs, deque.rs and generator.rs. The inference shares the loops.

package pydantic

import (
	"fmt"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- the output */

// seqOut takes the items of a sequence: into a slice when w is nil, and else
// into a JSON array.
type seqOut struct {
	w     *jsonWriter
	items []Value
	state jsonState
}

// begin is called once before the items. length is -1 when it is not known.
func (o *seqOut) begin(length int) {
	if o.w != nil {
		o.state = o.w.beginArray(length)
	} else if length > 0 {
		// orochi: __len__ of Python code can say any number.
		o.items = make([]Value, 0, min(length, 1024))
	}
}

// stop is jsonWriter.stop, also for Python objects.
func (o *seqOut) stop(ts *TS) bool {
	if o.w != nil {
		return o.w.stop(ts)
	}
	return vm.X_Py_CheckVisit(ts)
}

// add serializes an item with s.
func (o *seqOut) add(ts *TS, value Value, s typeSerializer, st *serState) bool {
	if o.w == nil {
		v := serToPython(ts, s, value, st)
		if v.IsNULL() {
			return false
		}
		o.items = append(o.items, v)
		return true
	}
	o.state = o.w.beginValue(o.state)
	if !serToJSON(ts, s, value, o.w, st) {
		return false
	}
	o.w.endValue()
	return true
}

// end is called once after the items, and returns true.
func (o *seqOut) end() bool {
	if o.w != nil {
		o.w.endArray(o.state)
	}
	return true
}

func (o *seqOut) list() Value {
	l := vm.PyList_New(0)
	l.ObItem = o.items
	return vm.ValueOf(l)
}

func (o *seqOut) tuple() Value {
	t := vm.PyTuple_New(len(o.items))
	copy(t.ObItem, o.items)
	return vm.ValueOf(t)
}

func (o *seqOut) set(ts *TS, frozen bool) Value {
	var set Value
	if frozen {
		set = vm.PyFrozenSet_New(ts, vm.NULL)
	} else {
		set = vm.PySet_New(ts, vm.NULL)
	}
	for _, v := range o.items {
		if set.IsNULL() || vm.PySet_Add(ts, set, v) < 0 {
			return vm.NULL
		}
	}
	return set
}

// result is what the serializers of lists, tuples and sets return: a list in
// the mode "json" and else what make makes; or None after JSON.
func (o *seqOut) result(ok bool, st *serState, make func() Value) Value {
	switch {
	case !ok:
		return vm.NULL
	case o.w != nil:
		return vm.Py_None
	case st.extra.mode == serModeJSON:
		return o.list()
	}
	return make()
}

/* ----- the loops */

// addFiltered serializes the item at index with s when the filter lets it
// pass.
func (o *seqOut) addFiltered(ts *TS, filter *seqFilter, index int, value Value, s typeSerializer, st *serState) bool {
	next, r := filter.index(ts, index)
	if r != filterKeep {
		return r == filterOmit
	}
	old := st.incEx
	st.incEx = next
	ok := o.add(ts, value, s, st)
	st.incEx = old
	return ok
}

// seqAt returns the item at index i of v, a list or a tuple. Python code can
// change a list while it is walked over; the item is read each time.
func seqAt(v Value, i int) (Value, bool) {
	if vm.PyTuple_Check(v) {
		if t := vm.ObjectOf[vm.TupleObject](v); i < len(t.ObItem) {
			return t.ObItem[i], true
		}
		return vm.NULL, false
	}
	if l := vm.ObjectOf[vm.ListObject](v); i < len(l.ObItem) {
		return l.ObItem[i], true
	}
	return vm.NULL, false
}

// seqItems returns the items of v, a list or a tuple. They may change when
// Python code or another thread runs.
func seqItems(v Value) []Value {
	if vm.PyTuple_Check(v) {
		return vm.ObjectOf[vm.TupleObject](v).ObItem
	}
	return vm.ObjectOf[vm.ListObject](v).ObItem
}

func seqLen(v Value) int { return len(seqItems(v)) }

// plainItems says which exact types a serializer writes to JSON as the
// inference does, without a look at anything but the value.
type plainItems struct {
	any, ints, floats, strs bool

	infNan infNanMode
}

func plainItemsOf(item typeSerializer, w *jsonWriter, st *serState) plainItems {
	if w == nil {
		return plainItems{}
	}
	if !st.extra.serializeAsAny {
		switch s := item.(type) {
		case *numberSerializer:
			return plainItems{any: s.ob != obBool, ints: s.ob == obInt, floats: s.ob == obFloat, infNan: s.infNan}
		case strSerializer:
			return plainItems{any: true, strs: true}
		case anySerializer:
		default:
			return plainItems{}
		}
	}
	if st.guard.atDepthLimit() {
		return plainItems{} // each item is an error
	}
	return plainItems{any: true, ints: true, floats: true, strs: true, infNan: st.config.infNan}
}

// addPlain writes the items from index i on, up to index end or to the first
// that is not plain, and returns the index after the last that it wrote. No
// Python code runs meanwhile.
func (o *seqOut) addPlain(ts *TS, items []Value, i, end int, plain *plainItems) (int, bool) {
	w := o.w
	for ; i < min(end, len(items)); i++ {
		v := items[i]
		if n, small := vm.AOTAsInt(v); small && plain.ints {
			o.state = w.beginValue(o.state)
			w.int64(n)
		} else if vm.PyFloat_CheckExact(v) && plain.floats {
			o.state = w.beginValue(o.state)
			plain.infNan.write(w, vm.PyFloat_AS_DOUBLE(v))
		} else if vm.PyUnicode_CheckExact(v) && plain.strs {
			o.state = w.beginValue(o.state)
			if !w.pyStr(ts, v) {
				return i, false
			}
		} else {
			break
		}
		w.endValue()
	}
	return i, true
}

// serSequence serializes the items of value, a list or a tuple.
func serSequence(ts *TS, value Value, item typeSerializer, schema *schemaFilter, out *seqOut, st *serState) bool {
	n := seqLen(value)
	out.begin(n)
	if schema == nil && st.incEx.empty() {
		plain := plainItemsOf(item, out.w, st)
		for i := 0; ; {
			if out.stop(ts) {
				return false
			}
			if plain.any {
				next, ok := out.addPlain(ts, seqItems(value), i, min(i+64, n), &plain)
				if !ok {
					return false
				}
				if next != i {
					i = next
					continue
				}
			}
			v, ok := seqAt(value, i)
			if !ok || i >= n {
				return out.end()
			}
			if !out.add(ts, v, item, st) {
				return false
			}
			i++
		}
	}
	filter := newSeqFilter(schema, st, n)
	// Items that a list gets meanwhile do not count.
	for i := 0; i < n; i++ {
		v, ok := seqAt(value, i)
		if !ok {
			break
		}
		if out.stop(ts) || !out.addFiltered(ts, &filter, i, v, item, st) {
			return false
		}
	}
	return out.end()
}

// serSet serializes the items of value, a set or a frozenset. The items get
// the include and exclude of the set itself.
func serSet(ts *TS, value Value, item typeSerializer, out *seqOut, st *serState) bool {
	n := vm.PySet_Size(ts, value)
	if n < 0 {
		return false
	}
	out.begin(int(n))
	// orochi: where the crate panics since the iteration fails, the exception
	// of the iterator is raised.
	it := vm.PyObject_GetIter(ts, value)
	if it.IsNULL() {
		return false
	}
	for {
		var v Value
		switch vm.PyIter_NextItem(ts, it, &v) {
		case -1:
			return false
		case 0:
			return out.end()
		}
		if out.stop(ts) || !out.add(ts, v, item, st) {
			return false
		}
	}
}

// serIterator serializes what the iterator it gives. length is for the output,
// and filterLength is the length that negative indexes count from; both are -1
// when they are not known.
func serIterator(ts *TS, it Value, length, filterLength int, item typeSerializer, schema *schemaFilter, out *seqOut, st *serState) bool {
	out.begin(length)
	filter := newSeqFilter(schema, st, filterLength)
	for i := 0; ; i++ {
		var v Value
		switch vm.PyIter_NextItem(ts, it, &v) {
		case -1:
			return false
		case 0:
			return out.end()
		}
		if out.stop(ts) || !out.addFiltered(ts, &filter, i, v, item, st) {
			return false
		}
	}
}

/* ----- list, set, frozenset, deque, generator */

// itemsSerializer is ListSerializer, SetSerializer, FrozenSetSerializer,
// DequeSerializer and GeneratorSerializer.
type itemsSerializer struct {
	kind   itemsKind
	item   typeSerializer
	filter *schemaFilter // of indexes; sets have none
	name   string
}

type itemsKind uint8

const (
	itemsList itemsKind = iota
	itemsSet
	itemsFrozenset
	itemsDeque
	itemsGenerator
)

var itemsKindNames = [...]string{
	itemsList: "list", itemsSet: "set", itemsFrozenset: "frozenset", itemsDeque: "deque", itemsGenerator: "generator",
}

func init() {
	for i, typ := range itemsKindNames {
		kind := itemsKind(i)
		registerSerializer(typ, func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
			s := &itemsSerializer{kind: kind, name: typ}
			if s.item = buildSubSerializerOrAny(ts, schema, config, strItemsSchema, defs); s.item == nil {
				return nil
			}
			if kind != itemsGenerator {
				s.name += "[" + s.item.getName() + "]"
			}
			if kind != itemsSet && kind != itemsFrozenset {
				var ok bool
				if s.filter, ok = indexFilterFromSchema(ts, schema); !ok {
					return nil
				}
			}
			return s
		})
	}
}

// takes says whether value is of the type of s. ok is false when an exception
// is set.
func (s *itemsSerializer) takes(ts *TS, value Value, st *serState) (is, ok bool) {
	switch s.kind {
	case itemsList:
		return vm.PyList_Check(value), true
	case itemsSet:
		return vm.PySet_Check(value), true
	case itemsFrozenset:
		return vm.PyFrozenSet_Check(value), true
	case itemsGenerator:
		return vm.PyIter_Check(value), true
	}
	r := vm.PyObject_IsInstance(ts, value, st.extra.lookup.deque)
	return r > 0, r >= 0
}

func (s *itemsSerializer) serialize(ts *TS, value Value, w *jsonWriter, st *serState) Value {
	is, ok := s.takes(ts, value, st)
	switch {
	case !ok:
		return vm.NULL
	case !is:
		return serFallback(ts, s.name, value, w, st)
	}
	out := seqOut{w: w}
	switch s.kind {
	case itemsList:
		if !serSequence(ts, value, s.item, s.filter, &out, st) {
			return vm.NULL
		}
		if w != nil {
			return vm.Py_None
		}
		return out.list()
	case itemsSet, itemsFrozenset:
		ok := serSet(ts, value, s.item, &out, st)
		return out.result(ok, st, func() Value { return out.set(ts, s.kind == itemsFrozenset) })
	case itemsDeque:
		length := vm.PyObject_Size(ts, value)
		if length < 0 {
			return vm.NULL
		}
		maxlen, ok := dequeMaxlen(ts, value)
		if !ok {
			return vm.NULL
		}
		it := vm.PyObject_GetIter(ts, value)
		ok = !it.IsNULL() && serIterator(ts, it, length, length, s.item, s.filter, &out, st)
		return out.result(ok, st, func() Value { return newDeque(ts, out.list(), maxlen) })
	}
	// generator
	if w == nil && st.extra.mode != serModeJSON {
		return newSerializationIterator(ts, value, s.item, s.filter, st)
	}
	length := vm.PyObject_Size(ts, value)
	if length < 0 {
		vm.X_PyErr_Clear(ts)
	}
	ok = serIterator(ts, value, length, -1, s.item, s.filter, &out, st)
	return out.result(ok, st, out.list)
}

func (s *itemsSerializer) toPython(ts *TS, value Value, st *serState) Value {
	return s.serialize(ts, value, nil, st)
}

func (s *itemsSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return !s.serialize(ts, value, w, st).IsNULL()
}

func (s *itemsSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	return st.invalidAsJSONKey(ts, s.name, itemsKindNames[s.kind], key)
}

func (s *itemsSerializer) getName() string { return s.name }

func (s *itemsSerializer) retryWithLaxCheck() bool {
	return (s.kind == itemsList || s.kind == itemsDeque) && s.item.retryWithLaxCheck()
}

/* ----- tuple */

// tupleSerializer is TupleSerializer.
type tupleSerializer struct {
	items    []typeSerializer
	variadic int // variadic_item_index, or -1
	filter   *schemaFilter
	name     string
}

func init() {
	registerSerializer("tuple", func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
		items, ok := schemaReqList(ts, schema, strItemsSchema)
		if !ok {
			return nil
		}
		s := &tupleSerializer{}
		if s.items, ok = buildSerializerList(ts, items, config, defs); !ok {
			return nil
		}
		if s.variadic, ok = schemaUsize(ts, schema, strVariadicItemIndex); !ok {
			return nil
		}
		names := make([]string, 0, len(s.items)+1)
		for i, item := range s.items {
			names = append(names, item.getName())
			if i == s.variadic {
				names = append(names, "...")
			}
		}
		if s.variadic >= len(s.items) {
			// orochi: the crate panics.
			raiseSchemaError(ts, "variadic_item_index is out of range")
			return nil
		}
		s.name = "tuple[" + strings.Join(names, ", ") + "]"
		if s.filter, ok = indexFilterFromSchema(ts, schema); !ok {
			return nil
		}
		return s
	})
}

// serializerAt returns the serializer of the item at index in a tuple of n
// items, and false when there is none.
func (s *tupleSerializer) serializerAt(index, n int) (typeSerializer, bool) {
	if s.variadic >= 0 && index >= s.variadic {
		// repeated stands for the items that the variadic one takes; a tuple
		// that is too short has none of them.
		repeated := max(n+1-len(s.items), 0)
		if index < s.variadic+repeated {
			return s.items[s.variadic], true
		}
		index += 1 - repeated
	}
	if index < len(s.items) {
		return s.items[index], true
	}
	return nil, false
}

// forEach is for_each_tuple_item_and_serializer.
func (s *tupleSerializer) forEach(ts *TS, tuple Value, st *serState, f func(item Value, s typeSerializer) bool) bool {
	items := vm.ObjectOf[vm.TupleObject](tuple).ObItem
	n := len(items)
	if s.variadic < 0 && st.check == serCheckStrict && n != len(s.items) {
		return raiseUnexpectedText(ts, fmt.Sprintf("Expected %d items, but got %d", len(s.items), n))
	}
	filter := newSeqFilter(s.filter, st, n)
	for i, item := range items {
		serializer, ok := s.serializerAt(i, n)
		if !ok {
			if s.variadic >= 0 {
				break
			}
			if i == len(s.items) {
				st.warnings.registerText("Unexpected extra items present in tuple")
			}
			serializer = anySerializer{}
		}
		next, r := filter.index(ts, i)
		if r == filterOmit {
			continue
		}
		if r == filterError || vm.X_Py_CheckVisit(ts) {
			return false
		}
		old := st.incEx
		st.incEx = next
		ok = f(item, serializer)
		st.incEx = old
		if !ok {
			return false
		}
	}
	if s.variadic < 0 && n < len(s.items) {
		st.warnings.registerText("Unexpected too few items present in tuple")
	}
	return true
}

// serTuple serializes tuple to out, with the loop of a tupleSerializer or a
// namedTupleSerializer.
func serTuple(ts *TS, tuple Value, w *jsonWriter, st *serState,
	forEach func(ts *TS, tuple Value, st *serState, f func(item Value, s typeSerializer) bool) bool) Value {
	out := seqOut{w: w}
	out.begin(len(vm.ObjectOf[vm.TupleObject](tuple).ObItem))
	ok := forEach(ts, tuple, st, func(item Value, s typeSerializer) bool { return out.add(ts, item, s, st) }) && out.end()
	return out.result(ok, st, out.tuple)
}

// tupleJSONKey is the json_key of both.
func tupleJSONKey(ts *TS, tuple Value, st *serState,
	forEach func(ts *TS, tuple Value, st *serState, f func(item Value, s typeSerializer) bool) bool) (string, bool) {
	var keys keyBuilder
	old := st.incEx
	st.incEx = incEx{}
	ok := forEach(ts, tuple, st, func(item Value, s typeSerializer) bool {
		return keys.pushOK(serJSONKey(ts, s, item, st))
	})
	st.incEx = old
	return keys.String(), ok
}

func (s *tupleSerializer) toPython(ts *TS, value Value, st *serState) Value {
	if !vm.PyTuple_Check(value) {
		return st.fallbackPython(ts, s.name, value)
	}
	return serTuple(ts, value, nil, st, s.forEach)
}

func (s *tupleSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	if !vm.PyTuple_Check(value) {
		return st.fallbackJSON(ts, s.name, value, w)
	}
	return !serTuple(ts, value, w, st, s.forEach).IsNULL()
}

func (s *tupleSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	if !vm.PyTuple_Check(key) {
		return st.fallbackKey(ts, s.name, key)
	}
	return tupleJSONKey(ts, key, st, s.forEach)
}

func (s *tupleSerializer) getName() string         { return s.name }
func (s *tupleSerializer) retryWithLaxCheck() bool { return true }

/* ----- named tuple */

// namedTupleSerializer is NamedTupleSerializer.
type namedTupleSerializer struct {
	class  Value
	items  []typeSerializer
	filter *schemaFilter
	name   string
}

func init() {
	registerSerializer("named-tuple", func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
		cls, ok := schemaReq(ts, schema, strCls)
		if !ok {
			return nil
		}
		if _, ok = asClass(ts, cls); !ok {
			return nil
		}
		s := &namedTupleSerializer{class: cls}
		if s.name, ok = className(ts, schema, cls); !ok {
			return nil
		}
		fields, ok := schemaReqList(ts, schema, strFields)
		if !ok {
			return nil
		}
		list := vm.ObjectOf[vm.ListObject](fields)
		for i := 0; i < len(list.ObItem); i++ {
			field, ok := asDict(ts, list.ObItem[i])
			if !ok {
				return nil
			}
			name, ok := schemaReqStr(ts, field, strName)
			if !ok {
				return nil
			}
			fieldSchema, ok := schemaReqDict(ts, field, strSchema)
			if !ok {
				return nil
			}
			item := buildSerializer(ts, fieldSchema, config, defs)
			if item == nil {
				return schemaErrorAround(ts, defs, "Field `%s`:", name)
			}
			s.items = append(s.items, item)
		}
		if s.filter, ok = indexFilterFromSchema(ts, schema); !ok {
			return nil
		}
		return s
	})
}

// className returns cls_name of the schema or else the __name__ of the class.
func className(ts *TS, schema, cls Value) (string, bool) {
	name, found, ok := schemaStr(ts, schema, strClsName)
	if !ok || found {
		return name, ok
	}
	v := vm.PyObject_GetAttr(ts, cls, strDunderName.value(ts))
	if v.IsNULL() {
		return "", false
	}
	return extractStr(ts, v)
}

// takes is tuple_value: whether value is a tuple, and, where a union tries its
// choices strictly, one of the class.
func (s *namedTupleSerializer) takes(ts *TS, value Value, st *serState) (is, ok bool) {
	if st.check == serCheckStrict {
		if r := vm.PyObject_IsInstance(ts, value, s.class); r <= 0 {
			return false, r == 0
		}
	}
	return vm.PyTuple_Check(value), true
}

// forEach is for_each_item_and_serializer.
func (s *namedTupleSerializer) forEach(ts *TS, tuple Value, st *serState, f func(item Value, s typeSerializer) bool) bool {
	items := vm.ObjectOf[vm.TupleObject](tuple).ObItem
	n := len(items)
	if st.check != serCheckNone && n != len(s.items) {
		return raiseUnexpectedText(ts, fmt.Sprintf("Expected %d items, but got %d", len(s.items), n))
	}
	filter := newSeqFilter(s.filter, st, n)
	for i, serializer := range s.items {
		if i == n {
			st.warnings.registerText("Unexpected too few items present in named tuple")
			break
		}
		next, r := filter.index(ts, i)
		if r == filterOmit {
			continue
		}
		if r == filterError || vm.X_Py_CheckVisit(ts) {
			return false
		}
		old := st.incEx
		st.incEx = next
		ok := f(items[i], serializer)
		st.incEx = old
		if !ok {
			return false
		}
	}
	if n > len(s.items) {
		st.warnings.registerText("Unexpected extra items present in named tuple")
	}
	return true
}

func (s *namedTupleSerializer) toPython(ts *TS, value Value, st *serState) Value {
	is, ok := s.takes(ts, value, st)
	switch {
	case !ok:
		return vm.NULL
	case !is:
		return st.fallbackPython(ts, s.name, value)
	}
	return serTuple(ts, value, nil, st, s.forEach)
}

func (s *namedTupleSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	is, ok := s.takes(ts, value, st)
	switch {
	case !ok:
		return false
	case !is:
		return st.fallbackJSON(ts, s.name, value, w)
	}
	return !serTuple(ts, value, w, st, s.forEach).IsNULL()
}

func (s *namedTupleSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	is, ok := s.takes(ts, key, st)
	switch {
	case !ok:
		return "", false
	case !is:
		return st.fallbackKey(ts, s.name, key)
	}
	return tupleJSONKey(ts, key, st, s.forEach)
}

func (s *namedTupleSerializer) getName() string         { return s.name }
func (s *namedTupleSerializer) retryWithLaxCheck() bool { return true }

/* ----- SerializationIterator */

// serializationIteratorObject is SerializationIterator: what the serialization
// of a generator gives when the mode is not "json".
type serializationIteratorObject struct {
	vm.Object
	iterator Value
	index    int
	item     typeSerializer
	state    *serState
	filter   *schemaFilter
	// resolved is the filter with the arguments of the first call, whose
	// negative indexes are resolved.
	resolved *seqFilter
	// borrowed is set while __next__ runs, in which another call fails, as
	// pyo3 has it.
	borrowed bool
}

func newSerializationIterator(ts *TS, iterator Value, item typeSerializer, filter *schemaFilter, st *serState) Value {
	v := vm.PyType_GenericAlloc(ts, class(ts, classSerializationIterator), 0)
	if !v.IsNULL() {
		o := vm.ObjectOf[serializationIteratorObject](v)
		o.iterator, o.item, o.state, o.filter = iterator, item, st.owned(), filter
	}
	return v
}

func (o *serializationIteratorObject) next(ts *TS) Value {
	st := o.state.owned()
	filter := o.resolved
	if filter == nil {
		f := newSeqFilter(o.filter, st, -1)
		filter = &f
	}
	for {
		var element Value
		if vm.PyIter_NextItem(ts, o.iterator, &element) <= 0 || vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		next, r := filter.index(ts, o.index)
		if r == filterError || o.resolved == nil && !filter.resolve(ts) {
			return vm.NULL
		}
		o.resolved = filter
		o.index++
		if r == filterOmit {
			continue
		}
		st.incEx = next
		v := serToPython(ts, o.item, element, st)
		if v.IsNULL() || !st.warnings.finalCheck(ts) {
			return vm.NULL
		}
		return v
	}
}

func init() {
	self := func(v Value) *serializationIteratorObject { return vm.ObjectOf[serializationIteratorObject](v) }
	// borrow is PyRef::try_borrow for the methods that only read.
	borrow := func(ts *TS, v Value) (*serializationIteratorObject, bool) {
		o := self(v)
		if o.borrowed {
			setError(ts, vm.PyExc_RuntimeError, "Already mutably borrowed")
			return nil, false
		}
		return o, true
	}
	repr := func(ts *TS, v Value) Value {
		o, ok := borrow(ts, v)
		if !ok {
			return vm.NULL
		}
		r := vm.PyObject_Repr(ts, o.iterator)
		if r.IsNULL() {
			return vm.NULL
		}
		return vm.PyUnicode_FromString(fmt.Sprintf("SerializationIterator(index=%d, iterator=%s)", o.index, displayObject(ts, r)))
	}
	registerClass(classSerializationIterator, &classSpec{
		name:      "SerializationIterator",
		basicsize: 488,
		layout:    vm.LayoutOf[serializationIteratorObject](0),
		slots: func(t *vm.TypeObject) {
			t.TpIter = func(ts *TS, v Value) Value {
				if _, ok := borrow(ts, v); !ok {
					return vm.NULL
				}
				return v
			}
			t.TpIternext = func(ts *TS, v Value) Value {
				o := self(v)
				if o.borrowed {
					setError(ts, vm.PyExc_RuntimeError, "Already borrowed")
					return vm.NULL
				}
				o.borrowed = true
				defer func() { o.borrowed = false }()
				return o.next(ts)
			}
			t.TpRepr, t.TpStr = repr, repr
			t.TpGetset = []vm.PyGetSetDef{{
				Name: "index",
				Get: func(ts *TS, v Value, _ any) Value {
					o, ok := borrow(ts, v)
					if !ok {
						return vm.NULL
					}
					return vm.MakeInt(int64(o.index))
				},
			}}
		},
	})
}
