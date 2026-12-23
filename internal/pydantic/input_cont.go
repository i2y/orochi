// Translates the half of src/input/input_python.rs, input_json.rs,
// input_string.rs and input_abstract.rs that is about containers: which inputs
// are taken for a dict, a list, a tuple, a set or an iterator, and how their
// items are read. Also src/common/counter.rs, deque.rs and ordered_dict.rs.
//
// The crate has a type for each kind of input and generic consumers; here one
// struct stands for all kinds of dicts (validatedDict) and one for all kinds
// of sequences (validatedSeq), and a cursor (dictIter, seqIter) for the
// iterators, so that reading a container allocates nothing.
//
// Python code can run between two items and change the container. A cursor
// therefore keeps the container and an index, never a slice of its items.

package pydantic

import (
	"unicode/utf8"

	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

/* ----- the classes that are not builtins (src/common) */

// containerTypes are the classes of the module collections that the crate
// imports at their first use (PyOnceLock).
type containerTypes struct {
	mapping, deque, orderedDict, counter Value
}

var containerTypesSlot = vm.NewInterpSlot[containerTypes]()

func containerTypesOf(ts *TS) *containerTypes {
	t := containerTypesSlot.Get(ts)
	if t == nil {
		t = &containerTypes{}
		containerTypesSlot.Set(ts, t)
	}
	return t
}

// importOnce returns *place, which it fills with the class name of module at
// the first call that finds one, or NULL with an exception set.
func importOnce(ts *TS, place *Value, module, name string) Value {
	if place.IsNULL() {
		class := vm.PyImport_ImportModuleAttrString(ts, module, name)
		if class.IsNULL() {
			return vm.NULL
		}
		if _, ok := asClass(ts, class); !ok {
			return vm.NULL
		}
		*place = class
	}
	return *place
}

// getDequeType is get_deque_type.
func getDequeType(ts *TS) Value {
	return importOnce(ts, &containerTypesOf(ts).deque, "collections", "deque")
}

// getOrderedDictType is get_ordered_dict_type.
func getOrderedDictType(ts *TS) Value {
	return importOnce(ts, &containerTypesOf(ts).orderedDict, "collections", "OrderedDict")
}

// getCounterType is get_counter_type.
func getCounterType(ts *TS) Value {
	return importOnce(ts, &containerTypesOf(ts).counter, "collections", "Counter")
}

// isMapping is cast::<PyMapping>().is_ok(): a dict, or an instance of
// collections.abc.Mapping. An exception in the check is written with
// sys.unraisablehook, as PyO3 does.
func isMapping(ts *TS, v Value) bool {
	if vm.PyDict_Check(v) {
		return true
	}
	abc := importOnce(ts, &containerTypesOf(ts).mapping, "collections.abc", "Mapping")
	r := isInstance(ts, v, abc)
	if r < 0 {
		vm.PyErr_WriteUnraisable(ts, v)
		return false
	}
	return r > 0
}

// isInstance is is_instance: -1 with an exception set, also when class is
// NULL because its import failed.
func isInstance(ts *TS, v, class Value) int {
	if class.IsNULL() {
		return -1
	}
	return vm.PyObject_IsInstance(ts, v, class)
}

// dequeMaxlen is deque_maxlen: -1 is None. It returns false with an exception
// set on failure.
func dequeMaxlen(ts *TS, deque Value) (int, bool) {
	v := vm.PyObject_GetAttr(ts, deque, strMaxlen.value(ts))
	if v.IsNULL() {
		return -1, false
	}
	if vm.Is(v, vm.Py_None) {
		return -1, true
	}
	return extractUsize(ts, v)
}

/* ----- the key of a dict as an item of a location */

// locItem is Into<LocItem> of a key.
func (in input) locItem(ts *TS) locItem {
	switch in.kind {
	case inputJSONKey, inputJSON:
		return locText(in.js.Str())
	case inputStrings:
		if !vm.PyUnicode_Check(in.py) {
			return locText(safeRepr(ts, in.py))
		}
	}
	return locFromPython(ts, in.py)
}

/* ----- dicts */

// dictKind says how the items of a validatedDict are read.
type dictKind uint8

const (
	dictExact   dictKind = iota // GenericPyMapping::Dict: a dict, read with the C API
	dictMapping                 // GenericPyMapping::Mapping: any mapping, read with its methods
	dictGetAttr                 // GenericPyMapping::GetAttr: the attributes of an object
	dictStrings                 // StringMappingDict
	dictJSON                    // JsonObject
)

// validatedDict is every ValidatedDict of the crate. Its getItem is with the
// lookup paths (lookup_key.rs).
type validatedDict struct {
	kind dictKind
	// py is the dict, the mapping or the object whose attributes are read.
	py Value
	// kwargs is the dict beside the object of a dictGetAttr, or NULL.
	kwargs Value
	js     []jiter.Member
}

// isPyGetAttr is is_py_get_attr.
func (d *validatedDict) isPyGetAttr() bool { return d.kind == dictGetAttr }

// jsonOrStringsDict returns the dict of an input that is not a Python object.
func (in input) jsonOrStringsDict() (validatedDict, bool) {
	switch in.kind {
	case inputJSON:
		if in.js.Kind() == jiter.Object {
			return validatedDict{kind: dictJSON, js: in.js.Object()}, true
		}
	case inputStrings:
		if vm.PyDict_Check(in.py) {
			return validatedDict{kind: dictStrings, py: in.py}, true
		}
	}
	return validatedDict{}, false
}

// pythonMapping returns the object as a dict when it is a dict or a mapping.
func (in input) pythonMapping(ts *TS) (validatedDict, bool) {
	if vm.PyDict_CheckExact(in.py) {
		return validatedDict{kind: dictExact, py: in.py}, true
	}
	if isMapping(ts, in.py) {
		return validatedDict{kind: dictMapping, py: in.py}, true
	}
	return validatedDict{}, false
}

// validateDict is validate_dict, with strict_dict and lax_dict.
func (in input) validateDict(ts *TS, strict bool) (validatedDict, *valError) {
	if in.kind != inputPython {
		if d, ok := in.jsonOrStringsDict(); ok {
			return d, nil
		}
	} else if !strict || vm.PyDict_Check(in.py) {
		if d, ok := in.pythonMapping(ts); ok {
			return d, nil
		}
	}
	return validatedDict{}, newValError(errDictType(), in)
}

// validateFrozenDict is validate_frozendict, with strict_frozendict and
// lax_frozendict.
func (in input) validateFrozenDict(ts *TS, strict bool) (validatedDict, exactness, *valError) {
	if in.kind != inputPython {
		if d, ok := in.jsonOrStringsDict(); ok {
			return d, exactnessStrict, nil
		}
	} else if vm.PyFrozenDict_Check(in.py) {
		return validatedDict{kind: dictMapping, py: in.py}, exactnessExact, nil
	} else if !strict {
		if d, ok := in.pythonMapping(ts); ok {
			return d, exactnessLax, nil
		}
	}
	return validatedDict{}, noExactness, newValError(errFrozenDictType(), in)
}

// validateOrderedDict is validate_ordered_dict, with strict_ordered_dict and
// lax_ordered_dict.
func (in input) validateOrderedDict(ts *TS, strict bool) (validatedDict, exactness, *valError) {
	if in.kind != inputPython {
		if d, ok := in.jsonOrStringsDict(); ok {
			return d, exactnessStrict, nil
		}
		return validatedDict{}, noExactness, newValError(errOrderedDictType(), in)
	}
	is := isInstance(ts, in.py, getOrderedDictType(ts))
	if is < 0 {
		return validatedDict{}, noExactness, errInternal
	}
	if is > 0 {
		if !isMapping(ts, in.py) {
			// An object whose __class__ lies.
			notInstance(ts, in.py, "Mapping")
			return validatedDict{}, noExactness, errInternal
		}
		// It is read as a mapping: the dict does not know the order after
		// move_to_end().
		return validatedDict{kind: dictMapping, py: in.py}, exactnessExact, nil
	}
	if !strict {
		if d, ok := in.pythonMapping(ts); ok {
			return d, exactnessLax, nil
		}
	}
	return validatedDict{}, noExactness, newValError(errOrderedDictType(), in)
}

// validateCounter is validate_counter, with strict_counter and lax_counter.
func (in input) validateCounter(ts *TS, strict bool) (validatedDict, exactness, *valError) {
	if in.kind != inputPython {
		if d, ok := in.jsonOrStringsDict(); ok {
			return d, exactnessStrict, nil
		}
		return validatedDict{}, noExactness, newValError(errCounterType(), in)
	}
	is := isInstance(ts, in.py, getCounterType(ts))
	if is < 0 {
		return validatedDict{}, noExactness, errInternal
	}
	if is > 0 {
		if !vm.PyDict_Check(in.py) {
			// An object whose __class__ lies.
			notInstance(ts, in.py, "dict")
			return validatedDict{}, noExactness, errInternal
		}
		return validatedDict{kind: dictExact, py: in.py}, exactnessExact, nil
	}
	if !strict {
		if d, ok := in.pythonMapping(ts); ok {
			return d, exactnessLax, nil
		}
	}
	return validatedDict{}, noExactness, newValError(errCounterType(), in)
}

// validateModelFields is validate_model_fields.
func (in input) validateModelFields(ts *TS, strict, fromAttributes bool) (validatedDict, *valError) {
	if in.kind != inputPython || !fromAttributes {
		return in.validateDict(ts, strict)
	}
	// First a dict, then a mapping, then the attributes.
	if vm.PyDict_Check(in.py) {
		return validatedDict{kind: dictExact, py: in.py}, nil
	}
	if !strict && isMapping(ts, in.py) {
		return validatedDict{kind: dictMapping, py: in.py}, nil
	}
	if fromAttributesApplicable(ts, in.py) {
		return validatedDict{kind: dictGetAttr, py: in.py}, nil
	}
	if vm.PyTuple_Check(in.py) {
		// A pair of an object and a dict.
		if t := vm.ObjectOf[vm.TupleObject](in.py).ObItem; len(t) == 2 && vm.PyDict_Check(t[1]) &&
			fromAttributesApplicable(ts, t[0]) {
			return validatedDict{kind: dictGetAttr, py: t[0], kwargs: t[1]}, nil
		}
	}
	// This error gives a hint about from_attributes.
	return validatedDict{}, newValError(errModelAttributesType(), in)
}

// fromAttributesApplicable is from_attributes_applicable: whether it is likely
// to make sense to read the attributes of obj, which it is not for the objects
// of builtins, datetime and collections.
func fromAttributesApplicable(ts *TS, obj Value) bool {
	module := vm.PyObject_GetAttr(ts, vm.TypeValue(vm.Py_TYPE(obj)), strDunderModule.value(ts))
	if module.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return false
	}
	if !vm.PyUnicode_Check(module) {
		return false
	}
	switch name, _ := vm.PyUnicode_AsGoString(module); name {
	case "builtins", "datetime", "collections":
		return false
	}
	return true
}

