// Translates src/validators/definitions.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() {
	registerValidator("definitions", buildDefinitions)
	registerValidator("definition-ref", func(ts *TS, schema, _ Value, defs *definitionsBuilder) (validator, bool) {
		ref, ok := schemaReqStr(ts, schema, strSchemaRef)
		if !ok {
			return nil, false
		}
		return &definitionRefValidator{defs.getDefinition(ref)}, true
	})
}

// buildDefinitions is the build of DefinitionsValidatorBuilder.
func buildDefinitions(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	list, ok := schemaReqList(ts, schema, strDefinitions)
	if !ok {
		return nil, false
	}
	// The list can change while its schemas are read.
	items := vm.ObjectOf[vm.ListObject](list)
	for i := 0; i < len(items.ObItem); i++ {
		item := items.ObItem[i]
		d, ok := asDict(ts, item)
		if !ok {
			return nil, false
		}
		ref, ok := schemaReqStr(ts, d, strRef)
		if !ok {
			return nil, false
		}
		v, ok := buildValidator(ts, item, config, defs)
		if !ok || defs.addDefinition(ts, ref, v) == nil {
			return nil, false
		}
	}
	inner, ok := schemaReq(ts, schema, strSchema)
	if !ok {
		return nil, false
	}
	return buildValidator(ts, inner, config, defs)
}

// definitionRefValidator is DefinitionRefValidator.
type definitionRefValidator struct {
	definition *definition[validator]
}

func recursionErrorType(e recursionError) errorType {
	if e == recursionCyclic {
		return errRecursionLoop()
	}
	return errRecursionDepthExceeded()
}

func (v *definitionRefValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	// This validator does not support partial validation yet, so that is
	// turned off, to avoid wrong results.
	st.allowPartial = partialOff

	// orochi: an input without an identity has no guard, so a definition that
	// refers to itself without taking an item of the input never ends. The
	// crate runs out of stack then. And definitions whose unions refer to each
	// other twice take a time that doubles with each of them, without Python code
	// that could end the run.
	if vm.X_Py_EnterTreeCall(ts, " while validating") < 0 {
		return vm.NULL, errInternal
	}
	r, err := v.validateGuarded(ts, in, st)
	vm.Py_LeaveRecursiveCall(ts)
	return r, err
}

func (v *definitionRefValidator) validateGuarded(ts *TS, in input, st *validationState) (Value, *valError) {
	obj, guarded := in.identity()
	if !guarded {
		return v.definition.value.validate(ts, in, st)
	}
	// Python objects can be cyclic, so they need the recursion guard.
	if e := st.recursion.enter(obj, v.definition); e != recursionOK {
		return vm.NULL, newValError(recursionErrorType(e), in)
	}
	r, err := v.definition.value.validate(ts, in, st)
	st.recursion.leave(obj, v.definition)
	return r, err
}

func (v *definitionRefValidator) defaultValue(ts *TS, outerLoc *locItem, st *validationState) (Value, bool, *valError) {
	if vm.X_Py_EnterTreeCall(ts, " while validating") < 0 {
		return vm.NULL, false, errInternal
	}
	r, ok, err := defaultValue(ts, v.definition.value, outerLoc, st)
	vm.Py_LeaveRecursiveCall(ts)
	return r, ok, err
}

func (v *definitionRefValidator) validateAssignment(ts *TS, obj Value, field string, value Value, st *validationState) (Value, *valError) {
	if e := st.recursion.enter(obj, v.definition); e != recursionOK {
		return vm.NULL, newValError(recursionErrorType(e), pythonInput(obj))
	}
	r, err := vm.NULL, errInternal
	if vm.X_Py_EnterTreeCall(ts, " while validating") == 0 {
		r, err = validateAssignment(ts, v.definition.value, obj, field, value, st)
		vm.Py_LeaveRecursiveCall(ts)
	}
	st.recursion.leave(obj, v.definition)
	return r, err
}

func (v *definitionRefValidator) getName() string {
	return v.definition.getOrInitName(validator.getName)
}

func (v *definitionRefValidator) debugNode() any {
	return debugVariant("DefinitionRef", "DefinitionRefValidator", debugField{"definition", v.definition})
}
