// Translates src/validators/literal.rs: the validator of typing.Literal, and
// the lookup of a value that enums and tagged unions share with it.

package pydantic

import (
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("literal", buildLiteralValidator) }

// literalLookup is LiteralLookup: it finds the value of a key that an input
// equals. The lookup by int64 and by text is there because it is fast.
type literalLookup[T any] struct {
	// trueID and falseID are the indexes of the values of True and False
	// plus one, or 0.
	trueID, falseID int
	expectedInt     map[int64]int
	expectedStr     map[string]int
	// expectedPyDict is a dict for the other keys that have a hash, such as
	// members of an Enum and bytes, or NULL.
	expectedPyDict Value `gc:"items"`
	// expectedPyValues are the keys without a hash.
	expectedPyValues []literalKey
	// expectedPyPrimitives is a dict for the ints, bools and strs again, or
	// NULL. It is the last resort, with the hashes and the equality of Python;
	// the keys of expectedPyDict could be equal to some of its keys.
	expectedPyPrimitives Value `gc:"items"`

	values []T
}

type literalKey struct {
	key Value
	id  int
}

// newLiteralLookup is LiteralLookup::new: values[i] is the value of keys[i].
// It returns false with an exception set on failure.
func newLiteralLookup[T any](ts *TS, keys []Value, values []T) (*literalLookup[T], bool) {
	l := &literalLookup[T]{values: values}
	add := func(dict *Value, key Value, id int) bool {
		if dict.IsNULL() {
			*dict = vm.PyDict_New()
		}
		return vm.PyDict_SetItem(ts, *dict, key, vm.PyLong_FromLong(int64(id))) >= 0
	}
	for id, k := range keys {
		if vm.PyBool_Check(k) {
			if vm.Is(k, vm.Py_True) {
				l.trueID = id + 1
			} else {
				l.falseID = id + 1
			}
			if !add(&l.expectedPyPrimitives, k, id) {
				return nil, false
			}
		}
		switch {
		case vm.PyLong_CheckExact(k):
			n, overflow := vm.PyLong_AsLongAndOverflow(k)
			if overflow != 0 {
				if !add(&l.expectedPyDict, k, id) {
					return nil, false
				}
				continue
			}
			if l.expectedInt == nil {
				l.expectedInt = map[int64]int{}
			}
			l.expectedInt[n] = id
			if !add(&l.expectedPyPrimitives, k, id) {
				return nil, false
			}
		case vm.PyUnicode_CheckExact(k):
			s, ok := strUTF8(ts, k)
			if !ok {
				vm.X_PyErr_Clear(ts)
				return nil, raiseSchemaError(ts, "error extracting str %s", safeRepr(ts, k))
			}
			if l.expectedStr == nil {
				l.expectedStr = map[string]int{}
			}
			l.expectedStr[s] = id
			if !add(&l.expectedPyPrimitives, k, id) {
				return nil, false
			}
		default:
			if !add(&l.expectedPyDict, k, id) {
				vm.X_PyErr_Clear(ts)
				l.expectedPyValues = append(l.expectedPyValues, literalKey{k, id})
			}
		}
	}
	return l, true
}

// validate returns the value of the key that in equals; false when there is
// none.
func (l *literalLookup[T]) validate(ts *TS, in input) (value T, found bool, err *valError) {
	id, err := l.find(ts, in)
	if id < 0 || err != nil {
		return value, false, err
	}
	return l.values[id], true, nil
}