// dictItem is an item that a dictIter has read: a key and a value, or the
// error in their place, or the end (ok is false and err is nil).
type dictItem struct {
	key, value input
	err        *valError
	ok         bool
}

// dictIter is the iterator that ValidatedDict::iterate gives its consumer.
// next reads the items one after the other. A consumer that asks for the last
// item, as partial mode does, reads them with step, never with both.
type dictIter struct {
	kind dictKind
	// src is the dict, or the list of the pairs of a mapping.
	src Value
	// of is the mapping, which the errors show.
	of Value
	js []jiter.Member
	// jsonKey is what the key of the last item of a JSON object points to.
	jsonKey *jiter.Value
	pos     int
	// used is the size of the dict at the start, left how many of its items
	// are not read yet.
	used, left int

	// ahead is the item after the one that step returned last.
	ahead   dictItem
	started bool
	// partial says that the last item is to be told from the others.
	partial bool
}

// iterate is ValidatedDict::iterate: it starts reading the items.
//
// orochi: the items of a dictGetAttr are left out (iterate_attributes); all
// validators ask is_py_get_attr before they come here.
func (d *validatedDict) iterate(ts *TS) (dictIter, *valError) {
	it := dictIter{kind: d.kind, src: d.py, of: d.py, js: d.js}
	switch d.kind {
	case dictExact, dictStrings:
		it.used = vm.PyDict_Size(ts, d.py)
		it.left = it.used
	case dictMapping:
		it.src = vm.PyMapping_Items(ts, d.py)
		if it.src.IsNULL() {
			return it, newValError(errMappingType(pyErrString(ts)), pythonInput(d.py))
		}
	case dictGetAttr:
		vm.PyErr_SetString(ts, vm.PyExc_SystemError, "pydantic_core: the attributes of an object cannot be iterated over")
		return it, errInternal
	}
	return it, nil
}

