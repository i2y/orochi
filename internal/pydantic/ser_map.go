// Translates the serializers of pydantic-core for mappings:
// src/serializers/type_serializers/dict.rs, frozendict.rs, ordered_dict.rs and
// counter.rs. The inference shares the loop.

package pydantic

import (
	"fmt"

	"github.com/i2y/orochi/internal/vm"
)

// serPairs gives the entries of a mapping: those of dict; or, when items is
// set, the pairs in this list; or, when dataclass is set, the fields of this
// instance, where dict is its __dataclass_fields__.
type serPairs struct {
	dict serDictIter

	items Value
	pos   int

	dataclass, marker Value
}

// fromItems sets p to the pairs that value.items() gives. The dict functions of
// the C API do not see how an OrderedDict was reordered.
func (p *serPairs) fromItems(ts *TS, value Value) bool {
	p.items = vm.PyMapping_Items(ts, value)
	return !p.items.IsNULL()
}

// next stores the next entry and returns 1, or returns 0 at the end, or -1 with
// an exception set.
func (p *serPairs) next(ts *TS, key, value *Value) int {
	if !p.items.IsNULL() {
		item, ok := seqAt(p.items, p.pos)
		if !ok {
			return 0
		}
		p.pos++
		return pairOf(ts, item, key, value)
	}
	for {
		r := p.dict.next(ts, key, value)
		if r != 1 || p.dataclass.IsNULL() {
			return r
		}
		// *value is a dataclasses.Field.
		kind := vm.PyObject_GetAttr(ts, *value, strUnderFieldType.value(ts))
		if kind.IsNULL() {
			return -1
		}
		if !vm.Is(kind, p.marker) {
			continue
		}
		if !vm.PyUnicode_Check(*key) {
			notInstance(ts, *key, "str")
			return -1
		}
		if *value = vm.PyObject_GetAttr(ts, p.dataclass, *key); value.IsNULL() {
			return -1
		}
		return 1
	}
}

// pairOf is extract::<(Bound<PyAny>, Bound<PyAny>)>. It returns 1, or -1 with
// an exception set.
func pairOf(ts *TS, item Value, key, value *Value) int {
	if !vm.PyTuple_Check(item) {
		notInstance(ts, item, "tuple")
		return -1
	}
	pair := vm.ObjectOf[vm.TupleObject](item).ObItem
	if len(pair) != 2 {
		setError(ts, vm.PyExc_ValueError, fmt.Sprintf("expected tuple of length 2, but got tuple of length %d", len(pair)))
		return -1
	}
	*key, *value = pair[0], pair[1]
	return 1
}

// castMapping is cast::<PyMapping>, in a function that writes to w or makes an
// object: it fails unless v is one.
func castMapping(ts *TS, v Value, w *jsonWriter) bool {
	return isMapping(ts, v) || w.castFailed(ts, v, "Mapping")
}

// serMapping serializes the entries of pairs to out. The include and exclude
// for the value of an entry are also those for its key when keysKeep is set,
// and else the key has none.
func serMapping(ts *TS, pairs *serPairs, keySer, valueSer typeSerializer, filter *schemaFilter, out serMap, keysKeep bool, st *serState) Value {
	given := st.incEx
	unfiltered := filter == nil && given.empty()
	switch keySer.(type) {
	case anySerializer, strSerializer:
		out.plainKeys = true
	}
	for {
		var key, value Value
		switch pairs.next(ts, &key, &value) {
		case -1:
			return vm.NULL
		case 0:
			return out.end()
		}
		if out.stop(ts) {
			return vm.NULL
		}
		if unfiltered {
			if !out.entry(ts, key, value, keySer, valueSer, given, st) {
				return vm.NULL
			}
			continue
		}
		next, r := filter.keyFilter(ts, key, given)
		if r == filterError {
			return vm.NULL
		}
		if r == filterOmit {
			continue
		}
		if keysKeep {
			st.incEx = next
		} else {
			st.incEx = incEx{}
		}
		ok := out.entry(ts, key, value, keySer, valueSer, next, st)
		st.incEx = given
		if !ok {
			return vm.NULL
		}
	}
}