// find is validate for the index of the value, or -1.
//
// orochi: where the crate asks for a bool, an int or a str and drops the error
// of the others, this looks at the type first: an error costs an allocation.
func (l *literalLookup[T]) find(ts *TS, in input) (int, *valError) {
	if l.trueID != 0 || l.falseID != 0 {
		var value, ok bool
		if in.kind != inputPython || vm.PyBool_Check(in.py) {
			var err *valError
			value, _, err = in.validateBool(ts, true)
			ok = dropError(ts, err)
		}
		switch {
		case ok && value && l.trueID != 0:
			return l.trueID - 1, nil
		case ok && !value && l.falseID != 0:
			return l.falseID - 1, nil
		}
	}
	if l.expectedInt != nil && (in.kind != inputPython || vm.PyLong_CheckExact(in.py)) {
		if either, err := in.exactInt(ts); dropError(ts, err) {
			n, err := either.intoI64(ts)
			if err != nil {
				return -1, err
			}
			if id, ok := l.expectedInt[n]; ok {
				return id, nil
			}
		}
	}
	if l.expectedStr != nil {
		var either eitherStr
		var err *valError
		var ok bool
		if in.kind != inputPython {
			// A string of JSON is strict, not exact, because it can stand for
			// other types.
			either, _, err = in.validateStr(ts, true, false)
			ok = dropError(ts, err)
		} else if vm.PyUnicode_CheckExact(in.py) {
			either, err = in.exactStr(ts)
			ok = dropError(ts, err)
		}
		if ok {
			s, err := either.text(ts)
			if err != nil {
				return -1, err
			}
			if id, ok := l.expectedStr[s]; ok {
				return id, nil
			}
		}
	}

	if l.expectedPyDict.IsNULL() && l.expectedPyValues == nil && l.expectedPyPrimitives.IsNULL() {
		return -1, nil
	}
	obj := in.toObject(ts)
	if obj.IsNULL() {
		return -1, errInternal
	}
	if id := findInDict(ts, l.expectedPyDict, obj); id >= 0 {
		return id, nil
	}
	for _, k := range l.expectedPyValues {
		switch vm.PyObject_RichCompareBool(ts, k.key, obj, vm.Py_EQ) {
		case 1:
			return k.id, nil
		case -1:
			vm.X_PyErr_Clear(ts)
		}
	}
	return findInDict(ts, l.expectedPyPrimitives, obj), nil
}

// findInDict returns the index that dict, which can be NULL, has for key, or
// -1. A key without a hash is not in it.
func findInDict(ts *TS, dict, key Value) int {
	if dict.IsNULL() {
		return -1
	}
	var v Value
	if vm.PyDict_GetItemRef(ts, dict, key, &v) < 0 {
		vm.X_PyErr_Clear(ts)
		return -1
	}
	if v.IsNULL() {
		return -1
	}
	id, _ := vm.PyLong_AsLongAndOverflow(v)
	return int(id)
}

// validateInt is validate_int, for enums of ints.
func (l *literalLookup[T]) validateInt(ts *TS, in input, strict bool) (value T, found bool, err *valError) {
	if l.expectedInt == nil {
		return value, false, nil
	}
	either, _, err := in.validateInt(ts, strict)
	if !dropError(ts, err) {
		return value, false, nil
	}
	n, err := either.intoI64(ts)
	if err != nil {
		return value, false, err
	}
	if id, ok := l.expectedInt[n]; ok {
		return l.values[id], true, nil
	}
	return value, false, nil
}

// validateStr is validate_str, for enums of strs.
func (l *literalLookup[T]) validateStr(ts *TS, in input, strict bool) (value T, found bool, err *valError) {
	if l.expectedStr == nil {
		return value, false, nil
	}
	either, _, err := in.validateStr(ts, strict, false)
	if !dropError(ts, err) {
		return value, false, nil
	}
	s, err := either.text(ts)
	if err != nil {
		return value, false, err
	}
	if id, ok := l.expectedStr[s]; ok {
		return l.values[id], true, nil
	}
	return value, false, nil
}

// validateFloat is validate_float, for enums of floats.
func (l *literalLookup[T]) validateFloat(ts *TS, in input, strict bool) (value T, found bool, err *valError) {
	if l.expectedPyDict.IsNULL() {
		return value, false, nil
	}
	either, _, err := in.validateFloat(ts, strict)
	if !dropError(ts, err) {
		return value, false, nil
	}
	if id := findInDict(ts, l.expectedPyDict, vm.PyFloat_FromDouble(either.asF64())); id >= 0 {
		return l.values[id], true, nil
	}
	return value, false, nil
}

// dropError reports whether err is nil. When it is not, it clears the
// exception of an internal error: the caller goes on without the result.
func dropError(ts *TS, err *valError) bool {
	if err == nil {
		return true
	}
	if err.kind == internalErr {
		vm.X_PyErr_Clear(ts)
	}
	return false
}