// length is the number of the items at the start.
func (it *dictIter) length(ts *TS) int {
	switch it.kind {
	case dictJSON:
		return len(it.js)
	case dictMapping:
		return vm.PyList_Size(ts, it.src)
	}
	return it.used
}

// next reads the next item. ok is false at the end and with an error. The key
// of a JSON object is good until the next call.
func (it *dictIter) next(ts *TS) (key, value input, ok bool, err *valError) {
	item := it.read(ts)
	return item.key, item.value, item.ok, item.err
}

// jsonKeyInput returns the key of m as an input that is good until the next
// call.
func (it *dictIter) jsonKeyInput(m *jiter.Member) input {
	if it.jsonKey == nil {
		it.jsonKey = new(jiter.Value)
	}
	*it.jsonKey = jiter.StrValue(m.Key)
	return jsonKeyInput(it.jsonKey)
}

func (it *dictIter) read(ts *TS) dictItem {
	if vm.X_Py_CheckVisit(ts) {
		return dictItem{err: errInternal}
	}
	switch it.kind {
	case dictJSON:
		if it.pos >= len(it.js) {
			return dictItem{}
		}
		m := &it.js[it.pos]
		it.pos++
		return dictItem{key: it.jsonKeyInput(m), value: jsonInput(&m.Value), ok: true}
	case dictMapping:
		items := vm.ObjectOf[vm.ListObject](it.src).ObItem
		if it.pos >= len(items) {
			return dictItem{}
		}
		pair := items[it.pos]
		it.pos++
		if vm.PyTuple_Check(pair) {
			if t := vm.ObjectOf[vm.TupleObject](pair).ObItem; len(t) == 2 {
				return dictItem{key: pythonInput(t[0]), value: pythonInput(t[1]), ok: true}
			}
		}
		return dictItem{err: newValError(errMappingType(mappingTupleError), pythonInput(it.of))}
	}
	// orochi: PyO3 panics when the dict has changed, which gives Python a
	// PanicException; here it is the RuntimeError of a loop over the dict.
	if vm.PyDict_Size(ts, it.src) != it.used {
		return changedInIteration(ts, "dictionary changed size during iteration")
	}
	if it.left < 0 {
		return changedInIteration(ts, "dictionary keys changed during iteration")
	}
	var key, value Value
	if !vm.PyDict_Next(it.src, &it.pos, &key, &value) {
		return dictItem{}
	}
	it.left--
	if it.kind == dictExact {
		return dictItem{key: pythonInput(key), value: pythonInput(value), ok: true}
	}
	// StringMapping::new_key and new_value.
	if !vm.PyUnicode_Check(key) {
		return dictItem{err: newValError(errStringType(), pythonInput(key))}
	}
	if !vm.PyUnicode_Check(value) && !vm.PyDict_Check(value) {
		return dictItem{err: newValError(errStringType(), pythonInput(value))}
	}
	return dictItem{key: stringsInput(key), value: stringsInput(value), ok: true}
}

