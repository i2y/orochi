// Translates src/validators/missing_sentinel.rs and
// src/common/missing_sentinel.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() { registerValidator("missing-sentinel", buildMissingSentinelValidator) }

// missingSentinelValidator is MissingSentinelValidator.
type missingSentinelValidator struct {
	validator validator // of the inner schema, or nil: then only MISSING is valid
	name      string
}

func buildMissingSentinelValidator(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	inner, ok := schemaDict(ts, schema, strSchema)
	if !ok {
		return nil, false
	}
	if inner.IsNULL() {
		return &missingSentinelValidator{nil, "missing-sentinel"}, true
	}
	v, ok := buildValidator(ts, inner, config, defs)
	if !ok {
		return nil, false
	}
	return &missingSentinelValidator{v, "missing-sentinel[" + v.getName() + "]"}, true
}

func (v *missingSentinelValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	missing, ok := missingSentinel(ts)
	if !ok {
		return vm.NULL, errInternal
	}
	if obj, ok := in.asPython(); ok && vm.Is(obj, missing) {
		return obj, nil
	}
	if v.validator == nil {
		return vm.NULL, newValError(errMissingSentinelError(), in)
	}
	return v.validator.validate(ts, in, st)
}

func (v *missingSentinelValidator) getName() string { return v.name }

func (v *missingSentinelValidator) debugNode() any {
	inner := any(debugNone)
	if v.validator != nil {
		inner = debugSome{v.validator}
	}
	return debugVariant("MissingSentinel", "MissingSentinelValidator", debugField{"validator", inner}, debugField{"name", v.name})
}

var missingSlot = vm.NewInterpSlot[Value]()

// missingSentinel is get_missing_sentinel_object: pydantic_core.MISSING.
func missingSentinel(ts *TS) (Value, bool) {
	return importSlot(ts, missingSlot, "pydantic_core", "MISSING")
}

// importSlot is PyOnceLock::import for any object: the attribute name of the
// module, which slot keeps from the first call on. It returns false with an
// exception set when the import fails.
func importSlot(ts *TS, slot vm.InterpSlot[Value], module, name string) (Value, bool) {
	if v := slot.Get(ts); v != nil {
		return *v, true
	}
	v := vm.PyImport_ImportModuleAttrString(ts, module, name)
	if v.IsNULL() {
		return vm.NULL, false
	}
	slot.Set(ts, &v)
	return v, true
}

// importTypeOnce is PyOnceLock::import for a class.
func importTypeOnce(ts *TS, slot vm.InterpSlot[Value], module, name string) (*vm.TypeObject, bool) {
	if v := slot.Get(ts); v != nil {
		return vm.ObjectOf[vm.TypeObject](*v), true
	}
	v := vm.PyImport_ImportModuleAttrString(ts, module, name)
	if v.IsNULL() {
		return nil, false
	}
	t, ok := asClass(ts, v)
	if ok {
		slot.Set(ts, &v)
	}
	return t, ok
}
