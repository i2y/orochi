// Translates pydantic-core's src/serializers/filter.rs: the include and
// exclude arguments, and those of the schema.

package pydantic

import (
	"github.com/i2y/orochi/internal/vm"
)

// filterResult is what a filter says of an item.
type filterResult uint8

const (
	filterError filterResult = iota // an exception is set
	filterOmit
	filterKeep
)

// schemaFilter is SchemaFilter: the include and exclude of the schema, of
// indexes (SchemaFilter<usize>) or of the hashes of keys
// (SchemaFilter<isize>). A nil set is None. nil is AnyFilter, and also an
// empty SchemaFilter, which decides alike.
type schemaFilter struct {
	include, exclude map[int64]struct{}
}

// indexFilterFromSchema is SchemaFilter::<usize>::from_schema.
func indexFilterFromSchema(ts *TS, schema Value) (*schemaFilter, bool) {
	ser, ok := schemaDict(ts, schema, strSerialization)
	if !ok || ser.IsNULL() {
		return nil, ok
	}
	return buildSchemaFilter(ts, ser, func(ts *TS, item Value) (int64, bool) {
		n, ok := extractUsize(ts, item)
		return int64(n), ok
	})
}

// hashFilterFromSchema is SchemaFilter::<isize>::from_set_hash of the include
// and exclude of schema["serialization"], which dict serializers use.
func hashFilterFromSchema(ts *TS, schema Value) (*schemaFilter, bool) {
	ser, ok := schemaDict(ts, schema, strSerialization)
	if !ok || ser.IsNULL() {
		return nil, ok
	}
	return buildSchemaFilter(ts, ser, func(ts *TS, item Value) (int64, bool) {
		hash := vm.PyObject_Hash(ts, item)
		return int64(hash), hash != -1
	})
}

func buildSchemaFilter(ts *TS, ser Value, number func(*TS, Value) (int64, bool)) (*schemaFilter, bool) {
	var sets [2]map[int64]struct{}
	for i, key := range [2]internedString{strInclude, strExclude} {
		v, ok := schemaGet(ts, ser, key)
		if !ok {
			return nil, false
		}
		if v.IsNULL() || vm.Is(v, vm.Py_None) {
			continue
		}
		if !vm.PySet_Check(v) {
			notInstance(ts, v, "set")
			return nil, false
		}
		set := map[int64]struct{}{}
		ok = forEachItem(ts, v, func(item Value) bool {
			n, ok := number(ts, item)
			if ok {
				set[n] = struct{}{}
			}
			return ok
		})
		if !ok {
			return nil, false
		}
		sets[i] = set
	}
	if sets[0] == nil && sets[1] == nil {
		return nil, true
	}
	return &schemaFilter{include: sets[0], exclude: sets[1]}, true
}

// forEachItem calls f with each item of the iterable v until it returns false.
func forEachItem(ts *TS, v Value, f func(item Value) bool) bool {
	it := vm.PyObject_GetIter(ts, v)
	if it.IsNULL() {
		return false
	}
	for {
		var item Value
		switch vm.PyIter_NextItem(ts, it, &item) {
		case -1:
			return false
		case 0:
			return true
		}
		if vm.X_Py_CheckVisit(ts) || !f(item) {
			return false
		}
	}
}

func (f *schemaFilter) explicitInclude(n int64) bool {
	if f == nil || f.include == nil {
		return false
	}
	_, found := f.include[n]
	return found
}

func (f *schemaFilter) defaultFilter(n int64) bool {
	if f == nil {
		return true
	}
	if f.include != nil {
		if _, found := f.include[n]; !found {
			return false
		}
	}
	if f.exclude != nil {
		if _, found := f.exclude[n]; found {
			return false
		}
	}
	return true
}

// seqFilter is SequenceFilter: the filters for the items of one sequence.
// length is -1 when it is not known.
type seqFilter struct {
	schema   *schemaFilter
	given    incEx
	length   int
	resolved bool // given has no negative index left
}