const mappingTupleError = "Mapping items must be tuples of (key, value) pairs"

func changedInIteration(ts *TS, msg string) dictItem {
	vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, msg)
	return dictItem{err: errInternal}
}

// enumerateLastPartial makes step report the last item, in a validation that
// allows partial input.
func (it *dictIter) enumerateLastPartial(allow partialMode) { it.partial = allow.isActive() }

// step is EnumerateLastPartial::next: the next item, and in partial mode
// whether it is the last. As in the crate, the item after it is read first,
// before the consumer validates this one.
func (it *dictIter) step(ts *TS) (dictItem, bool) {
	if it.kind == dictJSON {
		// Nothing can change these.
		item := it.read(ts)
		return item, it.partial && it.pos == len(it.js)
	}
	if !it.started {
		it.started = true
		it.ahead = it.read(ts)
	}
	item := it.ahead
	if item.err == errInternal {
		return item, false
	}
	// Also after the end: a dict that the last item has changed is an error.
	it.ahead = it.read(ts)
	if it.ahead.err == errInternal {
		return it.ahead, false
	}
	return item, it.partial && !it.ahead.ok && it.ahead.err == nil
}

// lastKey is last_key: the last key, which partial mode asks for; false when
// there is none or it cannot be told.
func (d *validatedDict) lastKey(ts *TS) (input, bool) {
	switch d.kind {
	case dictJSON:
		if len(d.js) == 0 {
			return input{}, false
		}
		key := jiter.StrValue(d.js[len(d.js)-1].Key)
		return jsonKeyInput(&key), true
	case dictExact, dictStrings:
		var key, last Value
		for pos := 0; vm.PyDict_Next(d.py, &pos, &key, nil); {
			last = key
		}
		if last.IsNULL() {
			return input{}, false
		}
		if d.kind == dictExact {
			return pythonInput(last), true
		}
		return stringsInput(last), vm.PyUnicode_Check(last)
	case dictMapping:
		last := lastOfMapping(ts, d.py)
		return pythonInput(last), !last.IsNULL()
	}
	return input{}, false
}

