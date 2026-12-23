// Translates pydantic-core's src/serializers/type_serializers/union.rs.

package pydantic

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

func init() {
	registerSerializer("union", buildUnionSerializer)
	registerSerializer("tagged-union", buildTaggedUnionSerializer)
}

// unionSerializer is UnionSerializer, and TaggedUnionSerializer when
// discriminator is set.
type unionSerializer struct {
	choices []typeSerializer
	name    string // made at the first use for a tagged union

	discriminator *discriminator
	lookup        Value `gc:"items"` // the dict of the tags and the indexes of the choices
	tags          []unionTag
}

// unionTag is a tag of a tagged union, for its Debug.
type unionTag struct {
	key  Value
	hash int64
}

func buildUnionSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	v, ok := schemaReqList(ts, schema, strChoices)
	if !ok {
		return nil
	}
	list := vm.ObjectOf[vm.ListObject](v)
	s := &unionSerializer{}
	for i := 0; i < len(list.ObItem); i++ {
		choice := list.ObItem[i]
		if vm.PyTuple_Check(choice) {
			items := vm.ObjectOf[vm.TupleObject](choice).ObItem
			if len(items) == 0 {
				setError(ts, vm.PyExc_IndexError, "tuple index out of range")
				return nil
			}
			choice = items[0]
		}
		if !s.addChoice(ts, choice, config, defs) {
			return nil
		}
	}
	switch len(s.choices) {
	case 0:
		raiseSchemaError(ts, "One or more union choices required")
		return nil
	case 1:
		return s.choices[0]
	}
	s.name = s.joinNames("Union[")
	return s
}

func (s *unionSerializer) addChoice(ts *TS, schema, config Value, defs *serDefinitionsBuilder) bool {
	schema, ok := asDict(ts, schema)
	if !ok {
		return false
	}
	choice := buildSerializer(ts, schema, config, defs)
	if choice == nil {
		return false
	}
	s.choices = append(s.choices, choice)
	return true
}

func (s *unionSerializer) joinNames(prefix string) string {
	names := make([]string, len(s.choices))
	for i, choice := range s.choices {
		names[i] = choice.getName()
	}
	return prefix + strings.Join(names, ", ") + "]"
}

func buildTaggedUnionSerializer(ts *TS, schema, config Value, defs *serDefinitionsBuilder) typeSerializer {
	raw, ok := schemaReq(ts, schema, strDiscriminator)
	if !ok {
		return nil
	}
	s := &unionSerializer{lookup: vm.PyDict_New()}
	if s.discriminator, ok = newDiscriminator(ts, raw); !ok {
		return nil
	}
	choices, ok := schemaReqDict(ts, schema, strChoices)
	if !ok {
		return nil
	}
	ok = forEachEntry(ts, choices, func(tag, choice Value) bool {
		if !s.addChoice(ts, choice, config, defs) {
			return false
		}
		hash := vm.PyObject_Hash(ts, tag)
		if hash == -1 {
			return false
		}
		s.tags = append(s.tags, unionTag{tag, int64(hash)})
		return vm.PyDict_SetItem(ts, s.lookup, tag, vm.MakeInt(int64(len(s.choices)-1))) >= 0
	})
	switch {
	case !ok:
		return nil
	case len(s.choices) == 0:
		raiseSchemaError(ts, "One or more union choices required")
		return nil
	case len(s.choices) == 1:
		return s.choices[0]
	}
	return s
}

/* ----- the choice */

// unionCall is one serialization by a union: that of value, or of value as a
// key when key is set. The results of its functions are the object or, for a
// key, None with the text in text. They are NULL when no choice took value.
type unionCall struct {
	value Value
	key   bool
	text  string
}

// selector calls the serializer s with the check level check.
func (c *unionCall) selector(ts *TS, s typeSerializer, check serCheck, st *serState) Value {
	outer := st.check
	st.check = check
	var result Value
	if !c.key {
		result = serToPython(ts, s, c.value, st)
	} else if text, ok := serJSONKey(ts, s, c.value, st); ok {
		c.text, result = text, vm.Py_None
	}
	st.check = outer
	return result
}

// initialCheckLevel is initial_check_level: strict in the outermost union
// (in_top_level_union), and else what the outer one asks for.
func initialCheckLevel(st *serState) serCheck {
	if st.check == serCheckNone {
		return serCheckStrict
	}
	return st.check
}

// serialize tries the choices. NULL means that an exception is set or, when
// infer is true, that the value is to be inferred.
func (s *unionSerializer) serialize(ts *TS, c *unionCall, st *serState) (result Value, infer bool) {
	if s.discriminator == nil {
		return s.leftToRight(ts, c, st)
	}
	index, ok := s.choiceOf(ts, c.value)
	if !ok {
		return vm.NULL, false
	}
	top := st.check == serCheckNone
	if index < 0 {
		if top {
			st.warnings.register(&unexpectedValue{
				message:    "Defaulting to left to right union serialization - failed to get discriminator value for tagged union serialization",
				hasMessage: true, inputValue: c.value,
			})
		}
		return s.leftToRight(ts, c, st)
	}
	choice := s.choices[index]
	if result = c.selector(ts, choice, initialCheckLevel(st), st); !result.IsNULL() || !top {
		// In a nested union the outer one goes on with the error.
		return result, false
	}
	if runEnded(ts) {
		return vm.NULL, false
	}
	err := vm.PyErr_GetRaisedException(ts)
	if s.retryWithLaxCheck() {
		if result = c.selector(ts, choice, serCheckLax, st); !result.IsNULL() || runEnded(ts) {
			return result, false
		}
		vm.X_PyErr_Clear(ts)
	}
	// The tag is that of one choice, so the others are not tried.
	st.warnings.registerException(ts, err)
	return vm.NULL, true
}

