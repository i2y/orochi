// Translates src/validators/is_instance.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() { registerValidator("is-instance", buildIsInstanceValidator) }

// isInstanceValidator is IsInstanceValidator.
type isInstanceValidator struct {
	class     Value // what isinstance() takes: a class, a tuple of them, a union
	classRepr string
	name      string
}

func buildIsInstanceValidator(ts *TS, schema, _ Value, _ *definitionsBuilder) (validator, bool) {
	class, ok := schemaReq(ts, schema, strCls)
	if !ok {
		return nil, false
	}
	// See whether isinstance() takes the class; any object does for that.
	if vm.PyObject_IsInstance(ts, strCls.value(ts), class) < 0 {
		vm.X_PyErr_Clear(ts)
		return nil, raiseSchemaError(ts, "'cls' must be valid as the first argument to 'isinstance'")
	}
	repr, ok := classRepr(ts, schema, class)
	if !ok {
		return nil, false
	}
	return &isInstanceValidator{class, repr, "is-instance[" + repr + "]"}, true
}

func (v *isInstanceValidator) validate(ts *TS, in input, _ *validationState) (Value, *valError) {
	obj, ok := in.asPython()
	if !ok {
		return vm.NULL, newValError(errNeedsPythonObject("isinstance"), in)
	}
	switch vm.PyObject_IsInstance(ts, obj, v.class) {
	case 1:
		return obj, nil
	case 0:
		return vm.NULL, newValError(errIsInstanceOf(v.classRepr), in)
	}
	return vm.NULL, errInternal
}

func (v *isInstanceValidator) getName() string { return v.name }

func (v *isInstanceValidator) debugNode() any {
	return debugVariant("IsInstance", "IsInstanceValidator",
		debugField{"class", v.class}, debugField{"class_repr", v.classRepr}, debugField{"name", v.name})
}

// classRepr is class_repr: cls_repr of the schema, or else the name of the
// class, or the repr of what is not a class.
func classRepr(ts *TS, schema, class Value) (string, bool) {
	if name, found, ok := schemaStr(ts, schema, strClsRepr); found || !ok {
		return name, ok
	}
	if vm.PyType_Check(class) {
		return qualName(ts, vm.ObjectOf[vm.TypeObject](class))
	}
	repr := vm.PyObject_Repr(ts, class)
	if repr.IsNULL() {
		return "", false
	}
	return extractStr(ts, repr)
}

// qualName returns the __qualname__ of t.
func qualName(ts *TS, t *vm.TypeObject) (string, bool) {
	name := vm.PyType_GetQualName(ts, t)
	if name.IsNULL() {
		return "", false
	}
	return displayObject(ts, name), true
}
