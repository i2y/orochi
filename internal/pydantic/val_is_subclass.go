// Translates src/validators/is_subclass.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() { registerValidator("is-subclass", buildIsSubclassValidator) }

// isSubclassValidator is IsSubclassValidator.
type isSubclassValidator struct {
	class     *vm.TypeObject
	classRepr string
	name      string
}

func buildIsSubclassValidator(ts *TS, schema, _ Value, _ *definitionsBuilder) (validator, bool) {
	class, ok := schemaReqType(ts, schema, strCls)
	if !ok {
		return nil, false
	}
	repr, ok := classRepr(ts, schema, vm.ValueOf(class))
	if !ok {
		return nil, false
	}
	return &isSubclassValidator{class, repr, "is-subclass[" + repr + "]"}, true
}

func (v *isSubclassValidator) validate(ts *TS, in input, _ *validationState) (Value, *valError) {
	obj, ok := in.asPython()
	if !ok {
		return vm.NULL, newValError(errNeedsPythonObject("issubclass"), in)
	}
	if vm.PyType_Check(obj) {
		switch vm.PyObject_IsSubclass(ts, obj, vm.ValueOf(v.class)) {
		case 1:
			return obj, nil
		case -1:
			return vm.NULL, errInternal
		}
	}
	return vm.NULL, newValError(errIsSubclassOf(v.classRepr), in)
}

func (v *isSubclassValidator) getName() string { return v.name }

func (v *isSubclassValidator) debugNode() any {
	return debugVariant("IsSubclass", "IsSubclassValidator",
		debugField{"class", vm.ValueOf(v.class)}, debugField{"class_repr", v.classRepr}, debugField{"name", v.name})
}