// lastOfMapping returns the last of the keys(), or NULL. It leaves no
// exception.
func lastOfMapping(ts *TS, mapping Value) Value {
	var last Value
	keys := vm.PyObject_CallMethodNoArgs(ts, mapping, strKeys.value(ts))
	if !keys.IsNULL() {
		keys = vm.PyObject_GetIter(ts, keys)
	}
	if !keys.IsNULL() {
		for {
			key := vm.PyIter_Next(ts, keys)
			if key.IsNULL() || vm.X_Py_CheckVisit(ts) {
				break
			}
			last = key
		}
	}
	if vm.PyErr_Occurred(ts) != nil {
		// orochi: the crate asks on after an exception, for ever when every
		// call raises one. Here there is no last key then.
		vm.X_PyErr_Clear(ts)
		return vm.NULL
	}
	return last
}

/* ----- lists, tuples, sets, deques */

// seqKind says how the items of a validatedSeq are read.
type seqKind uint8

const (
	seqList seqKind = iota
	seqTuple
	seqSet // a set or a frozenset
	seqDeque
	seqIterator
	seqJSON // JsonArray
)

// validatedSeq is every ValidatedList, ValidatedTuple and ValidatedSet of the
// crate (PySequenceIterable and JsonArray).
type validatedSeq struct {
	kind seqKind
	py   Value // the container, or the iterator
	js   []jiter.Value
}

// jsonArray returns the items of a JSON array.
func (in input) jsonArray() (validatedSeq, bool) {
	if in.kind == inputJSON && in.js.Kind() == jiter.Array {
		return validatedSeq{kind: seqJSON, js: in.js.Array()}, true
	}
	return validatedSeq{}, false
}

// validateList is validate_list.
func (in input) validateList(ts *TS, strict bool) (validatedSeq, exactness, *valError) {
	if in.kind != inputPython {
		if s, ok := in.jsonArray(); ok {
			return s, exactnessExact, nil
		}
	} else if vm.PyList_Check(in.py) {
		return validatedSeq{kind: seqList, py: in.py}, exactnessExact, nil
	} else if !strict {
		if s, ok := extractSequenceIterable(ts, in.py); ok {
			return s, exactnessLax, nil
		}
	}
	return validatedSeq{}, noExactness, newValError(errListType(), in)
}

// validateDeque is validate_deque. The second result is the maxlen of a deque;
// -1 is None.
func (in input) validateDeque(ts *TS, strict bool) (validatedSeq, int, exactness, *valError) {
	if in.kind != inputPython {
		if s, ok := in.jsonArray(); ok {
			return s, -1, exactnessStrict, nil
		}
		return validatedSeq{}, -1, noExactness, newValError(errDequeType(), in)
	}
	is := isInstance(ts, in.py, getDequeType(ts))
	if is < 0 {
		return validatedSeq{}, -1, noExactness, errInternal
	}
	if is > 0 {
		maxlen, ok := dequeMaxlen(ts, in.py)
		if !ok {
			return validatedSeq{}, -1, noExactness, errInternal
		}
		return validatedSeq{kind: seqDeque, py: in.py}, maxlen, exactnessExact, nil
	}
	if !strict {
		if s, ok := extractSequenceIterable(ts, in.py); ok {
			return s, -1, exactnessLax, nil
		}
	}
	return validatedSeq{}, -1, noExactness, newValError(errDequeType(), in)
}