// leftToRight is UnionChoices::serialize.
func (s *unionSerializer) leftToRight(ts *TS, c *unionCall, st *serState) (result Value, infer bool) {
	var buf [smallUnionThreshold]Value
	errors := buf[:0]
	check := initialCheckLevel(st)
	for _, choice := range s.choices {
		if result = c.selector(ts, choice, check, st); !result.IsNULL() {
			return result, false
		}
		if runEnded(ts) {
			return vm.NULL, false
		}
		errors = append(errors, vm.PyErr_GetRaisedException(ts))
	}
	// The error of a union has the texts of all errors below it.
	if vm.X_Py_CheckVisit(ts) {
		return vm.NULL, false
	}
	if st.check != serCheckNone {
		raiseUnionErrors(ts, append([]Value(nil), errors...))
		return vm.NULL, false
	}
	if s.retryWithLaxCheck() {
		for _, choice := range s.choices {
			if result = c.selector(ts, choice, serCheckLax, st); !result.IsNULL() || runEnded(ts) {
				return result, false
			}
			vm.X_PyErr_Clear(ts)
		}
	}
	for _, err := range errors {
		st.warnings.registerException(ts, err)
	}
	return vm.NULL, true
}

// runEnded reports whether the exception that is set is the interrupt of the end
// of the run or the MemoryError of the memory limit.
//
// orochi: the crate tries the next choice after every exception. After these
// two, each choice of all the unions around would collect errors in vain.
func runEnded(ts *TS) bool {
	typ := vm.PyErr_Occurred(ts)
	return typ == vm.PyExc_MemoryError || typ == vm.PyExc_KeyboardInterrupt
}

// registerException registers the exception of a choice as a warning.
func (c *collectWarnings) registerException(ts *TS, err Value) {
	if c.mode == warningsNone {
		return
	}
	if isInstanceOf(ts, err, classPydanticSerializationUnexpectedValue) {
		u := vm.ObjectOf[unexpectedValueObject](err).unexpectedValue
		c.register(&u)
		return
	}
	vm.PyErr_SetRaisedException(ts, err)
	c.registerText(takeErrorText(ts))
}

// choiceOf returns the index of the choice for the tag of value, or -1. It
// returns false when the tag has no hash.
func (s *unionSerializer) choiceOf(ts *TS, value Value) (int, bool) {
	tag := s.tagOf(ts, value)
	if tag.IsNULL() {
		return -1, true
	}
	// PyHashTable asks for the hash itself, so the error is not that of a dict.
	if vm.PyObject_Hash(ts, tag) == -1 {
		return -1, false
	}
	var index Value
	switch vm.PyDict_GetItemRef(ts, s.lookup, tag, &index) {
	case -1:
		return -1, false
	case 0:
		return -1, true
	}
	return int(vm.PyLong_AsLong(ts, index)), true
}

// tagOf is get_discriminator_value: NULL when there is none, also after an
// exception.
func (s *unionSerializer) tagOf(ts *TS, value Value) Value {
	if f := s.discriminator.function; !f.IsNULL() {
		tag := vm.PyObject_CallOneArg(ts, f, value)
		if tag.IsNULL() {
			vm.X_PyErr_Clear(ts)
		}
		return tag
	}
	isDict := vm.PyDict_Check(value)
	for i := range s.discriminator.paths {
		path := &s.discriminator.paths[i]
		var tag Value
		var ok bool
		if isDict {
			tag, ok = path.pyGetDictItem(ts, value)
		} else {
			tag, ok = path.simplePyGetAttr(ts, value)
		}
		switch {
		case !ok:
			vm.X_PyErr_Clear(ts)
		case !tag.IsNULL():
			return tag
		}
	}
	return vm.NULL
}

func (s *unionSerializer) toPython(ts *TS, value Value, st *serState) Value {
	c := unionCall{value: value}
	result, infer := s.serialize(ts, &c, st)
	if infer {
		return inferToPython(ts, value, st)
	}
	return result
}

func (s *unionSerializer) jsonKey(ts *TS, key Value, st *serState) (string, bool) {
	c := unionCall{value: key, key: true}
	result, infer := s.serialize(ts, &c, st)
	if infer {
		return inferJSONKey(ts, key, st)
	}
	return c.text, !result.IsNULL()
}

// serJSON writes the object that a choice gives, for which nothing was written
// before the choice was known.
func (s *unionSerializer) serJSON(ts *TS, value Value, w *jsonWriter, st *serState) bool {
	c := unionCall{value: value}
	result, infer := s.serialize(ts, &c, st)
	switch {
	case infer:
		return inferSerialize(ts, value, w, st)
	case result.IsNULL():
		return false
	}
	given := st.incEx
	st.incEx = incEx{}
	ok := inferSerialize(ts, result, w, st)
	st.incEx = given
	return ok
}

func (s *unionSerializer) getName() string {
	if s.name == "" {
		s.name = s.joinNames("TaggedUnion[")
	}
	return s.name
}

func (s *unionSerializer) retryWithLaxCheck() bool {
	for _, choice := range s.choices {
		if choice.retryWithLaxCheck() {
			return true
		}
	}
	return false
}
