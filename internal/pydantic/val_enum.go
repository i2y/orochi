// Translates src/validators/enum_.rs.

package pydantic

import (
	"slices"

	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("enum", buildEnumValidator) }

// enumKind is the EnumValidateValue of an EnumValidator: how it looks up the
// value of a member.
type enumKind uint8

const (
	plainEnum enumKind = iota
	intEnum
	strEnum
	floatEnum
)

// enumValidator is EnumValidator.
type enumValidator struct {
	kind         enumKind
	class        *vm.TypeObject
	lookup       *literalLookup[Value]
	expectedRepr string
	strict       bool
	classRepr    string
	name         string
}

func buildEnumValidator(ts *TS, schema, config Value, _ *definitionsBuilder) (validator, bool) {
	list, ok := schemaReqList(ts, schema, strMembers)
	if !ok {
		return nil, false
	}
	members := slices.Clone(vm.ObjectOf[vm.ListObject](list).ObItem)
	if len(members) == 0 {
		return nil, raiseSchemaError(ts, "`members` should have length > 0")
	}
	values := make([]Value, len(members))
	for i, m := range members {
		if values[i] = vm.PyObject_GetAttr(ts, m, strValue.value(ts)); values[i].IsNULL() {
			return nil, false
		}
	}
	reprs, ok := reprStrings(ts, values)
	if !ok {
		return nil, false
	}
	class, ok := schemaReqType(ts, schema, strCls)
	if !ok {
		return nil, false
	}
	v := &enumValidator{class: class, expectedRepr: expectedRepr(reprs)}
	if v.classRepr, ok = classRepr(ts, schema, vm.ValueOf(class)); !ok {
		return nil, false
	}
	if v.lookup, ok = newLiteralLookup(ts, values, members); !ok {
		return nil, false
	}
	subType, found, ok := schemaStr(ts, schema, strSubType)
	if !ok {
		return nil, false
	}
	prefix := "enum"
	if found {
		switch subType {
		case "int":
			v.kind = intEnum
		case "str":
			v.kind = strEnum
		case "float":
			v.kind = floatEnum
		default:
			return nil, raiseSchemaError(ts, "`sub_type` must be one of: 'int', 'str', 'float' or None")
		}
		prefix = subType + "-enum"
	}
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	v.name = prefix + "[" + v.classRepr + "]"
	return v, true
}

func (v *enumValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	if obj, ok := in.asPython(); ok && vm.Py_TYPE(obj) == v.class {
		return obj, nil
	}
	strict := st.strictOr(v.strict)
	if strict && st.extra.inputType == inputPython {
		return vm.NULL, newValError(errIsInstanceOf(v.classRepr), in)
	}

	st.floorExactness(exactnessLax)

	member, found, err := v.validateValue(ts, in, strict)
	if err != nil {
		return vm.NULL, err
	}
	if found {
		return member, nil
	}

	// The class itself knows more: it calls _missing_(). ValueError says that
	// there is no such member. Any other exception goes on, such as the
	// TypeError for a _missing_() that returns something that is not a member.
	obj := in.toObject(ts)
	if obj.IsNULL() {
		return vm.NULL, errInternal
	}
	res := vm.PyObject_CallOneArg(ts, vm.ValueOf(v.class), obj)
	if !res.IsNULL() {
		return res, nil
	}
	if vm.PyErr_ExceptionMatches(ts, vm.PyExc_ValueError) {
		vm.X_PyErr_Clear(ts)
		return vm.NULL, newValError(errEnum(v.expectedRepr), in)
	}
	return vm.NULL, errInternal
}

// validateValue is EnumValidateValue::validate_value.
func (v *enumValidator) validateValue(ts *TS, in input, strict bool) (Value, bool, *valError) {
	switch v.kind {
	case intEnum:
		return v.lookup.validateInt(ts, in, strict)
	case strEnum:
		return v.lookup.validateStr(ts, in, strict)
	case floatEnum:
		return v.lookup.validateFloat(ts, in, strict)
	}
	member, found, err := v.lookup.validate(ts, in)
	if found || err != nil || strict {
		return member, found, err
	}
	if obj, ok := in.asPython(); ok {
		// Pydantic 2.6 took instances of subclasses of str and int, and floats
		// for enums of ints.
		switch {
		case vm.PyUnicode_Check(obj):
			return v.lookup.validateStr(ts, in, false)
		case vm.PyLong_Check(obj), vm.PyFloat_Check(obj):
			return v.lookup.validateInt(ts, in, false)
		}
	}
	return vm.NULL, false, nil
}

func (v *enumValidator) getName() string { return v.name }

func (v *enumValidator) debugNode() any {
	names := [...]string{plainEnum: "PlainEnum", intEnum: "IntEnum", strEnum: "StrEnum", floatEnum: "FloatEnum"}
	name := names[v.kind]
	return debugVariant(name, "EnumValidator",
		debugField{"phantom", debugRaw("PhantomData<_pydantic_core::validators::enum_::" + name + "Validator>")},
		debugField{"class", vm.ValueOf(v.class)}, debugField{"lookup", v.lookup},
		debugField{"expected_repr", v.expectedRepr}, debugField{"strict", v.strict},
		debugField{"class_repr", v.classRepr}, debugField{"name", v.name})
}

// schemaReqType is get_as_req for a class.
func schemaReqType(ts *TS, schema Value, key internedString) (*vm.TypeObject, bool) {
	v, ok := schemaReq(ts, schema, key)
	if !ok {
		return nil, false
	}
	return asClass(ts, v)
}