// validateTuple is validate_tuple.
func (in input) validateTuple(ts *TS, strict bool) (validatedSeq, exactness, *valError) {
	if in.kind != inputPython {
		if s, ok := in.jsonArray(); ok {
			return s, exactnessStrict, nil
		}
	} else if vm.PyTuple_Check(in.py) {
		return validatedSeq{kind: seqTuple, py: in.py}, exactnessExact, nil
	} else if !strict {
		if s, ok := extractSequenceIterable(ts, in.py); ok {
			return s, exactnessLax, nil
		}
	}
	return validatedSeq{}, noExactness, newValError(errTupleType(), in)
}

// validateSet is validate_set.
func (in input) validateSet(ts *TS, strict bool) (validatedSeq, exactness, *valError) {
	if in.kind != inputPython {
		if s, ok := in.jsonArray(); ok {
			return s, exactnessStrict, nil
		}
	} else if vm.PySet_Check(in.py) {
		return validatedSeq{kind: seqSet, py: in.py}, exactnessExact, nil
	} else if !strict {
		if s, ok := extractSequenceIterable(ts, in.py); ok {
			return s, exactnessLax, nil
		}
	}
	return validatedSeq{}, noExactness, newValError(errSetType(), in)
}

// validateFrozenSet is validate_frozenset.
func (in input) validateFrozenSet(ts *TS, strict bool) (validatedSeq, exactness, *valError) {
	switch {
	case in.kind == inputJSONKey:
		// The crate has the error of a set here.
		return validatedSeq{}, noExactness, newValError(errSetType(), in)
	case in.kind != inputPython:
		if s, ok := in.jsonArray(); ok {
			return s, exactnessStrict, nil
		}
	case vm.PyFrozenSet_Check(in.py):
		return validatedSeq{kind: seqSet, py: in.py}, exactnessExact, nil
	case !strict:
		if s, ok := extractSequenceIterable(ts, in.py); ok {
			return s, exactnessLax, nil
		}
	}
	return validatedSeq{}, noExactness, newValError(errFrozenSetType(), in)
}

// extractSequenceIterable is extract_sequence_iterable: what can stand for a
// list, a tuple or a set in lax mode, which is every iterable but strings and
// mappings.
func extractSequenceIterable(ts *TS, v Value) (validatedSeq, bool) {
	switch {
	case vm.PyList_Check(v):
		return validatedSeq{kind: seqList, py: v}, true
	case vm.PyTuple_Check(v):
		return validatedSeq{kind: seqTuple, py: v}, true
	case vm.PyAnySet_Check(v):
		return validatedSeq{kind: seqSet, py: v}, true
	case vm.PyUnicode_Check(v), vm.PyBytes_Check(v), vm.PyByteArray_Check(v), isMapping(ts, v):
		return validatedSeq{}, false
	}
	iter := vm.PyObject_GetIter(ts, v)
	if iter.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return validatedSeq{}, false
	}
	return validatedSeq{kind: seqIterator, py: iter}, true
}

// length is ValidatedList::len: -1 is None. It can run Python code.
func (s *validatedSeq) length(ts *TS) int {
	switch s.kind {
	case seqJSON:
		return len(s.js)
	case seqList:
		return len(vm.ObjectOf[vm.ListObject](s.py).ObItem)
	case seqTuple:
		return len(vm.ObjectOf[vm.TupleObject](s.py).ObItem)
	case seqSet:
		return vm.PySet_Size(ts, s.py)
	}
	n := vm.PyObject_Size(ts, s.py)
	if n < 0 {
		vm.X_PyErr_Clear(ts)
		return -1
	}
	return n
}

// capacity returns how many items to make room for when length returned n.
//
// orochi: a __len__ written in Python can return any number, for which the
// crate ends the process.
func (s *validatedSeq) capacity(n int) int {
	if s.kind == seqDeque || s.kind == seqIterator {
		return min(n, 1024)
	}
	return n
}

// asPyList is as_py_list: the list, or NULL when it is something else.
func (s *validatedSeq) asPyList() Value {
	if s.kind == seqList {
		return s.py
	}
	return vm.NULL
}

// iterStatus is what an iterator gives.
type iterStatus uint8

const (
	iterEnd      iterStatus = iota
	iterItem                // an item
	iterRaised              // the iterator raised an exception
	iterInternal            // an exception is set that ends the validation
)