// entry is serialize_entry: it serializes key with the include and exclude of
// st, and value with next.
func (m *serMap) entry(ts *TS, key, value Value, keySer, valueSer typeSerializer, next incEx, st *serState) bool {
	plain := m.plainKeys && vm.PyUnicode_CheckExact(key)
	if plain && m.w != nil {
		m.state = m.w.beginValue(m.state)
		if !m.w.pyStr(ts, key) {
			// Not for a MemoryError, which pyStr raises too.
			if _, isStr := keySer.(strSerializer); !isStr || !vm.PyErr_ExceptionMatches(ts, vm.PyExc_UnicodeEncodeError) {
				return false
			}
			// The key has a lone surrogate, which only this serializer replaces.
			vm.PyErr_Clear(ts)
			m.w.str(toStringLossy(key))
		}
		m.w.colon()
		st.setIncEx(next)
		if !serToJSON(ts, valueSer, value, m.w, st) {
			return false
		}
		m.w.endValue()
		return true
	}
	if plain && (st.extra.mode != serModeJSON || vm.PyUnicode_IS_ASCII(vm.ObjectOf[vm.StrObject](key))) {
		// The key is itself. The crate makes a new str from the text; one with a
		// lone surrogate has none.
	} else if m.w == nil && st.extra.mode != serModeJSON {
		key = serToPython(ts, keySer, key, st)
		if key.IsNULL() {
			return false
		}
	} else {
		text, ok := serJSONKey(ts, keySer, key, st)
		if !ok {
			return false
		}
		if m.w != nil {
			st.incEx = next
			m.state = m.w.key(m.state, text)
			if !serToJSON(ts, valueSer, value, m.w, st) {
				return false
			}
			m.w.endValue()
			return true
		}
		key = vm.PyUnicode_FromString(text)
	}
	st.setIncEx(next)
	value = serToPython(ts, valueSer, value, st)
	return !value.IsNULL() && vm.PyDict_SetItem(ts, m.dict, key, value) >= 0
}

// newMapping makes the frozendict, OrderedDict or Counter of dict.
func newMapping(ts *TS, st *serState, ob obType, dict Value) Value {
	switch ob {
	case obFrozendict:
		return vm.PyFrozenDict_New(ts, dict)
	case obOrderedDict:
		return vm.PyObject_CallOneArg(ts, st.extra.lookup.orderedDict, dict)
	}
	return vm.PyObject_CallOneArg(ts, st.extra.lookup.counter, dict)
}

// mappingSerializer is DictSerializer, FrozenDictSerializer,
// OrderedDictSerializer and CounterSerializer.
type mappingSerializer struct {
	noLaxRetry
	ob         obType
	typ        string // EXPECTED_TYPE
	key, value typeSerializer
	filter     *schemaFilter // of the hashes of keys
	name       string
}

func init() {
	for ob, typ := range map[obType]string{
		obDict: "dict", obFrozendict: "frozendict", obOrderedDict: "ordered-dict", obCounter: "counter",
	} {
		registerSerializer(typ, func(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
			s := &mappingSerializer{ob: ob, typ: typ}
			if s.key = buildSubSerializerOrAny(ts, schema, config, strKeysSchema, defs); s.key == nil {
				return nil
			}
			if s.value = buildSubSerializerOrAny(ts, schema, config, strValuesSchema, defs); s.value == nil {
				return nil
			}
			var ok bool
			if s.filter, ok = hashFilterFromSchema(ts, schema); !ok {
				return nil
			}
			s.name = typ + "[" + s.key.getName() + ", " + s.value.getName() + "]"
			return s
		})
	}
}

// takes says whether value is of the type of s. ok is false when an exception
// is set.
func (s *mappingSerializer) takes(ts *TS, value Value, st *serState) (is, ok bool) {
	var class Value
	switch s.ob {
	case obDict:
		return vm.PyDict_Check(value), true
	case obFrozendict:
		return vm.PyFrozenDict_Check(value), true
	case obOrderedDict:
		class = st.extra.lookup.orderedDict
	case obCounter:
		class = st.extra.lookup.counter
	}
	if r := vm.PyObject_IsInstance(ts, value, class); r <= 0 {
		return false, r == 0
	}
	if s.ob == obOrderedDict {
		return true, castMapping(ts, value, nil)
	}
	_, ok = asDict(ts, value)
	return true, ok
}

func (s *mappingSerializer) serialize(ts *TS, value Value, w *jsonWriter, st *serState) Value {
	is, ok := s.takes(ts, value, st)
	switch {
	case !ok:
		return vm.NULL
	case !is:
		return serFallback(ts, s.name, value, w, st)
	}
	var pairs serPairs
	var length int
	if s.ob == obOrderedDict {
		if !pairs.fromItems(ts, value) {
			return vm.NULL
		}
		length = seqLen(pairs.items)
	} else {
		pairs.dict = newSerDictIter(ts, value)
		length = pairs.dict.size
	}
	out := serMap{w: w}
	if w == nil {
		out.dict = vm.PyDict_NewPresized(length, true)
	} else {
		out.state = w.beginObject(length)
	}
	result := serMapping(ts, &pairs, s.key, s.value, s.filter, out, w != nil, st)
	if result.IsNULL() || w != nil || s.ob == obDict || st.extra.mode == serModeJSON {
		return result
	}
	return newMapping(ts, st, s.ob, result)
}

func (s *mappingSerializer) toPython(ts *TS, value Value, st *serState) Value {
	return s.serialize(ts, value, nil, st)
}

func (s *mappingSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	return !s.serialize(ts, value, w, st).IsNULL()
}

func (s *mappingSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	return st.invalidAsJSONKey(ts, s.name, s.typ, key)
}

func (s *mappingSerializer) getName() string { return s.name }