func newSeqFilter(schema *schemaFilter, st *serState, length int) seqFilter {
	return seqFilter{schema: schema, given: st.incEx, length: length, resolved: st.incEx.empty()}
}

// resolve maps the negative indexes of the arguments (SequenceFilter::resolved).
func (f *seqFilter) resolve(ts *TS) bool {
	if f.resolved {
		return true
	}
	for _, v := range [2]*Value{&f.given.include, &f.given.exclude} {
		if !v.IsNULL() {
			mapped := mapNegativeIndices(ts, *v, f.length)
			if mapped.IsNULL() {
				return false
			}
			*v = mapped
		}
	}
	f.resolved = true
	return true
}

// index says what to do with the item at index i, and with which arguments.
func (f *seqFilter) index(ts *TS, i int) (incEx, filterResult) {
	if f.schema == nil && f.given.empty() {
		return incEx{}, filterKeep
	}
	if !f.resolve(ts) {
		return incEx{}, filterError
	}
	return f.schema.filter(ts, vm.MakeInt(int64(i)), int64(i), f.given)
}

func mapNegativeIndex(ts *TS, v Value, length int) Value {
	if length >= 0 {
		m := vm.PyObject_CallMethodOneArg(ts, v, strDunderMod.value(ts), vm.MakeInt(int64(length)))
		if m.IsNULL() {
			vm.X_PyErr_Clear(ts)
			return v
		}
		return m
	}
	lt := vm.PyObject_RichCompare(ts, v, vm.MakeInt(0), vm.Py_LT)
	negative := -1
	if !lt.IsNULL() {
		negative = vm.PyObject_IsTrue(ts, lt)
	}
	if negative > 0 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Negative indices cannot be used to exclude items on unsized iterables")
		return vm.NULL
	}
	if negative < 0 {
		vm.X_PyErr_Clear(ts)
	}
	return v
}

func mapNegativeIndices(ts *TS, v Value, length int) Value {
	switch {
	case vm.PyDict_Check(v):
		out := vm.PyDict_New()
		ok := forEachEntry(ts, v, func(key, value Value) bool {
			key = mapNegativeIndex(ts, key, length)
			return !key.IsNULL() && vm.PyDict_SetItem(ts, out, key, value) >= 0
		})
		if !ok {
			return vm.NULL
		}
		return out
	case vm.PySet_Check(v):
		out := vm.PySet_New(ts, vm.NULL)
		ok := forEachItem(ts, v, func(item Value) bool {
			item = mapNegativeIndex(ts, item, length)
			return !item.IsNULL() && vm.PySet_Add(ts, out, item) >= 0
		})
		if !ok {
			return vm.NULL
		}
		return out
	}
	// Returned as it is: the filter raises the error.
	return v
}

// keyFilter is key_filter of SchemaFilter<isize> and AnyFilter: what to do
// with the entry of a dict whose key is key.
func (f *schemaFilter) keyFilter(ts *TS, key Value, given incEx) (incEx, filterResult) {
	if f == nil {
		if given.empty() {
			return incEx{}, filterKeep
		}
		return f.filter(ts, key, 0, given)
	}
	hash := vm.PyObject_Hash(ts, key)
	if hash == -1 {
		return incEx{}, filterError
	}
	return f.filter(ts, key, int64(hash), given)
}

