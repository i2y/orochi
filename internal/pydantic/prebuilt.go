// Translates src/common/prebuilt.rs and src/validators/prebuilt.rs: a model
// class or a dataclass that is complete has a validator and a serializer, which
// the schemas that contain the class use.

package pydantic

import "github.com/i2y/orochi/internal/vm"

// getPrebuilt is get_prebuilt: the validator or the serializer, whatever object
// that is, that the class of the schema has in its __dict__ under the name
// attribute; false when there is none, or when a step fails.
func getPrebuilt(ts *TS, typ string, schema Value, attribute internedString) (Value, bool) {
	// Only model classes and pydantic's dataclasses have one.
	if typ != "model" && typ != "dataclass" {
		return vm.NULL, false
	}
	v, ok := findPrebuilt(ts, typ, schema, attribute)
	if !ok {
		vm.X_PyErr_Clear(ts)
	}
	return v, ok
}

func findPrebuilt(ts *TS, typ string, schema Value, attribute internedString) (Value, bool) {
	if typ == "dataclass" {
		// With generic_origin the schema is that of a generic alias, but its
		// class is the one without parameters, whose validator is another.
		origin, ok := schemaGet(ts, schema, strGenericOrigin)
		if !ok || !origin.IsNULL() {
			return vm.NULL, false
		}
	}
	cls, ok := schemaReq(ts, schema, strCls)
	if !ok {
		return vm.NULL, false
	}
	if _, ok := asClass(ts, cls); !ok {
		return vm.NULL, false
	}
	// The __dict__, as the validator of a base class is not the class's.
	dict := vm.PyObject_GetAttr(ts, cls, strDunderDict.value(ts))
	if dict.IsNULL() {
		return vm.NULL, false
	}
	complete := vm.PyObject_GetItem(ts, dict, strDunderPydanticComplete.value(ts))
	if complete.IsNULL() {
		return vm.NULL, false
	}
	if b, ok := extractBool(ts, complete); !ok || !b {
		return vm.NULL, false
	}
	v := vm.PyObject_GetItem(ts, dict, attribute.value(ts))
	return v, !v.IsNULL()
}

// notPrebuilt is a validator that the validators of other schemas do not share
// (FunctionWrapValidator and FunctionAfterValidator).
type notPrebuilt interface{ notPrebuilt() }

// prebuiltValidator is PrebuiltValidator. As in the crate, it has neither a
// default nor validate_assignment, whatever the validator in it has.
type prebuiltValidator struct {
	schemaValidator Value
	validator       validator
}

// prebuiltValidatorOf is try_get_from_schema; nil when there is none.
func prebuiltValidatorOf(ts *TS, typ string, schema Value) validator {
	v, ok := getPrebuilt(ts, typ, schema, strDunderPydanticValidator)
	if !ok {
		return nil
	}
	if !isInstanceOf(ts, v, classSchemaValidator) {
		// It can be a PluggableSchemaValidator of pydantic.plugin, which has
		// the SchemaValidator in an attribute.
		v = vm.PyObject_GetAttr(ts, v, strDunderPydanticSchemaValidator.value(ts))
		if v.IsNULL() {
			vm.X_PyErr_Clear(ts)
			return nil
		}
		if !isInstanceOf(ts, v, classSchemaValidator) {
			return nil
		}
	}
	inner := vm.ObjectOf[schemaValidatorObject](v).validator
	if _, no := inner.(notPrebuilt); no {
		return nil
	}
	return &prebuiltValidator{v, inner}
}

func (v *prebuiltValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	// orochi: the validator of a class can hold that of another class, and so
	// on, so the depth of a schema is no bound of the stack.
	if vm.X_Py_EnterTreeCall(ts, " while validating") < 0 {
		return vm.NULL, errInternal
	}
	r, err := v.validator.validate(ts, in, st)
	vm.Py_LeaveRecursiveCall(ts)
	return r, err
}

func (v *prebuiltValidator) getName() string { return v.validator.getName() }

func (v *prebuiltValidator) debugNode() any {
	return debugVariant("Prebuilt", "PrebuiltValidator", debugField{"schema_validator", v.schemaValidator})
}