// literalValidator is LiteralValidator.
type literalValidator struct {
	lookup       *literalLookup[Value]
	expectedRepr string
	name         string
}

func buildLiteralValidator(ts *TS, schema, _ Value, _ *definitionsBuilder) (validator, bool) {
	list, ok := schemaReqList(ts, schema, strExpected)
	if !ok {
		return nil, false
	}
	expected := append([]Value(nil), vm.ObjectOf[vm.ListObject](list).ObItem...)
	if len(expected) == 0 {
		return nil, raiseSchemaError(ts, "`expected` should have length > 0")
	}
	reprs, ok := reprStrings(ts, expected)
	if !ok {
		return nil, false
	}
	lookup, ok := newLiteralLookup(ts, expected, expected)
	if !ok {
		return nil, false
	}
	return &literalValidator{lookup, expectedRepr(reprs), expectedName(reprs, "literal")}, true
}

func (v *literalValidator) validate(ts *TS, in input, _ *validationState) (Value, *valError) {
	value, found, err := v.lookup.validate(ts, in)
	if err != nil {
		return vm.NULL, err
	}
	if !found {
		return vm.NULL, newValError(errLiteralError(v.expectedRepr), in)
	}
	return value, nil
}

func (v *literalValidator) getName() string { return v.name }

func (v *literalValidator) debugNode() any {
	return debugVariant("Literal", "LiteralValidator",
		debugField{"lookup", v.lookup}, debugField{"expected_repr", v.expectedRepr}, debugField{"name", v.name})
}

func (l *literalLookup[T]) debugNode() any {
	optional := func(present bool, v any) any {
		if !present {
			return debugNone
		}
		return debugSome{v}
	}
	id := func(n int) any { return debugOptionalUsize(n - 1) }
	var pyValues, values debugList
	for _, k := range l.expectedPyValues {
		pyValues = append(pyValues, debugTuple{"", []any{k.key, k.id}})
	}
	for _, v := range l.values {
		values = append(values, v)
	}
	return debugStruct{"LiteralLookup", []debugField{
		{"expected_bool", optional(l.trueID != 0 || l.falseID != 0,
			debugStruct{"BoolLiteral", []debugField{{"true_id", id(l.trueID)}, {"false_id", id(l.falseID)}}})},
		{"expected_int", optional(l.expectedInt != nil, debugIndexes(l.expectedInt))},
		{"expected_str", optional(l.expectedStr != nil, debugIndexes(l.expectedStr))},
		{"expected_py_dict", debugOptional(l.expectedPyDict)},
		{"expected_py_values", optional(l.expectedPyValues != nil, pyValues)},
		{"expected_py_primitives", debugOptional(l.expectedPyPrimitives)},
		{"values", values},
	}}
}

// debugIndexes is a hash table of indexes, in the order of the indexes; the
// crate's has the order of its random keys.
func debugIndexes[K comparable](m map[K]int) debugMap {
	var entries debugMap
	for k, id := range m {
		entries = append(entries, debugField{debugText(k, false), id})
	}
	slices.SortFunc(entries, func(a, b debugField) int { return a.value.(int) - b.value.(int) })
	return entries
}

// reprStrings returns the repr of each value.
func reprStrings(ts *TS, values []Value) ([]string, bool) {
	reprs := make([]string, len(values))
	for i, v := range values {
		r := vm.PyObject_Repr(ts, v)
		if r.IsNULL() {
			return nil, false
		}
		var ok bool
		if reprs[i], ok = extractStr(ts, r); !ok {
			return nil, false
		}
	}
	return reprs, true
}

// expectedName is expected_name: baseName[a,b,c].
func expectedName(reprs []string, baseName string) string {
	return baseName + "[" + strings.Join(reprs, ",") + "]"
}

// expectedRepr is expected_repr: a, b or c.
func expectedRepr(reprs []string) string {
	last := len(reprs) - 1
	if last == 0 {
		return reprs[0]
	}
	return strings.Join(reprs[:last], ", ") + " or " + reprs[last]
}