// seqItem is an item that a seqIter has read. exc is the exception of
// iterRaised: it is not set on the thread state, because the consumer may still
// have to validate the item before.
type seqItem struct {
	in     input
	exc    Value
	status iterStatus
}

// seqIter is the iterator that ValidatedList::iterate gives its consumer. next
// reads the items one after the other. The consumers of return_enums.rs read
// them with step; nobody uses both.
type seqIter struct {
	kind   seqKind
	src    Value // the list, the tuple or the iterator
	js     []jiter.Value
	pos    int
	length int // of the list at the start

	// ahead is the item after the one that step returned last; that of a list
	// is aheadInList.
	ahead       seqItem
	aheadInList Value
	started     bool
	partial     bool
	// internal says that the exception of next ends the validation.
	internal bool
}

// iterate is ValidatedList::iterate: it starts reading the items.
func (s *validatedSeq) iterate(ts *TS) (seqIter, *valError) {
	it := seqIter{kind: s.kind, src: s.py, js: s.js}
	switch s.kind {
	case seqList:
		it.length = len(vm.ObjectOf[vm.ListObject](s.py).ObItem)
	case seqTuple, seqJSON:
	default:
		it.src = vm.PyObject_GetIter(ts, s.py)
		if it.src.IsNULL() {
			return it, errInternal
		}
	}
	return it, nil
}

// next reads the next item. ok is false at the end, and with failed, which
// says that an exception is set: see iterationError.
func (it *seqIter) next(ts *TS) (in input, ok, failed bool) {
	item := it.read(ts)
	switch item.status {
	case iterItem:
		return item.in, true, false
	case iterEnd:
		return input{}, false, false
	case iterRaised:
		vm.PyErr_SetRaisedException(ts, item.exc)
	default:
		it.internal = true
	}
	return input{}, false, true
}

// iterationError is the error for an item whose next failed. in is the
// container, index the position of the item in the location.
func (it *seqIter) iterationError(ts *TS, in input, index int) *valError {
	if it.internal {
		return errInternal
	}
	return newValErrorLoc(errIterationError(pyErrString(ts)), in, locInt(int64(index)))
}

func (it *seqIter) read(ts *TS) seqItem {
	if vm.X_Py_CheckVisit(ts) {
		return seqItem{status: iterInternal}
	}
	switch it.kind {
	case seqJSON:
		if it.pos >= len(it.js) {
			return seqItem{}
		}
		it.pos++
		return seqItem{in: jsonInput(&it.js[it.pos-1]), status: iterItem}
	case seqTuple:
		items := vm.ObjectOf[vm.TupleObject](it.src).ObItem
		if it.pos >= len(items) {
			return seqItem{}
		}
		it.pos++
		return seqItem{in: pythonInput(items[it.pos-1]), status: iterItem}
	case seqList:
		v := it.readList()
		if v.IsNULL() {
			return seqItem{}
		}
		return seqItem{in: pythonInput(v), status: iterItem}
	}
	v := vm.PyIter_Next(ts, it.src)
	switch {
	case !v.IsNULL():
		return seqItem{in: pythonInput(v), status: iterItem}
	case vm.PyErr_Occurred(ts) == nil:
		return seqItem{}
	case it.kind == seqSet:
		// orochi: PyO3 panics when the set has changed; here the RuntimeError
		// of the set's iterator ends the validation.
		return seqItem{status: iterInternal}
	}
	return seqItem{exc: vm.PyErr_GetRaisedException(ts), status: iterRaised}
}

// readList is the next item of a list, or NULL at the end. A list that has
// grown ends at its first length.
func (it *seqIter) readList() Value {
	items := vm.ObjectOf[vm.ListObject](it.src).ObItem
	if it.pos >= min(it.length, len(items)) {
		return vm.NULL
	}
	it.pos++
	return items[it.pos-1]
}

// enumerateLastPartial makes step report the last item, in a validation that
// allows partial input.
func (it *seqIter) enumerateLastPartial(allow partialMode) { it.partial = allow.isActive() }