// filter is FilterLogic::filter: whether to omit the item, and else the
// arguments for it.
func (f *schemaFilter) filter(ts *TS, key Value, number int64, given incEx) (incEx, filterResult) {
	var next incEx
	if exclude := given.exclude; !exclude.IsNULL() && !vm.Is(exclude, vm.Py_None) {
		if vm.PyDict_Check(exclude) {
			value, ok := mergeAllValue(ts, exclude, key)
			if !ok {
				return incEx{}, filterError
			}
			if !value.IsNULL() {
				if isEllipsisLike(value) {
					return incEx{}, filterOmit
				}
				next.exclude = value
			}
		} else {
			switch filterContains(ts, exclude, key) {
			case containsYes:
				return incEx{}, filterOmit
			case containsError:
				return incEx{}, filterError
			case containsNoMethod:
				vm.PyErr_SetString(ts, vm.PyExc_TypeError, "`exclude` argument must be a set or dict.")
				return incEx{}, filterError
			}
		}
	}

	if include := given.include; !include.IsNULL() && !vm.Is(include, vm.Py_None) {
		found := false
		if vm.PyDict_Check(include) {
			value, ok := mergeAllValue(ts, include, key)
			if !ok {
				return incEx{}, filterError
			}
			if found = !value.IsNULL(); found && !isEllipsisLike(value) {
				next.include = value
			}
		} else {
			switch filterContains(ts, include, key) {
			case containsYes:
				found = true
			case containsError:
				return incEx{}, filterError
			case containsNoMethod:
				vm.PyErr_SetString(ts, vm.PyExc_TypeError, "`include` argument must be a set or dict.")
				return incEx{}, filterError
			}
		}
		if found {
			return next, filterKeep
		}
		if !f.explicitInclude(number) {
			return incEx{}, filterOmit
		}
	}

	if !next.exclude.IsNULL() || f.defaultFilter(number) {
		return next, filterKeep
	}
	return incEx{}, filterOmit
}

type containsResult uint8

const (
	containsError containsResult = iota
	containsNo
	containsYes
	containsNoMethod // no __contains__, or it failed
)

func boolContains(r int) containsResult {
	switch r {
	case -1:
		return containsError
	case 0:
		return containsNo
	}
	return containsYes
}

// filterContains looks for key and for "__all__" in v, a set or an object
// with a method __contains__ (check_contains).
func filterContains(ts *TS, v, key Value) containsResult {
	all := strDunderAll.value(ts)
	if vm.PySet_Check(v) {
		if r := vm.PySet_Contains(ts, v, key); r != 0 {
			return boolContains(r)
		}
		return boolContains(vm.PySet_Contains(ts, v, all))
	}
	method := vm.PyObject_GetAttr(ts, v, strDunderContains.value(ts))
	if method.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return containsNoMethod
	}
	result := vm.PyObject_CallOneArg(ts, method, key)
	if result.IsNULL() {
		vm.X_PyErr_Clear(ts)
		return containsNoMethod
	}
	if r := vm.PyObject_IsTrue(ts, result); r != 0 {
		return boolContains(r)
	}
	if result = vm.PyObject_CallOneArg(ts, method, all); result.IsNULL() {
		return containsError
	}
	return boolContains(vm.PyObject_IsTrue(ts, result))
}

// isEllipsisLike takes True too, for compatibility with pydantic V1.
func isEllipsisLike(v Value) bool { return vm.Is(v, vm.Py_Ellipsis) || vm.Is(v, vm.Py_True) }

// mergeAllValue is merge_all_value: the values of key and "__all__" in dict,
// merged as pydantic V1 does, or NULL.
func mergeAllValue(ts *TS, dict, key Value) (Value, bool) {
	var item, all Value
	if vm.PyDict_GetItemRef(ts, dict, key, &item) < 0 ||
		vm.PyDict_GetItemRef(ts, dict, strDunderAll.value(ts), &all) < 0 {
		return vm.NULL, false
	}
	switch {
	case item.IsNULL():
		return all, true
	case all.IsNULL() || isEllipsisLike(item) || isEllipsisLike(all):
		return item, true
	}
	itemDict := filterAsDict(ts, item)
	if itemDict.IsNULL() {
		return vm.NULL, false
	}
	merged := mergeFilterDicts(ts, itemDict, all)
	return merged, !merged.IsNULL()
}