// step is EnumerateLastPartial::next: the next item, and in partial mode
// whether it is the last. As in the crate, the item after it is read first,
// before the consumer validates this one: an iterator, and a function that
// changes the list, can tell.
func (it *seqIter) step(ts *TS) (seqItem, bool) {
	switch it.kind {
	case seqJSON: // nothing can change these two
		item := it.read(ts)
		return item, it.partial && it.pos == len(it.js)
	case seqTuple:
		item := it.read(ts)
		return item, it.partial && it.pos == len(vm.ObjectOf[vm.TupleObject](it.src).ObItem)
	case seqList:
		// As below, with nothing but the object to keep.
		if vm.X_Py_CheckVisit(ts) {
			return seqItem{status: iterInternal}, false
		}
		if !it.started {
			it.started = true
			it.aheadInList = it.readList()
		}
		v := it.aheadInList
		if v.IsNULL() {
			return seqItem{}, false
		}
		it.aheadInList = it.readList()
		return seqItem{in: pythonInput(v), status: iterItem}, it.partial && it.aheadInList.IsNULL()
	}
	if !it.started {
		it.started = true
		it.ahead = it.read(ts)
	}
	item := it.ahead
	if item.status == iterInternal {
		return item, false
	}
	// The crate asks once more after the end.
	it.ahead = it.read(ts)
	if it.ahead.status == iterInternal {
		return it.ahead, false
	}
	return item, it.partial && it.ahead.status == iterEnd
}

// stepError is any_next_error!: the error for an item of step whose status is
// iterRaised or iterInternal.
func (item *seqItem) stepError(ts *TS, in input, index int) *valError {
	if item.status == iterInternal {
		return errInternal
	}
	vm.PyErr_SetRaisedException(ts, item.exc)
	return newValErrorLoc(errIterationError(pyErrString(ts)), in, locInt(int64(index)))
}

/* ----- validate_iter */

// genericIterator is GenericIterator: the iterator that a lazy generator reads,
// with the input, which the errors show.
//
// orochi: the crate copies a JSON array so that it outlives the text; Go's
// collector keeps the text.
type genericIterator struct {
	obj   input
	iter  Value // NULL when obj is JSON
	index int
}

// validateIter is validate_iter.
func (in input) validateIter(ts *TS) (genericIterator, *valError) {
	switch in.kind {
	case inputPython:
		if vm.PyObject_GetIter(ts, in.py).IsNULL() {
			vm.X_PyErr_Clear(ts)
			break
		}
		// The crate asks a second time.
		iter := vm.PyObject_GetIter(ts, in.py)
		if iter.IsNULL() {
			return genericIterator{}, errInternal
		}
		return genericIterator{obj: in, iter: iter}, nil
	case inputJSON:
		switch in.js.Kind() {
		case jiter.Array:
			return genericIterator{obj: in}, nil
		case jiter.Str:
			return genericIterator{obj: stringToVec(in.js.Str())}, nil
		case jiter.Object:
			// The keys, as Python iterates over a dict.
			members := in.js.Object()
			keys := make([]jiter.Value, len(members))
			for i := range members {
				keys[i] = jiter.StrValue(members[i].Key)
			}
			return genericIterator{obj: jsonArrayInput(keys)}, nil
		}
	case inputJSONKey:
		return genericIterator{obj: stringToVec(in.js.Str())}, nil
	}
	return genericIterator{}, newValError(errIterableType(), in)
}

// stringToVec is string_to_vec: the characters of s as a JSON array.
func stringToVec(s string) input {
	chars := make([]jiter.Value, 0, utf8.RuneCountInString(s))
	for len(s) != 0 {
		_, size := utf8.DecodeRuneInString(s)
		chars = append(chars, jiter.StrValue(s[:size]))
		s = s[size:]
	}
	return jsonArrayInput(chars)
}

func jsonArrayInput(items []jiter.Value) input {
	v := jiter.ArrayValue(items)
	return jsonInput(&v)
}

// next is GenericPyIterator::next and GenericJsonIterator::next. With
// iterRaised the exception is set.
func (it *genericIterator) next(ts *TS) (input, iterStatus) {
	if it.obj.kind == inputJSON {
		items := it.obj.js.Array()
		if it.index >= len(items) {
			return input{}, iterEnd
		}
		it.index++
		return jsonInput(&items[it.index-1]), iterItem
	}
	v := vm.PyIter_Next(ts, it.iter)
	if v.IsNULL() {
		if vm.PyErr_Occurred(ts) != nil {
			return input{}, iterRaised
		}
		return input{}, iterEnd
	}
	it.index++
	return pythonInput(v), iterItem
}