func filterAsDict(ts *TS, v Value) Value {
	if vm.PyDict_Check(v) {
		return vm.PyDict_Copy(ts, v)
	}
	if vm.PySet_Check(v) {
		dict := vm.PyDict_New()
		if !forEachItem(ts, v, func(item Value) bool {
			return vm.PyDict_SetItem(ts, dict, item, vm.Py_Ellipsis) >= 0
		}) {
			return vm.NULL
		}
		return dict
	}
	vm.PyErr_SetString(ts, vm.PyExc_TypeError,
		"`include` and `exclude` must be of type `dict[str | int, <recursive> | ...] | set[str | int | ...]`")
	return vm.NULL
}

func mergeFilterDicts(ts *TS, itemDict, all Value) Value {
	// orochi: arguments can be nested deeper than the stack allows, or have the
	// same dict many times.
	if vm.X_Py_CheckVisit(ts) || vm.Py_EnterRecursiveCall(ts, " while merging include and exclude") != 0 {
		return vm.NULL
	}
	defer vm.Py_LeaveRecursiveCall(ts)

	itemDict = vm.PyDict_Copy(ts, itemDict)
	if itemDict.IsNULL() {
		return vm.NULL
	}
	ok := false
	switch {
	case vm.PyDict_Check(all):
		ok = forEachEntry(ts, all, func(allKey, allValue Value) bool {
			var item Value
			switch vm.PyDict_GetItemRef(ts, itemDict, allKey, &item) {
			case -1:
				return false
			case 0:
				return vm.PyDict_SetItem(ts, itemDict, allKey, allValue) >= 0
			}
			if isEllipsisLike(item) {
				return true
			}
			dict := filterAsDict(ts, item)
			if dict.IsNULL() {
				return false
			}
			// An ellipsis for all does not replace the value of the item.
			if isEllipsisLike(allValue) {
				return true
			}
			merged := mergeFilterDicts(ts, dict, allValue)
			return !merged.IsNULL() && vm.PyDict_SetItem(ts, itemDict, allKey, merged) >= 0
		})
	case vm.PySet_Check(all):
		ok = forEachItem(ts, all, func(item Value) bool {
			r := vm.PyDict_Contains(ts, itemDict, item)
			return r > 0 || r == 0 && vm.PyDict_SetItem(ts, itemDict, item, vm.Py_Ellipsis) >= 0
		})
	default:
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"'__all__' key of `include` and `exclude` must be of type `dict[str | int, <recursive> | ...] | set[str | int | ...]`")
	}
	if !ok {
		return vm.NULL
	}
	return itemDict
}

// forEachEntry calls f with each entry of the dict d until it returns false.
//
// orochi: where the crate panics since d changed meanwhile, RuntimeError is
// raised.
func forEachEntry(ts *TS, d Value, f func(key, value Value) bool) bool {
	it := newSerDictIter(ts, d)
	for {
		var key, value Value
		switch it.next(ts, &key, &value) {
		case -1:
			return false
		case 0:
			return true
		}
		if vm.X_Py_CheckVisit(ts) || !f(key, value) {
			return false
		}
	}
}

// serDictIter goes over the entries of a dict (BoundDictIterator).
type serDictIter struct {
	dict Value
	size int
	pos  int
	left int
}

func newSerDictIter(ts *TS, d Value) serDictIter {
	n := vm.PyDict_Size(ts, d)
	return serDictIter{dict: d, size: n, left: n}
}

// next stores the next entry and returns 1, or returns 0 at the end, or -1
// with an exception set.
func (it *serDictIter) next(ts *TS, key, value *Value) int {
	if vm.PyDict_Size(ts, it.dict) != it.size {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "dictionary changed size during iteration")
		return -1
	}
	if !vm.PyDict_Next(it.dict, &it.pos, key, value) {
		return 0
	}
	if it.left == 0 {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "dictionary keys changed during iteration")
		return -1
	}
	it.left--
	return 1
}
